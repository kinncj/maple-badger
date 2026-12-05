package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/hooks"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

// hook handles one harness hook invocation. It must never get in the agent's
// way: every failure is reported on stderr and it exits 0, so a stopped
// companion or unpaired badge just means the harness carries on as usual.
func hook(args []string) error {
	fs := flag.NewFlagSet("hook", flag.ExitOnError)
	from := fs.String("from", "claude", "harness: "+fmt.Sprint(hooks.Harnesses))
	event := fs.String("event", "", "event name, when the payload has none (Copilot camelCase hooks)")
	payload := fs.String("payload", "", "event JSON (default: read stdin)")
	gate := fs.Bool("gate", false, "on permission prompts, ask on the badge and return the answer to the harness")
	ttl := fs.Duration("ttl", 2*time.Minute, "how long a permission prompt waits on the badge before the harness asks instead")
	_ = fs.Parse(args)
	if !hooks.Known(*from) {
		return fmt.Errorf("unknown harness %q", *from)
	}

	body := []byte(*payload)
	if *payload == "" && !isTerminal(os.Stdin) {
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		if err != nil {
			return err
		}
		body = b
	}
	ev, err := hooks.Parse(*from, *event, body)
	if err != nil {
		return err
	}
	if ev.Kind == hooks.Ignore {
		return nil
	}

	c, err := client()
	if err != nil {
		return err
	}
	session := hooks.SessionKey(ev, defaultSession())
	agent := hooks.Agent(ev)
	if a := os.Getenv("BADGER_AGENT"); a != "" {
		agent = a
	}
	mirrored := underMirror()
	post := func(state, text string) {
		if mirrored {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := c.Status(ctx, session, agent, state, hooks.Fit(text, requests.MaxQuestionLen)); err != nil {
			fmt.Fprintln(os.Stderr, "maple-badger hook:", err)
		}
	}

	if answeredElsewhere(ev) {
		withdraw(c, session)
	}
	state, text, ok := hooks.Status(ev)
	if ok {
		post(state, text)
	}
	if hooks.IsQuestion(ev) {
		qttl := *ttl
		ttlSet := false
		fs.Visit(func(f *flag.Flag) { ttlSet = ttlSet || f.Name == "ttl" })
		if *from == "copilot" && !ttlSet {
			// Copilot draws its own form only after this hook returns, so the
			// badge gets a short head start rather than the whole TTL.
			qttl = copilotBadgeWindow
		}
		answers, ok := answerQuestions(c, ev, session, agent, qttl)
		if !ok {
			return nil // the terminal shows Claude's own prompt
		}
		post("working", "Got your answer")
		_, err = fmt.Println(string(hooks.AnswerDecision(ev, answers)))
		return err
	}
	if ev.Kind != hooks.Permission || !*gate || !hooks.CanDecide(*from) {
		return nil
	}
	a := approve(c, ev, session, agent, *ttl)
	switch a {
	case hooks.Allow:
		post("working", "Running "+ev.Tool)
	case hooks.Deny:
		post("working", "Denied "+ev.Tool)
	}
	if out := hooks.Decision(*from, ev, a); out != nil {
		_, err = fmt.Println(string(out))
	}
	return err
}

// approve asks the badge whether to allow a tool call. Anything short of a
// badge answer (no badge, timeout, interrupt) defers to the harness prompt.
func approve(c apiClient, ev hooks.Event, session, agent string, ttl time.Duration) hooks.Approval {
	a, ok := askBadge(c, requests.NewRequest{SessionID: session, Agent: agent, Question: hooks.Question(ev), Choices: hooks.ApprovalChoices, TTL: ttl})
	if !ok {
		return hooks.Defer
	}
	return hooks.FromChoice(a.ChoiceIndex)
}

// answerAtComputer hands a question back to the terminal.
const answerAtComputer = "Answer at the computer"

// copilotBadgeWindow is how long a Copilot question waits on the badge before
// Copilot shows it in the terminal.
var copilotBadgeWindow = 20 * time.Second

// answeredElsewhere reports events after which a badge prompt the hook put up
// for this session is moot: the tool already ran (the user answered in the
// terminal), a new prompt arrived, or the turn or session ended.
func answeredElsewhere(ev hooks.Event) bool {
	switch ev.Kind {
	case hooks.Prompt, hooks.Stop, hooks.End, hooks.Failed:
		return true
	case hooks.Tool:
		return strings.HasPrefix(strings.ToLower(ev.Name), "post") || strings.EqualFold(ev.Name, "aftertool")
	}
	return false
}

// withdraw cancels the session's pending badge prompts that came from hooks,
// leaving questions an agent asked with `maple-badger ask` alone.
func withdraw(c apiClient, session string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	list, err := c.List(ctx, false)
	if err != nil {
		return
	}
	for _, r := range list {
		if r.SessionID == session && r.State == requests.Pending && fromHook(r.Choices) {
			_, _ = c.Cancel(ctx, r.ID, session)
		}
	}
}

func fromHook(choices []string) bool {
	if len(choices) == 0 {
		return false
	}
	last := choices[len(choices)-1]
	return last == answerAtComputer || last == hooks.ApprovalChoices[len(hooks.ApprovalChoices)-1]
}

// orphaned closes when the process that started the hook goes away, as when
// a harness kills the hook's shell after the user answers in the terminal.
func orphaned() <-chan struct{} {
	ch := make(chan struct{})
	start := os.Getppid()
	go func() {
		for {
			time.Sleep(time.Second)
			if os.Getppid() != start {
				close(ch)
				return
			}
		}
	}()
	return ch
}

// answerQuestions puts each question on the badge in turn.
// ok is false unless every question got a badge answer.
func answerQuestions(c apiClient, ev hooks.Event, session, agent string, ttl time.Duration) (map[string]any, bool) {
	qs := hooks.Questions(ev)
	answers := map[string]any{}
	for i, q := range qs {
		text := q.Text
		if len(qs) > 1 {
			text = fmt.Sprintf("(%d/%d) %s", i+1, len(qs), text)
		}
		choices := make([]string, 0, len(q.Options)+1)
		for _, o := range q.Options {
			choices = append(choices, hooks.Fit(o, requests.MaxChoiceLen))
		}
		if len(choices) >= requests.MaxChoices {
			return nil, false
		}
		choices = append(choices, answerAtComputer)
		a, ok := askBadge(c, requests.NewRequest{SessionID: session, Agent: agent, Question: hooks.Fit(text, requests.MaxQuestionLen),
			Choices: choices, Multi: q.Multi, FreeText: q.FreeText, TTL: ttl})
		if !ok {
			return nil, false
		}
		if a.Text != "" && q.FreeText {
			answers[q.Key] = a.Text // typed on the setup page
			continue
		}
		picks := a.ChoiceIndexes
		if picks == nil {
			picks = []int{a.ChoiceIndex}
		}
		if slices.ContainsFunc(picks, func(i int) bool { return i < 0 || i >= len(q.Options) }) {
			return nil, false // includes "Answer at the computer"
		}
		answers[q.Key] = q.Answer(picks)
	}
	return answers, true
}

// askBadge asks one question (n.TTL long) and returns the answer, from the
// badge or the setup page. Anything short of an answer (no badge, timeout,
// interrupt) returns ok=false.
func askBadge(c apiClient, n requests.NewRequest) (*requests.Answer, bool) {
	session, ttl := n.SessionID, n.TTL
	n.HerdrPane = os.Getenv("HERDR_PANE_ID")
	sctx, stop := signalCtx()
	defer stop()
	ctx, quit := context.WithCancel(sctx)
	defer quit()
	go func() {
		select {
		case <-orphaned():
			quit()
		case <-ctx.Done():
		}
	}()
	hctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	h, err := c.Health(hctx)
	cancel()
	if err != nil || !badgeConnected(h) {
		return nil, false
	}
	r, err := c.Create(ctx, n)
	if err != nil {
		fmt.Fprintln(os.Stderr, "maple-badger hook:", err)
		return nil, false
	}
	wctx, cancel := context.WithTimeout(ctx, ttl+approveGrace)
	defer cancel()
	done, err := c.WaitDone(wctx, r.ID)
	if err != nil || done.State != requests.Answered || done.Answer == nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			cctx, cc := context.WithTimeout(context.Background(), 2*time.Second)
			defer cc()
			_, _ = c.Cancel(cctx, r.ID, session)
		}
		return nil, false
	}
	return done.Answer, true
}

// approveGrace lets the companion expire the prompt before the hook gives up.
var approveGrace = 5 * time.Second

type apiClient interface {
	Health(context.Context) (map[string]any, error)
	Create(ctx context.Context, n requests.NewRequest) (requests.Request, error)
	WaitDone(ctx context.Context, id string) (requests.Request, error)
	Cancel(ctx context.Context, id, sessionID string) (requests.Request, error)
	List(ctx context.Context, all bool) ([]requests.Request, error)
}

func badgeConnected(h map[string]any) bool {
	b, _ := h["badge"].(map[string]any)
	c, _ := b["connected"].(bool)
	return c
}

// selfPath is this binary's resolved path, so hook configs work even when the
// harness runs with a PATH that lacks badger.
func selfPath() string {
	exe, err := os.Executable()
	if err != nil {
		return "badger"
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		return p
	}
	return exe
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

const hooksUsage = "usage: maple-badger hooks print --for HARNESS [--gate] | hooks install [--for HARNESS ...] [--gate] [--dry-run] | hooks uninstall [--for HARNESS ...] [--dry-run]"

// hooksCmd prints a harness hook config, or installs/removes badger's hooks in
// the user-level config of every detected harness.
func hooksCmd(args []string) error {
	if len(args) > 0 && (args[0] == "install" || args[0] == "uninstall") {
		return hooksInstall(args[0], args[1:])
	}
	if len(args) == 0 || args[0] != "print" {
		return errors.New(hooksUsage)
	}
	fs := flag.NewFlagSet("hooks print", flag.ExitOnError)
	from := fs.String("for", "", "harness: "+fmt.Sprint(hooks.Harnesses))
	gate := fs.Bool("gate", false, "also route permission prompts to the badge")
	bin := fs.String("bin", "", "badger path to put in the config (default: this binary)")
	_ = fs.Parse(args[1:])
	if *bin == "" {
		*bin = selfPath()
	}
	s, err := hooks.Config(*from, *bin, *gate)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "# put this in", s.Path)
	if *gate && !hooks.CanDecide(*from) {
		fmt.Fprintf(os.Stderr, "# %s cannot take an approval from a hook; it will show status only\n", *from)
	}
	fmt.Print(s.Content)
	return nil
}

// hooksInstall wires (or unwires) every detected harness, or the ones named
// with --for. Safe to repeat: badger's entries are replaced, not duplicated,
// and the rest of each file is kept.
func hooksInstall(cmd string, args []string) error {
	fs := flag.NewFlagSet("hooks "+cmd, flag.ExitOnError)
	var only multi
	fs.Var(&only, "for", "harness to change (repeatable; default: every detected harness)")
	gate := fs.Bool("gate", false, "also route permission prompts to the badge")
	dry := fs.Bool("dry-run", false, "show what would change without writing")
	bin := fs.String("bin", "", "badger path to put in the config (default: this binary)")
	_ = fs.Parse(args)
	if *bin == "" {
		*bin = selfPath()
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	all := hooks.Targets(home)
	var targets []hooks.Target
	if len(only) == 0 {
		targets = hooks.Detect(all, exec.LookPath)
		if cmd == "uninstall" {
			targets = all // also clean harnesses removed since install
		}
	} else {
		for _, h := range only {
			if h == "kiro" {
				return errors.New("kiro hooks live in each project (.kiro/hooks); use `maple-badger hooks print --for kiro`")
			}
			found := false
			for _, t := range all {
				if t.Harness == h {
					targets, found = append(targets, t), true
				}
			}
			if !found {
				return fmt.Errorf("unknown harness %q (want one of %s)", h, strings.Join(hooks.Harnesses, ", "))
			}
		}
	}
	if len(targets) == 0 {
		fmt.Println("No harnesses found. Pass --for HARNESS to install anyway.")
		return nil
	}
	var res []hooks.Result
	if cmd == "install" {
		res = hooks.Install(targets, *bin, *gate, *dry)
	} else {
		res = hooks.Uninstall(targets, *dry)
	}
	failed := 0
	for _, r := range res {
		line := fmt.Sprintf("%-9s %-10s %s", r.Harness, r.Action, r.Path)
		if r.Err != nil {
			failed++
			line += "\n          " + r.Err.Error()
		} else if cmd == "install" && *gate && !hooks.CanDecide(r.Harness) {
			line += " (status only; this harness cannot take approvals from a hook)"
		}
		if r.Err == nil && r.Note != "" && r.Action != hooks.Unchanged && cmd == "install" {
			line += "\n          next: " + r.Note
		}
		fmt.Println(line)
	}
	if *dry {
		fmt.Println("Dry run: nothing written.")
	}
	if failed > 0 {
		return fmt.Errorf("%d harness(es) skipped; see above", failed)
	}
	return nil
}

// underMirror reports whether the agent runs inside a terminal that badger
// already mirrors on the badge (herdr panes, Rex sessions). A status row from
// the hook would duplicate the agent there, so only questions and approvals
// go through.
func underMirror() bool {
	for _, k := range []string{"HERDR_PANE_ID", "REX_SESSION", "REX_BLOCK"} {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}
