// Command maple-badger is the host companion for the GitHub Universe badge: a local
// API that agents use to ask questions and post status, plus the transports
// that put them on the badge.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kinncj/maple-badger/app"
	badgeapp "github.com/kinncj/maple-badger/app/badge"
	"github.com/kinncj/maple-badger/app/companion/core/api"
	"github.com/kinncj/maple-badger/app/companion/core/badge"
	"github.com/kinncj/maple-badger/app/companion/core/bridgectl"
	"github.com/kinncj/maple-badger/app/companion/core/config"
	"github.com/kinncj/maple-badger/app/companion/core/github"
	"github.com/kinncj/maple-badger/app/companion/core/herdr"
	"github.com/kinncj/maple-badger/app/companion/core/install"
	"github.com/kinncj/maple-badger/app/companion/core/pairing"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
	"github.com/kinncj/maple-badger/app/companion/core/rex"
	"github.com/kinncj/maple-badger/app/companion/ui"
)

var version = "dev"

const usage = `maple-badger - MAPLE Badger, the badge companion for your agents

Usage:
  maple-badger serve   [--addr 127.0.0.1:7341] [--port auto|none|/dev/...] [--herdr=true] [--rex=true] [--herdr-interval 2s] [--ttl 5m] [--github] [--tailnet] [--open]
  maple-badger ui      [--print]          open the setup page in your browser
  maple-badger install-skills DIR         add the badge skill and agent to a project
  maple-badger ask     -q QUESTION -c CHOICE -c CHOICE [--multi] [--text] [--ttl 5m] [--agent NAME] [--session ID] [--json] [--no-wait]
  maple-badger status  --state working|blocked|idle|done [--text TEXT] [--agent NAME] [--session ID]
  maple-badger hook   --from HARNESS [--event NAME] [--gate] [--ttl 2m]   run from a harness hook (event JSON on stdin)
  maple-badger hooks print --for HARNESS [--gate]   print the hook config for claude|copilot|codex|kiro|maple|gemini|opencode|pi
  maple-badger hooks install [--for HARNESS ...] [--gate] [--dry-run]   add badger's hooks to every detected harness (safe to re-run)
  maple-badger hooks uninstall [--for HARNESS ...] [--dry-run]           remove badger's hooks, keep everything else
  maple-badger list    [--all]
  maple-badger answer  ID CHOICE_INDEX[,INDEX...] | ID --text TEXT  [--version N] [--session ID]
  maple-badger cancel  ID [--session ID]
  maple-badger badge   [install]          show pairing state, or put Maple Badger in the badge menu (USB)
  maple-badger pair    [--ble] [--wifi] [--wifi-ssid NAME]   key the USB badge for wireless use
  maple-badger unpair  [--id ID]          forget a badge (the USB one by default)
  maple-badger stop                       stop the running companion (the login service or a terminal serve)
  maple-badger service install [--dry-run] | uninstall | restart | stop | status [--json]
                                          start the companion at login (launchd on macOS, systemd user unit on Linux)
  maple-badger uninstall [--dry-run] [--yes] [--keep-hooks] [--keep-data]
                                          remove the login service, badger's hooks and local data (stop serve first)
  maple-badger health
  maple-badger version

ask exit codes: 0 answered (choice on stdout), 2 expired, 3 cancelled/superseded, 1 error.
Session defaults to $BADGER_SESSION, then herdr:$HERDR_PANE_ID.
pair --wifi-ssid reads the password from $BADGER_WIFI_PASSWORD or stdin; without it the badge keeps its saved network.
serve reads saved settings from the setup page; flags you pass override them for that run.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(1)
	}
	var err error
	code := 0
	switch os.Args[1] {
	case "serve":
		err = serve(os.Args[2:])
	case "ui":
		err = openUI(os.Args[2:])
	case "install-skills":
		err = installSkills(os.Args[2:])
	case "ask":
		code, err = ask(os.Args[2:])
	case "status":
		err = status(os.Args[2:])
	case "hook":
		// A hook must never fail the agent's turn, so errors only reach stderr.
		if e := hook(os.Args[2:]); e != nil {
			fmt.Fprintln(os.Stderr, "maple-badger hook:", e)
		}
	case "hooks":
		err = hooksCmd(os.Args[2:])
	case "list":
		err = list(os.Args[2:])
	case "answer":
		err = answer(os.Args[2:])
	case "cancel":
		err = cancel(os.Args[2:])
	case "health":
		err = health()
	case "badge":
		err = badgeCmd(os.Args[2:])
	case "pair":
		err = pair(os.Args[2:])
	case "unpair":
		err = unpair(os.Args[2:])
	case "service":
		err = serviceCmd(os.Args[2:], os.Stdout)
	case "stop":
		err = stopCmd(os.Stdout)
	case "uninstall":
		err = uninstall(os.Args[2:], os.Stdin, os.Stdout)
	case "version", "--version":
		fmt.Println(version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "maple-badger: unknown command %q\n\n", os.Args[1])
		fmt.Fprint(os.Stderr, usage)
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "maple-badger:", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func defaultSession() string {
	if s := os.Getenv("BADGER_SESSION"); s != "" {
		return s
	}
	if p := os.Getenv("HERDR_PANE_ID"); p != "" {
		return "herdr:" + p
	}
	return "ppid:" + strconv.Itoa(os.Getppid())
}

func defaultAgent() string {
	if a := os.Getenv("BADGER_AGENT"); a != "" {
		return a
	}
	return "agent"
}

func client() (*api.Client, error) {
	url, tok, err := config.Client()
	if err != nil {
		return nil, err
	}
	return &api.Client{BaseURL: url, Token: tok}, nil
}

func signalCtx() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", config.DefaultAddr, "loopback listen address")
	port := fs.String("port", "auto", "badge serial port: auto, none, or a device path")
	mirror := fs.Bool("herdr", true, "mirror Herdr agent states onto the badge (read-only)")
	every := fs.Duration("herdr-interval", 2*time.Second, "Herdr and Rex poll interval")
	rexMirror := fs.Bool("rex", true, "mirror agents running in Rex terminals onto the badge (read-only)")
	openUI := fs.Bool("open", runtime.GOOS == "darwin", "open the setup page in the browser when the companion starts")
	ttl := fs.Duration("ttl", 5*time.Minute, "default question TTL when an agent omits one")
	lights := fs.String("lights", config.LightsAll, "badge case lights: all, questions, or off")
	dndLights := fs.Bool("dnd-lights", true, "keep case lights on while the badge is face-down (do not disturb)")
	ghMirror := fs.Bool("github", false, "mirror pull requests that need you onto the badge, via the gh CLI (read-only)")
	tailnetOn := fs.Bool("tailnet", false, "also serve the agent API (token only, no setup page) on this machine's Tailscale address")
	verbose := fs.Bool("v", false, "debug logging")
	_ = fs.Parse(args)

	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("refusing non-loopback address %q; remote access will go through a gateway", *addr)
	}
	tok, err := config.EnsureToken()
	if err != nil {
		return err
	}
	home, err := config.Home()
	if err != nil {
		return err
	}
	settings, err := config.LoadSettings(home)
	if err != nil {
		return err
	}
	overrides, err := applyFlags(fs, settings, serveFlags{*port, *mirror, *rexMirror, *every, *ttl, *lights, *dndLights, *ghMirror, *tailnetOn})
	if err != nil {
		return err
	}
	cur := settings.Get()
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	if err := config.WriteEndpoint(ln.Addr().String()); err != nil {
		return err
	}

	ctx, stop := signalCtx()
	defer stop()
	store := requests.NewStore(nil)
	store.SetDefaultTTL(cur.DefaultTTL())
	settings.OnChange(func(s config.Settings) { store.SetDefaultTTL(s.DefaultTTL()) })
	if muted, err := config.LoadMuted(home); err != nil {
		log.Warn("could not read muted items", "err", err)
	} else {
		store.SetMuted(muted)
	}
	store.OnMuteChange(func(m []string) {
		if err := config.SaveMuted(home, m); err != nil {
			log.Warn("could not save muted items", "err", err)
		}
	})
	var parked requests.ParkState
	if err := config.LoadParked(home, &parked); err != nil {
		log.Warn("could not read snoozed and dismissed items", "err", err)
	} else {
		store.SetParkState(parked)
	}
	store.OnParkChange(func(p requests.ParkState) {
		if err := config.SaveParked(home, p); err != nil {
			log.Warn("could not save snoozed and dismissed items", "err", err)
		}
	})
	assets, err := ui.Assets()
	if err != nil {
		return err
	}
	badges, err := config.LoadBadges(home)
	if err != nil {
		return err
	}
	bridgeStatus := func() (bridgectl.Status, bool) { return bridgectl.ReadStatus(home) }
	srv := &api.Server{Store: store, Token: tok, Setup: api.Setup{
		Settings:    settings,
		RunningPort: cur.BadgePort,
		Overrides:   overrides,
		Ports:       func() (any, error) { return badge.Ports() },
		Projects:    projects,
		Install:     func(dir string) ([]string, error) { return install.Run(app.AgentFiles, dir) },
		Installed:   install.Installed,
		Bin:         selfPath(),
		Assets:      assets,
		Service:     newLoginService(),
	}}
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	apiPort, _ := strconv.Atoi(portStr)
	tn := newTailnetSupervisor(srv.RemoteHandler(), apiPort, settings, log)
	srv.Setup.Tailnet = tn.status
	srv.Setup.Stop = stop
	go tn.run(ctx, 15*time.Second)
	settings.OnChange(func(config.Settings) { go tn.check(ctx) })
	wl := &wirelessSupervisor{badges: badges, store: store, settings: settings, log: log}
	wl.apply(ctx, cur)
	settings.OnChange(func(s config.Settings) { wl.apply(ctx, s) })
	lk := &links{wireless: wl}
	srv.Link = lk
	ble := newBLESupervisor(home, log)
	ble.apply(ctx, cur)
	settings.OnChange(func(s config.Settings) { ble.apply(ctx, s) })
	defer stopBridge(home)

	done := make(chan struct{})
	if cur.BadgePort != "none" {
		p := cur.BadgePort
		if p == "auto" {
			p = ""
		}
		usb := &badge.USB{Port: p, AppSource: badgeapp.Source, Store: store, Log: log, Lights: lightPrefs(settings), Open: openURL}
		lk.usb = usb
		srv.Setup.Badge = &pairing.Service{USB: usb, Badges: badges, Settings: settings, AppSource: badgeapp.Source, AppIcon: badgeapp.Icon,
			Bridge: bridgeStatus, Log: func(m string) { log.Info("badge install", "step", m) }}
		go func() { usb.Run(ctx); close(done) }()
	} else {
		srv.Setup.Badge = &pairing.Service{Badges: badges, Settings: settings, Bridge: bridgeStatus}
		close(done)
	}
	go herdr.Mirror(ctx, store, "", func() (bool, time.Duration) {
		s := settings.Get()
		return s.HerdrEnabled, s.HerdrInterval()
	}, log)
	go rex.Mirror(ctx, store, rex.CLI(rex.Bin()), func() (bool, time.Duration) {
		s := settings.Get()
		return s.RexEnabled, s.HerdrInterval()
	}, log)
	go github.Mirror(ctx, store, github.CLI(), func() bool { return settings.Get().GitHubEnabled }, log)
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				store.Sweep()
			}
		}
	}()

	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	log.Info("companion listening", "addr", ln.Addr().String(), "badge", cur.BadgePort, "herdr", cur.HerdrEnabled, "rex", cur.RexEnabled, "github", cur.GitHubEnabled)
	fmt.Fprintf(os.Stderr, "\n  Setup page: http://%s%s\n  (link works once, for 15 minutes; run `maple-badger ui` for a fresh one)\n\n", ln.Addr().String(), srv.MintLoginCode())
	if *openUI {
		// A separate code: the printed link stays usable if the browser consumes this one.
		if err := browser("http://" + ln.Addr().String() + srv.MintLoginCode()); err != nil {
			log.Warn("could not open the setup page", "err", err)
		}
	}
	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-done
	log.Info("companion stopped; badge restored to menu")
	return nil
}

// projects merges the folders Herdr and Rex agents work in; it fails only
// when neither is available.
func projects(ctx context.Context) ([]string, error) {
	h, herr := herdr.Projects(ctx, "")
	r, rerr := rex.Projects(ctx, rex.CLI(rex.Bin()))
	if herr != nil && rerr != nil {
		return nil, herr
	}
	seen := map[string]bool{}
	out := []string{}
	for _, d := range append(h, r...) {
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out, nil
}

func ask(args []string) (int, error) {
	fs := flag.NewFlagSet("ask", flag.ExitOnError)
	var choices multi
	q := fs.String("q", "", "question")
	fs.Var(&choices, "c", "choice (repeat 2-6 times)")
	many := fs.Bool("multi", false, "allow picking several choices; prints them joined with \", \"")
	typed := fs.Bool("text", false, "also accept a typed answer from the setup page; prints the text")
	ttl := fs.Duration("ttl", 0, "how long the question stays answerable (default: the companion's setting, 5m)")
	agent := fs.String("agent", defaultAgent(), "agent label shown on the badge")
	session := fs.String("session", defaultSession(), "session identity")
	asJSON := fs.Bool("json", false, "print the full request as JSON")
	noWait := fs.Bool("no-wait", false, "return immediately with the request ID")
	_ = fs.Parse(args)

	c, err := client()
	if err != nil {
		return 1, err
	}
	ctx, stop := signalCtx()
	defer stop()
	r, err := c.Create(ctx, requests.NewRequest{SessionID: *session, Agent: *agent, HerdrPane: os.Getenv("HERDR_PANE_ID"),
		Question: *q, Choices: choices, Multi: *many, FreeText: *typed, TTL: *ttl})
	if err != nil {
		return 1, err
	}
	if *noWait {
		return 0, printOut(*asJSON, r, r.ID)
	}
	id := r.ID
	r, err = c.WaitDone(ctx, id)
	if ctx.Err() != nil {
		// Interrupted: withdraw the question so the badge cannot answer a dead prompt.
		cctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = c.Cancel(cctx, id, *session)
		return 3, errors.New("interrupted; question cancelled")
	}
	if err != nil {
		return 1, err
	}
	switch r.State {
	case requests.Answered:
		return 0, printOut(*asJSON, r, r.Answer.Choice)
	case requests.Expired:
		_ = printOut(*asJSON, r, "")
		return 2, errors.New("question expired without an answer")
	default:
		_ = printOut(*asJSON, r, "")
		return 3, fmt.Errorf("question %s", r.State)
	}
}

func printOut(asJSON bool, v any, plain string) error {
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(v)
	}
	if plain != "" {
		fmt.Println(plain)
	}
	return nil
}

func status(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	state := fs.String("state", "", "working, blocked, idle, or done")
	text := fs.String("text", "", "short status line")
	agent := fs.String("agent", defaultAgent(), "agent label")
	session := fs.String("session", defaultSession(), "session identity")
	_ = fs.Parse(args)
	c, err := client()
	if err != nil {
		return err
	}
	return c.Status(context.Background(), *session, *agent, *state, *text)
}

func list(args []string) error {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	all := fs.Bool("all", false, "include finished requests")
	_ = fs.Parse(args)
	c, err := client()
	if err != nil {
		return err
	}
	rs, err := c.List(context.Background(), *all)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(rs)
}

// positional splits leading positional args from flags so `answer ID 1 --version 2` works.
func positional(fs *flag.FlagSet, args []string, n int) ([]string, error) {
	if len(args) < n {
		return nil, fmt.Errorf("expected %d arguments", n)
	}
	if err := fs.Parse(args[n:]); err != nil {
		return nil, err
	}
	return args[:n], nil
}

// answer: ID CHOICE (an index, or several as 0,2 on a multi-select question), or ID --text TEXT.
func answer(args []string) error {
	fs := flag.NewFlagSet("answer", flag.ExitOnError)
	ver := fs.Int("version", 0, "request version (default: current)")
	session := fs.String("session", "", "session identity (default: the request's)")
	text := fs.String("text", "", "a typed answer, for a question asked with free text")
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New("usage: maple-badger answer ID CHOICE_INDEX[,INDEX...] | ID --text TEXT")
	}
	id, rest := args[0], args[1:]
	var picks []int
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		for _, p := range strings.Split(rest[0], ",") {
			n, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil {
				return fmt.Errorf("choice %q is not a number", p)
			}
			picks = append(picks, n)
		}
		rest = rest[1:]
	}
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if (len(picks) == 0) == (*text == "") {
		return errors.New("give a choice index or --text, not both")
	}
	c, err := client()
	if err != nil {
		return err
	}
	ctx := context.Background()
	if *ver == 0 || *session == "" {
		r, err := c.Get(ctx, id)
		if err != nil {
			return err
		}
		if *ver == 0 {
			*ver = r.Version
		}
		if *session == "" {
			*session = r.SessionID
		}
	}
	var r requests.Request
	switch {
	case *text != "":
		r, err = c.AnswerText(ctx, id, *session, *ver, *text, "cli")
	case len(picks) > 1:
		r, err = c.AnswerMany(ctx, id, *session, *ver, picks, "cli")
	default:
		r, err = c.Answer(ctx, id, *session, *ver, picks[0], "cli")
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(r)
}

func cancel(args []string) error {
	fs := flag.NewFlagSet("cancel", flag.ExitOnError)
	session := fs.String("session", defaultSession(), "session identity")
	pos, err := positional(fs, args, 1)
	if err != nil {
		return err
	}
	c, err := client()
	if err != nil {
		return err
	}
	r, err := c.Cancel(context.Background(), pos[0], *session)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(r)
}

func health() error {
	c, err := client()
	if err != nil {
		return err
	}
	h, err := c.Health(context.Background())
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(h)
}

// applyFlags pins explicitly passed serve flags over saved settings for this
// run only, and reports which settings they pinned.
// serveFlags are the serve flags that double as settings.
type serveFlags struct {
	port              string
	herdr, rex        bool
	every, ttl        time.Duration
	lights            string
	dndLights, github bool
	tailnet           bool
}

// lightPrefs reads the case-light settings for each badge sync.
func lightPrefs(st *config.SettingsStore) func() badge.LightPrefs {
	return func() badge.LightPrefs {
		s := st.Get()
		return badge.LightPrefs{Mode: s.Lights, DND: s.DNDLights}
	}
}

func applyFlags(fs *flag.FlagSet, st *config.SettingsStore, f serveFlags) ([]string, error) {
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	var pinned []string
	for flagName, field := range map[string]string{"port": "badge_port", "herdr": "herdr_enabled",
		"herdr-interval": "herdr_interval_seconds", "rex": "rex_enabled", "ttl": "default_ttl_seconds", "lights": "lights",
		"dnd-lights": "dnd_lights", "github": "github_enabled", "tailnet": "tailnet_enabled"} {
		if set[flagName] {
			pinned = append(pinned, field)
		}
	}
	sort.Strings(pinned)
	// The store re-applies this after every save, so it must only assign.
	st.Override(func(s *config.Settings) {
		if set["port"] {
			s.BadgePort = f.port
		}
		if set["herdr"] {
			s.HerdrEnabled = f.herdr
		}
		if set["rex"] {
			s.RexEnabled = f.rex
		}
		if set["herdr-interval"] {
			s.HerdrIntervalSeconds = int(f.every.Seconds())
		}
		if set["ttl"] {
			s.DefaultTTLSeconds = int(f.ttl.Seconds())
		}
		if set["lights"] {
			s.Lights = f.lights
		}
		if set["dnd-lights"] {
			s.DNDLights = f.dndLights
		}
		if set["github"] {
			s.GitHubEnabled = f.github
		}
		if set["tailnet"] {
			s.TailnetEnabled = f.tailnet
		}
	})
	if err := st.Get().Validate(); err != nil {
		return nil, err
	}
	return pinned, nil
}

func openUI(args []string) error {
	fs := flag.NewFlagSet("ui", flag.ExitOnError)
	printOnly := fs.Bool("print", false, "print the sign-in link instead of opening a browser")
	_ = fs.Parse(args)
	c, err := client()
	if err != nil {
		return err
	}
	p, err := c.LoginPath(context.Background())
	if err != nil {
		return fmt.Errorf("%w (is `maple-badger serve` running?)", err)
	}
	link := c.BaseURL + p
	if *printOnly {
		fmt.Println(link)
		return nil
	}
	if err := browser(link); err != nil {
		fmt.Println(link)
		return nil
	}
	fmt.Println("Opened the setup page in your browser. Link works once, for 15 minutes.")
	return nil
}

func browser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

func installSkills(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: maple-badger install-skills DIR")
	}
	dir, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	files, err := install.Run(app.AgentFiles, dir)
	for _, f := range files {
		fmt.Println("wrote", f)
	}
	return err
}

// openURL opens an http(s) link in the default browser for the badge's
// "Open on Mac" action.
func openURL(u string) error {
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return fmt.Errorf("refusing to open %q", u)
	}
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	return exec.Command(name, u).Run()
}
