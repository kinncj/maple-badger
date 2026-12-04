package rex

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

// fake answers rex CLI calls from canned JSON keyed by the joined arguments.
func fake(replies map[string]string) Runner {
	return func(_ context.Context, args ...string) ([]byte, error) {
		if out, ok := replies[strings.Join(args, " ")]; ok {
			return []byte(out), nil
		}
		return nil, errors.New("no such block")
	}
}

func TestScan(t *testing.T) {
	run := fake(map[string]string{
		"ls --json":                    `{"sessions":[{"session_id":"session:1","label":"work"}]}`,
		"block ls -s session:1 --json": `{"blocks":[{"block_id":"b1","flavor":"com.superlogical.terminal.shell"},{"block_id":"b2","flavor":"com.superlogical.terminal.shell"},{"block_id":"b3","flavor":"com.superlogical.terminal.shell"},{"block_id":"b4","flavor":"com.superlogical.browser"}]}`,
		// Claude installs name the process after its version.
		"block call -b b1 process":        `{"foreground":{"name":"2.1.336","path":"/Users/me/.local/share/claude/versions/2.1.336","argv0":"claude","cwd":"/src/badger"}}`,
		"block call -b b1 program_status": `{"records":[{"state":"blocked","kind":"question","app":"claude","effective_app":"claude","msg":"Ship it?","updated_at":"2026-12-03T21:47:11Z"}]}`,
		"block call -b b1 title":          `{"title":"claude"}`,
		// A known CLI that reports nothing shows idle with the terminal title.
		"block call -b b2 process":        `{"foreground":{"name":"copilot","path":"/Users/me/.local/bin/copilot","cwd":"/src/api"}}`,
		"block call -b b2 program_status": `{"records":[]}`,
		"block call -b b2 title":          `{"title":"Fixing tests"}`,
		// A plain shell is not an agent.
		"block call -b b3 process":        `{"foreground":{"name":"zsh","path":"/bin/zsh","cwd":"/src"}}`,
		"block call -b b3 program_status": `{"records":[]}`,
	})
	got, err := Scan(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]requests.Status{}
	for _, s := range got {
		byKey[s.Key] = s
	}
	if len(got) != 2 {
		t.Fatalf("want 2 agents, got %+v", got)
	}
	if s := byKey["rex:b1"]; s.Agent != "claude - badger" || s.State != "blocked" || s.Text != "Ship it?" || s.Source != Source {
		t.Fatalf("b1 = %+v", s)
	}
	if s := byKey["rex:b2"]; s.Agent != "copilot - api" || s.State != "idle" || s.Text != "Fixing tests" {
		t.Fatalf("b2 = %+v", s)
	}
}

func TestStatusStates(t *testing.T) {
	p := process{}
	cases := []struct {
		rec        record
		state, txt string
	}{
		{record{State: "working", EffectiveApp: "cargo", Title: "build"}, "working", "build"},
		{record{State: "blocked", Kind: "auth", EffectiveApp: "ssh"}, "blocked", "needs auth"},
		{record{State: "error", EffectiveApp: "make", Msg: "tests failed"}, "blocked", "error tests failed"},
		{record{State: "sleeping", EffectiveApp: "x"}, "idle", ""},
	}
	for _, c := range cases {
		st, ok := status("b", p, []record{c.rec}, "")
		if !ok || st.State != c.state || st.Text != c.txt {
			t.Errorf("%+v -> %+v", c.rec, st)
		}
	}
	if _, ok := status("b", p, nil, "zsh"); ok {
		t.Error("a block with no agent and no report must be skipped")
	}
}

func TestMirrorClearsWhenRexStops(t *testing.T) {
	store := requests.NewStore(nil)
	store.SyncSource(Source, []requests.Status{{Key: "rex:old", Agent: "claude", State: "working"}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Mirror(ctx, store, CLI(""), func() (bool, time.Duration) { return true, 10 * time.Millisecond }, testLog(t))
	deadline := time.Now().Add(time.Second)
	for len(store.Statuses()) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("stale rex statuses kept: %+v", store.Statuses())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func testLog(*testing.T) *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
