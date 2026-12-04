// Package rex mirrors coding agents running in Rex terminals into the
// companion, so agents that never call `maple-badger` still show on the badge.
// It is read-only: it never types into a Rex block, and it never starts a
// Rex server that isn't already running.
//
// A terminal block counts as an agent when its foreground process is a known
// agent CLI, or when a program in it reports a status with the Program Status
// Protocol (OSC 7501). The reported status wins; a detected agent without one
// shows as "idle" with the terminal title.
package rex

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

// Source tags statuses mirrored from Rex in the request store.
const Source = "rex"

const terminalFlavor = "com.superlogical.terminal.shell"

// agentCLIs maps an executable name to the label shown on the badge.
var agentCLIs = map[string]string{
	"copilot": "copilot", "claude": "claude", "codex": "codex", "gemini": "gemini",
	"cursor-agent": "cursor", "grok": "grok", "kiro-cli": "kiro", "opencode": "opencode",
	"aider": "aider", "amp": "amp", "goose": "goose", "crush": "crush", "qwen": "qwen",
}

// Runner runs the rex CLI and returns its stdout.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// Bin finds the rex CLI: on PATH, else inside the Rex app's server bundle.
func Bin() string {
	if p, err := exec.LookPath("rex"); err == nil {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	p := filepath.Join(home, "Library", "Application Support", "com.superlogical.rex", "RexServer",
		"Versions", "Current", "Rex Server.app", "Contents", "MacOS", "rex")
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	return ""
}

// ErrNoRex means the rex CLI isn't installed.
var ErrNoRex = errors.New("rex not installed")

// CLI returns a Runner for the rex binary. Every call passes --autostart=false
// so the mirror never launches a Rex server.
func CLI(bin string) Runner {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		if bin == "" {
			return nil, ErrNoRex
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return exec.CommandContext(cctx, bin, append([]string{"--autostart=false"}, args...)...).Output()
	}
}

type process struct {
	Foreground *struct {
		Name        string `json:"name"`
		Path        string `json:"path"`
		InvokedPath string `json:"invoked_path"`
		Argv0       string `json:"argv0"`
		CWD         string `json:"cwd"`
	} `json:"foreground"`
}

type record struct {
	ID           string `json:"id"`
	State        string `json:"state"`
	Kind         string `json:"kind"`
	EffectiveApp string `json:"effective_app"`
	Title        string `json:"title"`
	Msg          string `json:"msg"`
}

// agentName returns the badge label for a foreground process, or "".
func agentName(p process) string {
	f := p.Foreground
	if f == nil {
		return ""
	}
	for _, c := range []string{f.Name, filepath.Base(f.InvokedPath), filepath.Base(strings.TrimPrefix(f.Argv0, "-"))} {
		if a, ok := agentCLIs[c]; ok {
			return a
		}
	}
	// Versioned installs name the process after the version, as in
	// ~/.local/share/claude/versions/2.1.336.
	for _, seg := range strings.Split(filepath.ToSlash(f.Path), "/") {
		if a, ok := agentCLIs[seg]; ok {
			return a
		}
	}
	return ""
}

// pick returns the record that describes the program: the root one, else the
// most urgent child.
func pick(recs []record) (record, bool) {
	best, ok := record{}, false
	for _, r := range recs {
		if r.ID == "" {
			return r, true
		}
		if !ok || urgency(r.State) < urgency(best.State) {
			best, ok = r, true
		}
	}
	return best, ok
}

func urgency(state string) int {
	switch state {
	case "blocked", "error":
		return 0
	case "working":
		return 1
	case "done":
		return 2
	default:
		return 3
	}
}

// status builds the badge status for one terminal block, or false when no
// agent runs in it.
func status(blockID string, p process, recs []record, title string) (requests.Status, bool) {
	name := agentName(p)
	rec, reported := pick(recs)
	if name == "" && reported {
		name = rec.EffectiveApp
	}
	if name == "" {
		return requests.Status{}, false
	}
	label := name
	if p.Foreground != nil && p.Foreground.CWD != "" {
		label += " - " + filepath.Base(p.Foreground.CWD)
	}
	st := requests.Status{Key: Source + ":" + blockID, Agent: label, State: "idle", Text: title, Source: Source}
	if reported {
		st.State = rec.State
		if rec.Msg != "" {
			st.Text = rec.Msg
		} else if rec.Title != "" {
			st.Text = rec.Title
		}
		switch rec.State {
		case "working", "done", "idle":
		case "blocked":
			if rec.Kind != "" && (rec.Msg == "" && rec.Title == "") {
				st.Text = "needs " + rec.Kind
			}
		case "error":
			st.State = "blocked"
			st.Text = strings.TrimSpace("error " + rec.Msg)
		default:
			st.State = "idle"
		}
	}
	if r := []rune(st.Text); len(r) > 200 {
		st.Text = string(r[:197]) + "..."
	}
	return st, true
}

// Scan lists agent statuses across every Rex session.
func Scan(ctx context.Context, run Runner) ([]requests.Status, error) {
	found, err := scan(ctx, run)
	res := make([]requests.Status, 0, len(found))
	for _, f := range found {
		res = append(res, f.st)
	}
	return res, err
}

// Projects lists the folders Rex agents are working in, for skill install suggestions.
func Projects(ctx context.Context, run Runner) ([]string, error) {
	found, err := scan(ctx, run)
	seen := map[string]bool{}
	res := []string{}
	for _, f := range found {
		if f.dir != "" && filepath.IsAbs(f.dir) && !seen[f.dir] {
			seen[f.dir] = true
			res = append(res, f.dir)
		}
	}
	return res, err
}

type agent struct {
	st  requests.Status
	dir string
}

func scan(ctx context.Context, run Runner) ([]agent, error) {
	out, err := run(ctx, "ls", "--json")
	if err != nil {
		return nil, err
	}
	var sessions struct {
		Sessions []struct {
			ID string `json:"session_id"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(out, &sessions); err != nil {
		return nil, err
	}
	var blocks []string
	for _, s := range sessions.Sessions {
		out, err := run(ctx, "block", "ls", "-s", s.ID, "--json")
		if err != nil {
			continue // session closed between calls
		}
		var bl struct {
			Blocks []struct {
				ID     string `json:"block_id"`
				Flavor string `json:"flavor"`
			} `json:"blocks"`
		}
		if json.Unmarshal(out, &bl) != nil {
			continue
		}
		for _, b := range bl.Blocks {
			if b.Flavor == terminalFlavor {
				blocks = append(blocks, b.ID)
			}
		}
	}

	res := make([]agent, 0, len(blocks))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, id := range blocks {
		wg.Add(1)
		sem <- struct{}{}
		go func(id string) {
			defer func() { <-sem; wg.Done() }()
			if a, ok := scanBlock(ctx, run, id); ok {
				mu.Lock()
				res = append(res, a)
				mu.Unlock()
			}
		}(id)
	}
	wg.Wait()
	return res, nil
}

func scanBlock(ctx context.Context, run Runner, id string) (agent, bool) {
	var p process
	if out, err := run(ctx, "block", "call", "-b", id, "process"); err == nil {
		_ = json.Unmarshal(out, &p)
	}
	var ps struct {
		Records []record `json:"records"`
	}
	if out, err := run(ctx, "block", "call", "-b", id, "program_status"); err == nil {
		_ = json.Unmarshal(out, &ps)
	}
	if agentName(p) == "" && len(ps.Records) == 0 {
		return agent{}, false
	}
	var t struct {
		Title string `json:"title"`
	}
	if out, err := run(ctx, "block", "call", "-b", id, "title"); err == nil {
		_ = json.Unmarshal(out, &t)
	}
	st, ok := status(id, p, ps.Records, strings.TrimSpace(t.Title))
	a := agent{st: st}
	if p.Foreground != nil {
		a.dir = p.Foreground.CWD
	}
	return a, ok
}

// Mirror polls Rex until ctx ends, re-reading cfg every cycle so settings
// apply live. When disabled or Rex is unavailable it clears mirrored statuses.
func Mirror(ctx context.Context, store *requests.Store, run Runner, cfg func() (bool, time.Duration), log *slog.Logger) {
	warned := false
	for {
		enabled, every := cfg()
		if every <= 0 {
			every = 2 * time.Second
		}
		if !enabled {
			store.SyncSource(Source, nil)
		} else if list, err := Scan(ctx, run); err == nil {
			store.SyncSource(Source, list)
			warned = false
		} else if ctx.Err() == nil {
			if !warned {
				log.Info("rex mirror idle: rex isn't running", "err", err)
				warned = true
			}
			store.SyncSource(Source, nil)
		}
		t := time.NewTimer(every)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}
