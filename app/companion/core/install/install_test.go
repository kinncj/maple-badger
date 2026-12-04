package install

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

var src = fstest.MapFS{
	"skills/badge-companion/SKILL.md": {Data: []byte("skill")},
	"agents/badge-liaison.agent.md":   {Data: []byte("agent")},
}

func TestRunWritesAllTargets(t *testing.T) {
	dir := t.TempDir()
	got, err := Run(src, dir)
	if err != nil || len(got) != len(Targets) || !Installed(dir) {
		t.Fatalf("got %v, %v", got, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".claude/agents/badge-liaison.md"))
	if string(b) != "agent" {
		t.Fatalf("agent content %q", b)
	}
}

func TestRunRejectsSymlinkAndRelative(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	if err := os.Symlink(out, filepath.Join(dir, ".github")); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(src, dir); !errors.Is(err, ErrBadDir) {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "skills")); err == nil {
		t.Fatal("wrote through symlink")
	}
	if _, err := Run(src, "relative/dir"); !errors.Is(err, ErrBadDir) {
		t.Fatalf("relative: %v", err)
	}
}
