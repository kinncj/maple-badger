package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/api"
	"github.com/kinncj/maple-badger/app/companion/core/config"
	"github.com/kinncj/maple-badger/app/companion/core/service"
)

const serviceUsage = `usage: maple-badger service install [--dry-run] | uninstall | restart | status [--json] | udev`

// serviceCmd runs `maple-badger serve` at login: a launchd agent on macOS, a systemd user unit on Linux.
func serviceCmd(args []string, out io.Writer) error {
	sub := "status"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	if sub == "udev" {
		fmt.Fprint(out, service.UdevRules())
		return nil
	}
	m, err := service.New(runtime.GOOS)
	if err != nil {
		return err
	}
	switch sub {
	case "install":
		fs := flag.NewFlagSet("service install", flag.ExitOnError)
		dry := fs.Bool("dry-run", false, "print the service file instead of installing it")
		_ = fs.Parse(args)
		return serviceInstall(m, *dry, out)
	case "uninstall":
		st, err := m.Status()
		if err != nil {
			return err
		}
		if err := m.Uninstall(); err != nil {
			return err
		}
		if !st.Installed {
			fmt.Fprintln(out, "No login service was installed.")
			return nil
		}
		fmt.Fprintf(out, "Removed %s. maple-badger no longer starts at login.\n", st.Path)
		return nil
	case "restart":
		st, err := m.Status()
		if err != nil {
			return err
		}
		if !st.Installed {
			return errors.New("no login service installed; run `maple-badger service install`")
		}
		if err := m.Restart(); err != nil {
			return err
		}
		if !waitListening(config.DefaultAddr, 10*time.Second) {
			return notAnswering(m, "restarted")
		}
		fmt.Fprintln(out, "Restarted. The companion is up.")
		return nil
	case "status":
		fs := flag.NewFlagSet("service status", flag.ExitOnError)
		asJSON := fs.Bool("json", false, "print the state as JSON")
		_ = fs.Parse(args)
		st, err := m.Status()
		if err != nil {
			return err
		}
		if *asJSON {
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			return enc.Encode(st)
		}
		printServiceStatus(out, m, st)
		return nil
	}
	return errors.New(serviceUsage)
}

func printServiceStatus(out io.Writer, m *service.Manager, st service.State) {
	if !st.Installed {
		fmt.Fprintln(out, "Not installed: maple-badger does not start at login. Run `maple-badger service install`.")
		return
	}
	state := "installed, not running"
	if st.Running {
		state = "running"
		if st.PID > 0 {
			state = fmt.Sprintf("running (pid %d)", st.PID)
		}
	}
	fmt.Fprintf(out, "Starts at login: %s\nFile: %s\n", state, st.Path)
	if st.Log != "" {
		fmt.Fprintf(out, "Log: %s\n", st.Log)
	} else {
		fmt.Fprintf(out, "Log: journalctl --user -u %s\n", service.Unit)
	}
}

// serviceBin is the binary the service will run: this one, with symlinks resolved.
func serviceBin() (string, error) {
	bin, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(bin)
}

// checkServiceBin refuses a `go run` build, which lives in a temporary folder gone after the command.
func checkServiceBin(bin string) error {
	if strings.HasPrefix(bin, os.TempDir()) || strings.Contains(bin, string(filepath.Separator)+"go-build") {
		return fmt.Errorf("%s is a temporary build; install maple-badger (make install, or the install script) and run it from there", bin)
	}
	return nil
}

// loginService is the setup page's start-at-login switch (api.LoginService).
type loginService struct{ m *service.Manager }

// newLoginService returns nil where there is no service manager, which hides the switch.
func newLoginService() api.LoginService {
	m, err := service.New(runtime.GOOS)
	if err != nil {
		return nil
	}
	if _, err := m.Path(); err != nil {
		return nil
	}
	return &loginService{m: m}
}

func (l *loginService) State() (api.ServiceState, error) {
	st, err := l.m.Status()
	if err != nil {
		return api.ServiceState{}, err
	}
	return api.ServiceState{
		Supported: true, Enabled: st.Installed, Running: st.Running,
		ThisProcess: st.Running && st.PID == os.Getpid(),
		Path:        st.Path, Log: st.Log,
	}, nil
}

func (l *loginService) SetEnabled(on bool) (api.ServiceState, error) {
	if on {
		bin, err := serviceBin()
		if err != nil {
			return api.ServiceState{}, err
		}
		if err := checkServiceBin(bin); err != nil {
			return api.ServiceState{}, err
		}
		if err := l.m.Enable(service.DefaultSpec(bin, os.Getenv)); err != nil {
			return api.ServiceState{}, err
		}
	} else if err := l.m.Disable(os.Getpid()); err != nil {
		return api.ServiceState{}, err
	}
	return l.State()
}

func serviceInstall(m *service.Manager, dry bool, out io.Writer) error {
	bin, err := serviceBin()
	if err != nil {
		return err
	}
	spec := service.DefaultSpec(bin, os.Getenv)
	path, err := m.Path()
	if err != nil {
		return err
	}
	if dry {
		var body string
		if m.GOOS == "darwin" {
			body, err = service.Plist(spec, m.LogPath())
		} else {
			body, err = service.SystemdUnit(spec)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Would write %s:\n\n%s", path, body)
		return nil
	}
	if err := checkServiceBin(bin); err != nil {
		return err
	}
	st, err := m.Status()
	if err != nil {
		return err
	}
	// A companion started from a terminal holds the port; the service would
	// fail to bind and restart forever.
	if !st.Running && listening(config.DefaultAddr) {
		return errors.New("a companion is already running on " + config.DefaultAddr + "; stop that `maple-badger serve` first, then run this again")
	}
	if err := m.Install(spec); err != nil {
		return err
	}
	verb := "Installed"
	if st.Installed {
		verb = "Reinstalled"
	}
	fmt.Fprintf(out, "%s %s\nRuns %s serve at login, and now.\n", verb, path, bin)
	if !waitListening(config.DefaultAddr, 10*time.Second) {
		return notAnswering(m, "installed")
	}
	fmt.Fprintln(out, "The companion is up. Run `maple-badger ui` to open the setup page.")
	fmt.Fprintln(out, "After updating maple-badger, run `maple-badger service restart`.")
	return nil
}

func notAnswering(m *service.Manager, what string) error {
	if l := m.LogPath(); l != "" {
		return fmt.Errorf("service %s, but the companion is not answering yet; check %s", what, l)
	}
	return fmt.Errorf("service %s, but the companion is not answering yet; check `journalctl --user -u %s`", what, service.Unit)
}

func listening(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func waitListening(addr string, d time.Duration) bool {
	return waitFor(d, func() bool { return listening(addr) })
}

func waitFor(d time.Duration, ok func() bool) bool {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	for {
		if ok() {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(250 * time.Millisecond):
		}
	}
}
