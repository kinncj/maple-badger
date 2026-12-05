// Package service installs `maple-badger serve` as a per-user login service: a
// launchd agent on macOS, a systemd user unit on Linux. Nothing runs as root.
package service

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"github.com/kinncj/maple-badger/infra"
)

const (
	// Label is the launchd label; Unit is the systemd unit name.
	Label = "io.github.kinncj.maple-badger"
	Unit  = "badger.service"
	// UdevRule is the file name of the Linux serial-access rule.
	UdevRule = "70-badger-badge.rules"
)

// ErrUnsupported is returned on platforms without a supported service manager.
var ErrUnsupported = errors.New("login service is supported on macOS (launchd) and Linux (systemd)")

// passEnv lists the variables copied from the installing shell, so the service
// finds the same config, Herdr, Rex and gh as the terminal it was installed from.
var passEnv = []string{"PATH", "BADGER_HOME", "XDG_CONFIG_HOME", "HERDR_SOCKET", "GH_HOST"}

// Spec is what the service runs.
type Spec struct {
	Bin  string   // absolute path to the badger binary
	Args []string // arguments after the binary
	Env  map[string]string
}

// DefaultSpec runs `serve` without opening the browser, with the caller's
// environment for the variables in passEnv.
func DefaultSpec(bin string, getenv func(string) string) Spec {
	env := map[string]string{}
	for _, k := range passEnv {
		if v := getenv(k); v != "" {
			env[k] = v
		}
	}
	return Spec{Bin: bin, Args: []string{"serve", "--open=false"}, Env: env}
}

type kv struct{ Key, Value string }

func (s Spec) env() []kv {
	out := make([]kv, 0, len(s.Env))
	for k, v := range s.Env {
		out = append(out, kv{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// Plist renders the launchd agent.
func Plist(s Spec, logPath string) (string, error) {
	args := append([]string{s.Bin}, s.Args...)
	for i := range args {
		args[i] = xmlEscape(args[i])
	}
	env := s.env()
	for i := range env {
		env[i] = kv{xmlEscape(env[i].Key), xmlEscape(env[i].Value)}
	}
	return render("launchd/badger.plist.tmpl", map[string]any{
		"Label": Label, "Args": args, "Env": env, "Log": xmlEscape(logPath),
	})
}

var systemdSafe = regexp.MustCompile(`^[A-Za-z0-9_@+=:,./-]+$`)

func systemdQuote(s string) string {
	s = strings.ReplaceAll(s, "%", "%%")
	if systemdSafe.MatchString(s) {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// SystemdUnit renders the systemd user unit.
func SystemdUnit(s Spec) (string, error) {
	parts := []string{systemdQuote(s.Bin)}
	for _, a := range s.Args {
		parts = append(parts, systemdQuote(a))
	}
	env := s.env()
	for i := range env {
		// Inside Environment="..." only backslash, quote and % need care.
		v := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(env[i].Value)
		env[i] = kv{env[i].Key, v}
	}
	return render("systemd/badger.service.tmpl", map[string]any{
		"ExecStart": strings.Join(parts, " "), "Env": env,
	})
}

// UdevRules returns the Linux rule that grants the logged-in user the badge's serial port.
func UdevRules() string {
	b, _ := infra.Files.ReadFile("udev/" + UdevRule)
	return string(b)
}

func render(name string, data any) (string, error) {
	raw, err := infra.Files.ReadFile(name)
	if err != nil {
		return "", err
	}
	t, err := template.New(name).Parse(string(raw))
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := t.Execute(&b, data); err != nil {
		return "", err
	}
	return b.String(), nil
}

// Runner runs a service-manager command; replaced in tests.
type Runner func(name string, args ...string) ([]byte, error)

func execRunner(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

// Manager installs, removes and inspects the service for one OS and user.
type Manager struct {
	GOOS string
	Home string // user home directory
	UID  int
	Run  Runner
}

// New returns a Manager for the current user.
func New(goos string) (*Manager, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &Manager{GOOS: goos, Home: home, UID: os.Getuid(), Run: execRunner}, nil
}

// Path is the service definition file.
func (m *Manager) Path() (string, error) {
	switch m.GOOS {
	case "darwin":
		return filepath.Join(m.Home, "Library", "LaunchAgents", Label+".plist"), nil
	case "linux":
		return filepath.Join(m.Home, ".config", "systemd", "user", Unit), nil
	}
	return "", ErrUnsupported
}

// LogPath is where the service writes its log on macOS; Linux uses the journal.
func (m *Manager) LogPath() string {
	if m.GOOS == "darwin" {
		return filepath.Join(m.Home, "Library", "Logs", "badger", "serve.log")
	}
	return ""
}

func (m *Manager) target() string { return fmt.Sprintf("gui/%d", m.UID) }

// Install writes the definition and starts the service, replacing any previous install.
func (m *Manager) Install(s Spec) error {
	path, err := m.Path()
	if err != nil {
		return err
	}
	if m.GOOS == "darwin" {
		// Unload an earlier copy first; bootstrap fails if the label is loaded.
		_, _ = m.Run("launchctl", "bootout", m.target()+"/"+Label)
	}
	if err := m.write(s, path); err != nil {
		return err
	}
	if m.GOOS == "darwin" {
		return m.must("launchctl", "bootstrap", m.target(), path)
	}
	if err := m.must("systemctl", "--user", "daemon-reload"); err != nil {
		return err
	}
	if err := m.must("systemctl", "--user", "enable", Unit); err != nil {
		return err
	}
	// restart, not start: a reinstall must pick up the new definition and binary.
	return m.must("systemctl", "--user", "restart", Unit)
}

// Enable writes the definition and registers it for the next login without starting it, so a
// companion running now (from a terminal, or this very process) is left alone. The setup page's
// switch uses this; Install is the terminal's "start it now too".
func (m *Manager) Enable(s Spec) error {
	path, err := m.Path()
	if err != nil {
		return err
	}
	if err := m.write(s, path); err != nil {
		return err
	}
	if m.GOOS == "darwin" {
		return nil // launchd loads ~/Library/LaunchAgents at login
	}
	if err := m.must("systemctl", "--user", "daemon-reload"); err != nil {
		return err
	}
	return m.must("systemctl", "--user", "enable", Unit)
}

// Disable stops the service starting at login and removes its definition. A service process
// that is not self (a pid) is stopped too; self keeps running until it exits or you log out.
func (m *Manager) Disable(self int) error {
	path, err := m.Path()
	if err != nil {
		return err
	}
	st, err := m.Status()
	if err != nil {
		return err
	}
	other := st.Running && st.PID != self
	if m.GOOS == "darwin" {
		if other {
			_, _ = m.Run("launchctl", "bootout", m.target()+"/"+Label)
		}
	} else if other {
		_, _ = m.Run("systemctl", "--user", "disable", "--now", Unit)
	} else {
		_, _ = m.Run("systemctl", "--user", "disable", Unit)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if m.GOOS == "linux" {
		_, _ = m.Run("systemctl", "--user", "daemon-reload")
	}
	return nil
}

func (m *Manager) write(s Spec, path string) error {
	var body string
	var err error
	if m.GOOS == "darwin" {
		if err := os.MkdirAll(filepath.Dir(m.LogPath()), 0o755); err != nil {
			return err
		}
		body, err = Plist(s, m.LogPath())
	} else {
		body, err = SystemdUnit(s)
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(body), 0o644)
}

// Stop stops the running service without changing what happens at login:
// an installed service starts again at the next login (or with Restart).
func (m *Manager) Stop() error {
	if _, err := m.Path(); err != nil {
		return err
	}
	if m.GOOS == "darwin" {
		return m.must("launchctl", "bootout", m.target()+"/"+Label)
	}
	return m.must("systemctl", "--user", "stop", Unit)
}

// Restart restarts a running service, or starts a stopped one, so it runs the current binary.
func (m *Manager) Restart() error {
	if _, err := m.Path(); err != nil {
		return err
	}
	if m.GOOS == "darwin" {
		if err := m.must("launchctl", "kickstart", "-k", m.target()+"/"+Label); err == nil {
			return nil
		}
		// Not loaded (after Stop): load it again, which starts it.
		path, _ := m.Path()
		return m.must("launchctl", "bootstrap", m.target(), path)
	}
	return m.must("systemctl", "--user", "restart", Unit)
}

// Uninstall stops the service and removes its definition. Missing is not an error.
func (m *Manager) Uninstall() error {
	path, err := m.Path()
	if err != nil {
		return err
	}
	if m.GOOS == "darwin" {
		_, _ = m.Run("launchctl", "bootout", m.target()+"/"+Label)
	} else {
		_, _ = m.Run("systemctl", "--user", "disable", "--now", Unit)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if m.GOOS == "linux" {
		_, _ = m.Run("systemctl", "--user", "daemon-reload")
	}
	return nil
}

// State reports whether the service is installed and running.
type State struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	PID       int    `json:"pid,omitempty"`
	Path      string `json:"path"`
	Log       string `json:"log,omitempty"`
}

var (
	launchdState = regexp.MustCompile(`(?m)^\s*state = (\w+)`)
	launchdPID   = regexp.MustCompile(`(?m)^\s*pid = (\d+)`)
)

// Status inspects the service.
func (m *Manager) Status() (State, error) {
	path, err := m.Path()
	if err != nil {
		return State{}, err
	}
	st := State{Path: path, Log: m.LogPath()}
	// Installed is the file; Running asks the service manager, because a
	// service turned off from its own setup page keeps running until logout.
	_, err = os.Stat(path)
	st.Installed = err == nil
	if m.GOOS == "darwin" {
		out, err := m.Run("launchctl", "print", m.target()+"/"+Label)
		if err != nil {
			return st, nil
		}
		if s := launchdState.FindSubmatch(out); s != nil {
			st.Running = string(s[1]) == "running"
		}
		if p := launchdPID.FindSubmatch(out); p != nil {
			st.PID, _ = strconv.Atoi(string(p[1]))
		}
		return st, nil
	}
	out, _ := m.Run("systemctl", "--user", "show", Unit, "--property=ActiveState,MainPID")
	for _, line := range strings.Split(string(out), "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch k {
		case "ActiveState":
			st.Running = v == "active"
		case "MainPID":
			st.PID, _ = strconv.Atoi(v)
		}
	}
	return st, nil
}

func (m *Manager) must(name string, args ...string) error {
	out, err := m.Run(name, args...)
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
