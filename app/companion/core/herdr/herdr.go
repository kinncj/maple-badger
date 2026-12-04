// Package herdr mirrors Herdr agent states into the companion. It is read-only:
// it never sends keys or answers prompts in Herdr panes.
package herdr

import (
	"context"
	"encoding/json"
	"log/slog"
	"os/exec"
	"path/filepath"
	"sort"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

type agentList struct {
	Result struct {
		Agents []struct {
			Agent        string `json:"agent"`
			Status       string `json:"agent_status"`
			PaneID       string `json:"pane_id"`
			CWD          string `json:"cwd"`
			Title        string `json:"terminal_title_stripped"`
			AgentSession struct {
				Value string `json:"value"`
			} `json:"agent_session"`
		} `json:"agents"`
	} `json:"result"`
}

// Parse converts `herdr agent list` output into statuses.
func Parse(out []byte) ([]requests.Status, error) {
	var l agentList
	if err := json.Unmarshal(out, &l); err != nil {
		return nil, err
	}
	res := make([]requests.Status, 0, len(l.Result.Agents))
	for _, a := range l.Result.Agents {
		label := a.Agent
		if a.CWD != "" {
			label += " - " + filepath.Base(a.CWD)
		}
		res = append(res, requests.Status{
			Key: "herdr:" + a.PaneID, Agent: label, SessionID: a.AgentSession.Value,
			State: a.Status, Text: a.Title, Source: "herdr",
		})
	}
	return res, nil
}

// Projects returns the distinct working directories of agents Herdr knows about.
func Projects(ctx context.Context, bin string) ([]string, error) {
	if bin == "" {
		bin = "herdr"
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, bin, "agent", "list").Output()
	if err != nil {
		return nil, err
	}
	return parseProjects(out)
}

func parseProjects(out []byte) ([]string, error) {
	var l agentList
	if err := json.Unmarshal(out, &l); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	res := []string{}
	for _, a := range l.Result.Agents {
		if a.CWD != "" && filepath.IsAbs(a.CWD) && !seen[a.CWD] {
			seen[a.CWD] = true
			res = append(res, a.CWD)
		}
	}
	sort.Strings(res)
	return res, nil
}

// Mirror polls Herdr until ctx ends, re-reading cfg every cycle so settings
// apply live. When disabled or herdr is missing it clears mirrored statuses.
func Mirror(ctx context.Context, store *requests.Store, bin string, cfg func() (bool, time.Duration), log *slog.Logger) {
	if bin == "" {
		bin = "herdr"
	}
	warned, cleared := false, false
	for {
		enabled, every := cfg()
		if every <= 0 {
			every = 2 * time.Second
		}
		if !enabled {
			if !cleared {
				store.SyncHerdr(nil)
				cleared = true
			}
			every = time.Second
		} else {
			cleared = false
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			out, err := exec.CommandContext(cctx, bin, "agent", "list").Output()
			cancel()
			if err == nil {
				var list []requests.Status
				if list, err = Parse(out); err == nil {
					store.SyncHerdr(list)
					warned = false
				}
			}
			if err != nil && !warned {
				log.Warn("herdr mirror unavailable", "err", err)
				warned = true
				store.SyncHerdr(nil)
			}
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
