package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"sync/atomic"
	"testing"
)

func TestTailnetSupervisorFollowsSetting(t *testing.T) {
	var on atomic.Bool
	s := &tailnetSupervisor{
		handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "agent") }),
		enabled: on.Load,
		address: func() (netip.Addr, error) { return netip.MustParseAddr("127.0.0.1"), nil },
		log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	s.check(ctx)
	if url, _ := s.status(); url != "" {
		t.Fatalf("serving while off: %s", url)
	}
	on.Store(true)
	s.check(ctx)
	url, err := s.status()
	if err != nil || url == "" {
		t.Fatalf("not serving while on: %q %v", url, err)
	}
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "agent" {
		t.Fatalf("body %q", b)
	}
	s.check(ctx)
	if again, _ := s.status(); again != url {
		t.Fatalf("restarted on an unchanged address: %s -> %s", url, again)
	}
	on.Store(false)
	s.check(ctx)
	if _, err := http.Get(url); err == nil {
		t.Fatal("still serving after turning off")
	}
}
