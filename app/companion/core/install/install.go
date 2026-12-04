// Package install copies the badge-companion skill and badge-liaison agent
// into a project so Copilot and Claude pick them up.
package install

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Target maps an embedded source file to its path inside a project.
type Target struct{ Src, Dst string }

var Targets = []Target{
	{"skills/badge-companion/SKILL.md", ".github/skills/badge-companion/SKILL.md"},
	{"skills/badge-companion/SKILL.md", ".claude/skills/badge-companion/SKILL.md"},
	{"agents/badge-liaison.agent.md", ".github/agents/badge-liaison.agent.md"},
	{"agents/badge-liaison.agent.md", ".claude/agents/badge-liaison.md"},
}

var ErrBadDir = errors.New("invalid project folder")

// Validate requires an absolute, existing, non-root directory.
func Validate(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("%w: use an absolute path", ErrBadDir)
	}
	dir = filepath.Clean(dir)
	if dir == "/" || filepath.Dir(dir) == dir {
		return "", fmt.Errorf("%w: refusing the filesystem root", ErrBadDir)
	}
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%w: %s is not a folder", ErrBadDir, dir)
	}
	return dir, nil
}

// Installed reports whether every target already exists in dir.
func Installed(dir string) bool {
	for _, t := range Targets {
		if _, err := os.Stat(filepath.Join(dir, t.Dst)); err != nil {
			return false
		}
	}
	return true
}

// Run writes every target, refusing to follow symlinks inside the project so
// a crafted repo cannot redirect the write elsewhere. Returns written paths.
func Run(src fs.FS, dir string) ([]string, error) {
	dir, err := Validate(dir)
	if err != nil {
		return nil, err
	}
	var written []string
	for _, t := range Targets {
		b, err := fs.ReadFile(src, t.Src)
		if err != nil {
			return written, err
		}
		dst := filepath.Join(dir, t.Dst)
		if err := checkNoSymlink(dir, dst); err != nil {
			return written, err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return written, err
		}
		if err := checkNoSymlink(dir, dst); err != nil {
			return written, err
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			return written, err
		}
		written = append(written, dst)
	}
	return written, nil
}

func checkNoSymlink(root, path string) error {
	rel, err := filepath.Rel(root, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("%w: %s escapes the project", ErrBadDir, path)
	}
	cur := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %s is a symlink", ErrBadDir, cur)
		}
	}
	return nil
}
