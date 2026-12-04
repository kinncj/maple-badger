package hooks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const userClaude = `{
    "model": "opus",
    "permissions": {"allow": ["Bash(ls:*)"]},
    "hooks": {
        "Stop": [{"hooks": [{"type": "command", "command": "say done && echo <ok>"}]}]
    },
    "zeta": true
}
`

func target(t *testing.T, harness string) (Target, string) {
	t.Helper()
	home := t.TempDir()
	for _, tg := range Targets(home) {
		if tg.Harness == harness {
			return tg, home
		}
	}
	t.Fatalf("no target %s", harness)
	return Target{}, ""
}

func install(t *testing.T, tg Target, bin string, gate bool) string {
	t.Helper()
	r := Install([]Target{tg}, bin, gate, false)[0]
	if r.Err != nil {
		t.Fatalf("install: %v", r.Err)
	}
	return r.Action
}

func TestInstallMergesIntoUserSettingsAndIsIdempotent(t *testing.T) {
	tg, _ := target(t, "claude")
	_ = os.MkdirAll(filepath.Dir(tg.Path), 0o700)
	if err := os.WriteFile(tg.Path, []byte(userClaude), 0o600); err != nil {
		t.Fatal(err)
	}

	if a := install(t, tg, "/opt/bin/maple-badger", true); a != Updated {
		t.Fatalf("first run = %s", a)
	}
	first, _ := os.ReadFile(tg.Path)
	s := string(first)
	for _, keep := range []string{`"model": "opus"`, `"Bash(ls:*)"`, `say done && echo <ok>`, `"zeta": true`} {
		if !strings.Contains(s, keep) {
			t.Fatalf("lost %q:\n%s", keep, s)
		}
	}
	if strings.Index(s, `"model"`) > strings.Index(s, `"zeta"`) {
		t.Fatal("key order changed")
	}
	if !strings.Contains(s, "\n    \"model\"") {
		t.Fatalf("indentation not kept:\n%s", s)
	}
	if strings.Count(s, "hook --from claude --gate") != 1 {
		t.Fatalf("want one gate hook:\n%s", s)
	}
	if fi, _ := os.Stat(tg.Path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", fi.Mode().Perm())
	}
	if bak, _ := os.ReadFile(tg.Path + ".badger.bak"); string(bak) != userClaude {
		t.Fatal("backup is not the original file")
	}

	if a := install(t, tg, "/opt/bin/maple-badger", true); a != Unchanged {
		t.Fatalf("second run = %s", a)
	}
	again, _ := os.ReadFile(tg.Path)
	if string(again) != s {
		t.Fatal("second run rewrote the file")
	}

	// A new binary path or dropping --gate replaces badger's entries in place.
	if a := install(t, tg, "/usr/local/bin/maple-badger", false); a != Updated {
		t.Fatalf("third run = %s", a)
	}
	now, _ := os.ReadFile(tg.Path)
	if strings.Contains(string(now), "/opt/bin/maple-badger") || strings.Contains(string(now), "--gate") {
		t.Fatalf("old entries left behind:\n%s", now)
	}
	if strings.Count(string(now), "/usr/local/bin/maple-badger hook --from claude") != 9 {
		t.Fatalf("want one handler per event:\n%s", now)
	}
	if !strings.Contains(string(now), `say done && echo <ok>`) {
		t.Fatal("user's Stop hook lost")
	}
}

func TestUninstallRemovesOnlyBadgerEntries(t *testing.T) {
	tg, _ := target(t, "claude")
	_ = os.MkdirAll(filepath.Dir(tg.Path), 0o700)
	_ = os.WriteFile(tg.Path, []byte(userClaude), 0o600)
	install(t, tg, "/opt/bin/maple-badger", true)

	r := Uninstall([]Target{tg}, false)[0]
	if r.Err != nil || r.Action != Removed {
		t.Fatalf("uninstall = %+v", r)
	}
	b, _ := os.ReadFile(tg.Path)
	if strings.Contains(string(b), "badger") || !strings.Contains(string(b), "say done") || !strings.Contains(string(b), `"zeta": true`) {
		t.Fatalf("after uninstall:\n%s", b)
	}
	if r := Uninstall([]Target{tg}, false)[0]; r.Action != Unchanged {
		t.Fatalf("second uninstall = %s", r.Action)
	}
}

func TestInstallLeavesUnparseableAndForeignFilesAlone(t *testing.T) {
	tg, _ := target(t, "gemini")
	_ = os.MkdirAll(filepath.Dir(tg.Path), 0o700)
	jsonc := "{\n  // my comment\n  \"theme\": \"dark\"\n}\n"
	_ = os.WriteFile(tg.Path, []byte(jsonc), 0o644)
	if r := Install([]Target{tg}, "/b/badger", false, false)[0]; r.Err == nil || r.Action != Skipped {
		t.Fatalf("JSONC = %+v", r)
	}
	if b, _ := os.ReadFile(tg.Path); string(b) != jsonc {
		t.Fatal("JSONC file was modified")
	}

	own, _ := target(t, "opencode")
	_ = os.MkdirAll(filepath.Dir(own.Path), 0o755)
	_ = os.WriteFile(own.Path, []byte("export const Mine = 1\n"), 0o644)
	if r := Install([]Target{own}, "/b/badger", false, false)[0]; r.Err == nil {
		t.Fatal("overwrote a plugin badger did not write")
	}
}

func TestReinstallWithRenamedBinaryDoesNotDuplicate(t *testing.T) {
	for _, tg := range []Target{func() Target { tg, _ := target(t, "claude"); return tg }(), func() Target { tg, _ := target(t, "copilot"); return tg }()} {
		install(t, tg, "/tmp/My Tools/badger-dev", true)
		install(t, tg, "/tmp/My Tools/badger-dev", true)
		if a := install(t, tg, "/usr/local/bin/maple-badger", true); a != Updated {
			t.Fatalf("%s: switching binary = %s", tg.Harness, a)
		}
		b, _ := os.ReadFile(tg.Path)
		want := 8
		if tg.Harness == "claude" {
			want = 9 // plus PostToolUse
		}
		if strings.Contains(string(b), "badger-dev") || strings.Count(string(b), "--from "+tg.Harness) != want {
			t.Fatalf("%s: duplicates or stale entries:\n%s", tg.Harness, b)
		}
	}
}

func TestOwnedFilesCreateThenStayUnchanged(t *testing.T) {
	tg, _ := target(t, "copilot")
	if a := install(t, tg, "/b/badger", true); a != Created {
		t.Fatalf("first = %s", a)
	}
	if a := install(t, tg, "/b/badger", true); a != Unchanged {
		t.Fatalf("second = %s", a)
	}
	if a := install(t, tg, "/c/badger", true); a != Updated {
		t.Fatalf("new bin = %s", a)
	}
	if r := Uninstall([]Target{tg}, false)[0]; r.Action != Removed {
		t.Fatalf("uninstall = %+v", r)
	}
	if _, err := os.Stat(tg.Path); !os.IsNotExist(err) {
		t.Fatal("file still there")
	}
}

func TestInstallWritesThroughSymlinks(t *testing.T) {
	tg, home := target(t, "claude")
	real := filepath.Join(home, "dotfiles", "settings.json")
	_ = os.MkdirAll(filepath.Dir(real), 0o755)
	_ = os.MkdirAll(filepath.Dir(tg.Path), 0o755)
	_ = os.WriteFile(real, []byte(userClaude), 0o644)
	if err := os.Symlink(real, tg.Path); err != nil {
		t.Skip(err)
	}
	install(t, tg, "/b/badger", false)
	if fi, _ := os.Lstat(tg.Path); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced by a file")
	}
	if b, _ := os.ReadFile(real); !strings.Contains(string(b), "/b/badger hook --from claude") {
		t.Fatal("target not updated")
	}
}

func TestDetectUsesConfigDirOrPath(t *testing.T) {
	home := t.TempDir()
	_ = os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	look := func(b string) (string, error) {
		if b == "codex" {
			return "/usr/bin/codex", nil
		}
		return "", os.ErrNotExist
	}
	var got []string
	for _, tg := range Detect(Targets(home), look) {
		got = append(got, tg.Harness)
	}
	if strings.Join(got, ",") != "claude,codex" {
		t.Fatalf("detected %v", got)
	}
}
