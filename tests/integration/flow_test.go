// Package integration exercises agent -> API -> badge protocol -> answer
// end to end with a simulated badge on an in-memory stream.
package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/api"
	"github.com/kinncj/maple-badger/app/companion/core/badge"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

type duplex struct {
	io.Reader
	io.Writer
}

type fakeBadge struct {
	in  *bufio.Scanner
	out io.Writer
}

func (f *fakeBadge) send(t *testing.T, v map[string]any) {
	t.Helper()
	b, _ := json.Marshal(v)
	if _, err := fmt.Fprintf(f.out, "%s%s\r\n", badge.LinePrefix, b); err != nil {
		t.Fatal(err)
	}
}

// next returns the next host message of the given type, skipping others.
func (f *fakeBadge) next(t *testing.T, kind string, match func(map[string]any) bool) map[string]any {
	t.Helper()
	for f.in.Scan() {
		var m map[string]any
		if err := json.Unmarshal(f.in.Bytes(), &m); err != nil {
			t.Fatalf("host sent non-JSON line %q", f.in.Text())
		}
		if m["t"] == kind && (match == nil || match(m)) {
			return m
		}
	}
	t.Fatalf("stream closed waiting for %s", kind)
	return nil
}

func withReq(m map[string]any) bool { return len(m["reqs"].([]any)) > 0 }

func TestAgentQuestionAnsweredOnBadge(t *testing.T) {
	store := requests.NewStore(nil)
	srv := httptest.NewServer((&api.Server{Store: store, Token: "tok"}).Handler())
	defer srv.Close()
	agent := &api.Client{BaseURL: srv.URL, Token: "tok"}

	hostR, badgeW := io.Pipe()
	badgeR, hostW := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go (&badge.Session{Store: store}).Run(ctx, duplex{hostR, hostW})
	fb := &fakeBadge{in: bufio.NewScanner(badgeR), out: badgeW}
	go func() { <-ctx.Done(); hostR.Close(); badgeR.Close() }()
	fb.send(t, map[string]any{"t": "hello", "v": 1})

	if err := agent.Status(ctx, "s1", "copilot", "working", "refactoring"); err != nil {
		t.Fatal(err)
	}
	r, err := agent.Ask(ctx, "s1", "copilot", "w1:p1", "Which colour?", []string{"red", "blue"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	sync := fb.next(t, "sync", withReq)
	wr := sync["reqs"].([]any)[0].(map[string]any)
	if wr["id"] != r.ID || wr["q"] != "Which colour?" || wr["a"] != "copilot" {
		t.Fatalf("badge got %v", wr)
	}
	if ag := sync["ag"].([]any); len(ag) != 1 || ag[0].(map[string]any)["st"] != "working" {
		t.Fatalf("agents on badge: %v", ag)
	}

	// The agent rewrites the question; an answer chosen on the old version must bounce.
	if _, err := agent.Update(ctx, r.ID, "s1", "Which colour, really?", nil); err != nil {
		t.Fatal(err)
	}
	fb.send(t, map[string]any{"t": "ans", "id": r.ID, "v": 1, "s": "s1", "c": 1})
	res := fb.next(t, "res", nil)
	if res["ok"] != false || res["why"] != "changed" {
		t.Fatalf("stale answer result %v", res)
	}

	updated := fb.next(t, "sync", func(m map[string]any) bool {
		return withReq(m) && m["reqs"].([]any)[0].(map[string]any)["v"].(float64) == 2
	})
	v := int(updated["reqs"].([]any)[0].(map[string]any)["v"].(float64))

	done := make(chan requests.Request, 1)
	go func() {
		got, _ := agent.WaitDone(ctx, r.ID)
		done <- got
	}()
	fb.send(t, map[string]any{"t": "ans", "id": r.ID, "v": v, "s": "s1", "c": 1})
	if res := fb.next(t, "res", nil); res["ok"] != true {
		t.Fatalf("answer rejected: %v", res)
	}
	got := <-done
	if got.State != requests.Answered || got.Answer.Choice != "blue" || got.Answer.By != "badge" {
		t.Fatalf("agent received %+v", got)
	}
	fb.next(t, "sync", func(m map[string]any) bool { return !withReq(m) })
}

func TestMultiSelectAnsweredOnBadge(t *testing.T) {
	store := requests.NewStore(nil)
	srv := httptest.NewServer((&api.Server{Store: store, Token: "tok"}).Handler())
	defer srv.Close()
	agent := &api.Client{BaseURL: srv.URL, Token: "tok"}

	hostR, badgeW := io.Pipe()
	badgeR, hostW := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go (&badge.Session{Store: store}).Run(ctx, duplex{hostR, hostW})
	fb := &fakeBadge{in: bufio.NewScanner(badgeR), out: badgeW}
	go func() { <-ctx.Done(); hostR.Close(); badgeR.Close() }()
	fb.send(t, map[string]any{"t": "hello", "v": 1})

	r, err := agent.Create(ctx, requests.NewRequest{SessionID: "s1", Agent: "claude", Question: "Which checks?", Choices: []string{"Lint", "Tests", "Build"}, Multi: true, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	wr := fb.next(t, "sync", withReq)["reqs"].([]any)[0].(map[string]any)
	if wr["m"] != float64(1) {
		t.Fatalf("badge was not told it is multi-select: %v", wr)
	}
	fb.send(t, map[string]any{"t": "ans", "id": r.ID, "v": 1, "s": "s1", "c": 0, "cs": []int{0, 2}})
	if res := fb.next(t, "res", nil); res["ok"] != true {
		t.Fatalf("answer rejected: %v", res)
	}
	got, err := agent.Get(ctx, r.ID)
	if err != nil || got.Answer == nil || got.Answer.Choice != "Lint, Build" || len(got.Answer.ChoiceIndexes) != 2 {
		t.Fatalf("answer = %+v, %v", got.Answer, err)
	}
}

func TestNonProtocolBadgeOutputIgnored(t *testing.T) {
	store := requests.NewStore(nil)
	in := strings.NewReader("random print\r\n@B not-json\r\n")
	err := (&badge.Session{Store: store}).Run(context.Background(), duplex{in, io.Discard})
	if err != io.EOF {
		t.Fatalf("err = %v", err)
	}
}
