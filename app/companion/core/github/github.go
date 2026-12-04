// Package github mirrors the pull requests that need the user onto the badge:
// reviews requested from them, and their own open PRs whose checks fail, have
// changes requested, are still running, or are ready to merge. It is
// read-only and uses the gh CLI's existing login, so badger never stores a
// GitHub token.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

// Source tags statuses mirrored from GitHub in the request store.
const Source = "github"

// Interval is how often the mirror polls. One GraphQL call per minute stays
// far below the API rate limit.
const Interval = time.Minute

const maxPRs = 20

// Runner runs the gh CLI and returns its stdout.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// ErrNoGH means the gh CLI isn't installed.
var ErrNoGH = errors.New("gh not installed")

// CLI returns a Runner for gh on PATH.
func CLI() Runner {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		bin, err := exec.LookPath("gh")
		if err != nil {
			return nil, ErrNoGH
		}
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return exec.CommandContext(cctx, bin, args...).Output()
	}
}

const query = `query($n: Int!) {
  viewer {
    pullRequests(first: $n, states: OPEN, orderBy: {field: UPDATED_AT, direction: DESC}) {
      nodes { ...pr isDraft reviewDecision
        commits(last: 1) { nodes { commit { statusCheckRollup { state } } } } }
    }
  }
  search(query: "is:pr is:open review-requested:@me archived:false", type: ISSUE, first: $n) {
    nodes { ... on PullRequest { ...pr author { login } } }
  }
}
fragment pr on PullRequest { number title url repository { name } }`

type pr struct {
	Number     int    `json:"number"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	Repository struct {
		Name string `json:"name"`
	} `json:"repository"`
	Author *struct {
		Login string `json:"login"`
	} `json:"author"`
	IsDraft        bool   `json:"isDraft"`
	ReviewDecision string `json:"reviewDecision"`
	Commits        struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct {
					State string `json:"state"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
}

func (p pr) checks() string {
	if n := p.Commits.Nodes; len(n) > 0 && n[0].Commit.StatusCheckRollup != nil {
		return n[0].Commit.StatusCheckRollup.State
	}
	return ""
}

// Scan returns one status per pull request worth a glance, labelled
// "repo#number" so it reads like an agent on the badge.
func Scan(ctx context.Context, run Runner) ([]requests.Status, error) {
	out, err := run(ctx, "api", "graphql", "-F", fmt.Sprintf("n=%d", maxPRs), "-f", "query="+query)
	if err != nil {
		return nil, err
	}
	var res struct {
		Data struct {
			Viewer struct {
				PullRequests struct {
					Nodes []pr `json:"nodes"`
				} `json:"pullRequests"`
			} `json:"viewer"`
			Search struct {
				Nodes []pr `json:"nodes"`
			} `json:"search"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, err
	}
	if len(res.Errors) > 0 && len(res.Data.Viewer.PullRequests.Nodes) == 0 && len(res.Data.Search.Nodes) == 0 {
		return nil, errors.New(res.Errors[0].Message)
	}

	var list []requests.Status
	seen := map[string]bool{}
	add := func(p pr, state, why string) {
		if p.URL == "" || seen[p.URL] {
			return
		}
		seen[p.URL] = true
		list = append(list, requests.Status{
			Key: Source + ":" + p.URL, Agent: fmt.Sprintf("%s#%d", p.Repository.Name, p.Number),
			SessionID: p.URL, URL: p.URL, Kind: requests.KindPR, State: state, Text: why + ": " + strings.TrimSpace(p.Title),
		})
	}
	for _, p := range res.Data.Search.Nodes {
		why := "Review requested"
		if p.Author != nil && p.Author.Login != "" {
			why = "Review for @" + p.Author.Login
		}
		add(p, "blocked", why)
	}
	for _, p := range res.Data.Viewer.PullRequests.Nodes {
		if p.IsDraft {
			continue
		}
		switch c := p.checks(); {
		case c == "FAILURE" || c == "ERROR":
			add(p, "blocked", "Checks failing")
		case p.ReviewDecision == "CHANGES_REQUESTED":
			add(p, "blocked", "Changes requested")
		case c == "PENDING" || c == "EXPECTED":
			add(p, "working", "Checks running")
		case p.ReviewDecision == "APPROVED" && (c == "SUCCESS" || c == ""):
			add(p, "done", "Ready to merge")
		}
	}
	return list, nil
}

// Mirror polls GitHub until ctx ends. It checks enabled every few seconds so
// the setting applies live, and clears mirrored statuses when disabled or when
// gh is missing or logged out.
func Mirror(ctx context.Context, store *requests.Store, run Runner, enabled func() bool, log *slog.Logger) {
	const tick = 3 * time.Second
	var last time.Time
	wasOn, warned := false, false
	for {
		on := enabled()
		switch {
		case !on:
			if wasOn {
				store.SyncSource(Source, nil)
			}
		case !wasOn || time.Since(last) >= Interval:
			last = time.Now()
			if list, err := Scan(ctx, run); err == nil {
				store.SyncSource(Source, list)
				warned = false
			} else if ctx.Err() == nil {
				if !warned {
					log.Warn("github mirror idle: is gh installed and logged in? (gh auth status)", "err", err)
					warned = true
				}
				store.SyncSource(Source, nil)
			}
		}
		wasOn = on
		t := time.NewTimer(tick)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}
