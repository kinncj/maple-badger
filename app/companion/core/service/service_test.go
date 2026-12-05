package service

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlistIsValidXMLWithEscapedValues(t *testing.T) {
	s := Spec{Bin: "/Users/a&b/bin/maple-badger", Args: []string{"serve", "--open=false"}, Env: map[string]string{"PATH": "/x<y>:/usr/bin"}}
	out, err := Plist(s, "/tmp/serve.log")
	if err != nil {
		t.Fatal(err)
	}
	dec := xml.NewDecoder(strings.NewReader(out))
	dec.Strict = false
	var texts []string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if cd, ok := tok.(xml.CharData); ok {
			if s := strings.TrimSpace(string(cd)); s != "" {
				texts = append(texts, s)
			}
		}
	}
	joined := strings.Join(texts, "|")
	for _, want := range []string{"/Users/a&b/bin/maple-badger|serve|--open=false", "PATH|/x<y>:/usr/bin", Label} {
		if !strings.Contains(joined, want) {
			t.Fatalf("decoded plist missing %q in %q", want, joined)
		}
	}
}

func TestSystemdUnitQuotesPathsWithSpaces(t *testing.T) {
	s := Spec{Bin: "/home/me/my tools/badger", Args: []string{"serve", "--open=false"}, Env: map[string]string{"PATH": `/a:/b"c`}}
	out, err := SystemdUnit(s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `ExecStart="/home/me/my tools/badger" serve --open=false`) {
		t.Fatalf("ExecStart not quoted:\n%s", out)
	}
	if !strings.Contains(out, `Environment="PATH=/a:/b\"c"`) {
		t.Fatalf("Environment not escaped:\n%s", out)
	}
}

type recorder struct {
	calls []string
	out   map[string]string
}

func (r *recorder) run(name string, args ...string) ([]byte, error) {
	c := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, c)
	return []byte(r.out[c]), nil
}

func TestDarwinInstallStatusUninstall(t *testing.T) {
	home := t.TempDir()
	target := "gui/501/" + Label
	r := &recorder{out: map[string]string{"launchctl print " + target: "\tstate = running\n\tpid = 4242\n"}}
	m := &Manager{GOOS: "darwin", Home: home, UID: 501, Run: r.run}

	if err := m.Install(DefaultSpec("/usr/local/bin/maple-badger", func(string) string { return "" })); err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", Label+".plist")
	if _, err := os.Stat(plist); err != nil {
		t.Fatal(err)
	}
	want := []string{"launchctl bootout " + target, "launchctl bootstrap gui/501 " + plist}
	if strings.Join(r.calls, ";") != strings.Join(want, ";") {
		t.Fatalf("install calls %q, want %q", r.calls, want)
	}

	st, err := m.Status()
	if err != nil || !st.Installed || !st.Running || st.PID != 4242 {
		t.Fatalf("status = %+v, %v", st, err)
	}

	if err := m.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plist); !os.IsNotExist(err) {
		t.Fatalf("plist still present: %v", err)
	}
	if st, _ := m.Status(); st.Installed {
		t.Fatal("still installed after uninstall")
	}
}

func TestLinuxInstallEnablesUserUnit(t *testing.T) {
	home := t.TempDir()
	r := &recorder{out: map[string]string{"systemctl --user show " + Unit + " --property=ActiveState,MainPID": "ActiveState=active\nMainPID=77\n"}}
	m := &Manager{GOOS: "linux", Home: home, Run: r.run}
	if err := m.Install(DefaultSpec("/usr/bin/maple-badger", func(string) string { return "" })); err != nil {
		t.Fatal(err)
	}
	want := []string{"systemctl --user daemon-reload", "systemctl --user enable " + Unit, "systemctl --user restart " + Unit}
	if strings.Join(r.calls, ";") != strings.Join(want, ";") {
		t.Fatalf("calls %q, want %q", r.calls, want)
	}
	if st, _ := m.Status(); !st.Running || st.PID != 77 {
		t.Fatalf("status = %+v", st)
	}
}

func TestRestartUsesTheServiceManager(t *testing.T) {
	for goos, want := range map[string]string{
		"darwin": "launchctl kickstart -k gui/501/" + Label,
		"linux":  "systemctl --user restart " + Unit,
	} {
		r := &recorder{out: map[string]string{}}
		m := &Manager{GOOS: goos, Home: t.TempDir(), UID: 501, Run: r.run}
		if err := m.Restart(); err != nil {
			t.Fatal(goos, err)
		}
		if strings.Join(r.calls, ";") != want {
			t.Fatalf("%s: calls %q, want %q", goos, r.calls, want)
		}
	}
	if err := (&Manager{GOOS: "windows"}).Restart(); err != ErrUnsupported {
		t.Fatalf("windows: %v", err)
	}
}

func TestEnableRegistersForLoginWithoutStarting(t *testing.T) {
	spec := DefaultSpec("/usr/bin/maple-badger", func(string) string { return "" })
	for goos, want := range map[string]string{
		"darwin": "",
		"linux":  "systemctl --user daemon-reload;systemctl --user enable " + Unit,
	} {
		r := &recorder{out: map[string]string{}}
		m := &Manager{GOOS: goos, Home: t.TempDir(), UID: 501, Run: r.run}
		if err := m.Enable(spec); err != nil {
			t.Fatal(goos, err)
		}
		if got := strings.Join(r.calls, ";"); got != want {
			t.Fatalf("%s: calls %q, want %q", goos, got, want)
		}
		if st, _ := m.Status(); !st.Installed {
			t.Fatalf("%s: not installed after Enable", goos)
		}
	}
}

func TestDisableLeavesThisProcessRunning(t *testing.T) {
	show := "systemctl --user show " + Unit + " --property=ActiveState,MainPID"
	cases := []struct {
		name, goos, out string
		self            int
		want            string
	}{
		{"linux self", "linux", "ActiveState=active\nMainPID=77\n", 77,
			show + ";systemctl --user disable " + Unit + ";systemctl --user daemon-reload"},
		{"linux other", "linux", "ActiveState=active\nMainPID=77\n", 5,
			show + ";systemctl --user disable --now " + Unit + ";systemctl --user daemon-reload"},
		{"darwin self", "darwin", "\tstate = running\n\tpid = 77\n", 77,
			"launchctl print gui/501/" + Label},
		{"darwin other", "darwin", "\tstate = running\n\tpid = 77\n", 5,
			"launchctl print gui/501/" + Label + ";launchctl bootout gui/501/" + Label},
	}
	for _, c := range cases {
		key := show
		if c.goos == "darwin" {
			key = "launchctl print gui/501/" + Label
		}
		r := &recorder{out: map[string]string{key: c.out}}
		m := &Manager{GOOS: c.goos, Home: t.TempDir(), UID: 501, Run: r.run}
		path, _ := m.Path()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := m.Disable(c.self); err != nil {
			t.Fatal(c.name, err)
		}
		if got := strings.Join(r.calls, ";"); got != c.want {
			t.Fatalf("%s: calls %q\nwant %q", c.name, got, c.want)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s: file still there", c.name)
		}
	}
}
