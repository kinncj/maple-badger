package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kinncj/maple-badger/app/companion/core/hooks"
)

const closedAddr = "127.0.0.1:1"

func uninstallEnv(t *testing.T) (home, data, claude string) {
	t.Helper()
	home = t.TempDir()
	data = filepath.Join(home, ".config", "badger")
	t.Setenv("HOME", home)
	t.Setenv("BADGER_HOME", data)
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "token"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	claude = filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claude), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claude, []byte(`{"model":"opus","hooks":{"Stop":[{"hooks":[{"type":"command","command":"other-tool"}]}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var claudeTarget []hooks.Target
	for _, tg := range hooks.Targets(home) {
		if tg.Path == claude {
			claudeTarget = append(claudeTarget, tg)
		}
	}
	for _, r := range hooks.Install(claudeTarget, "/usr/local/bin/maple-badger", false, false) {
		if r.Err != nil {
			t.Fatal(r.Err)
		}
	}
	return
}

func TestUninstallRemovesHooksAndDataButKeepsForeignConfig(t *testing.T) {
	_, data, claude := uninstallEnv(t)
	var out bytes.Buffer
	if err := uninstall([]string{"--yes", "--addr", closedAddr}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatalf("data dir still exists: %v", err)
	}
	b, _ := os.ReadFile(claude)
	s := string(b)
	if strings.Contains(s, "badger") || !strings.Contains(s, "other-tool") || !strings.Contains(s, `"opus"`) {
		t.Fatalf("claude settings not cleaned correctly:\n%s", s)
	}
}

func TestUninstallDryRunAndDeclineTouchNothing(t *testing.T) {
	_, data, claude := uninstallEnv(t)
	before, _ := os.ReadFile(claude)
	var out bytes.Buffer
	if err := uninstall([]string{"--dry-run", "--addr", closedAddr}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if err := uninstall([]string{"--addr", closedAddr}, strings.NewReader("n\n"), &out); err == nil {
		t.Fatal("declining should return an error")
	}
	after, _ := os.ReadFile(claude)
	if !bytes.Equal(before, after) {
		t.Fatal("claude settings changed")
	}
	if _, err := os.Stat(filepath.Join(data, "token")); err != nil {
		t.Fatal("token removed")
	}
	if !strings.Contains(out.String(), "Dry run") {
		t.Fatalf("missing dry-run note:\n%s", out.String())
	}
}
