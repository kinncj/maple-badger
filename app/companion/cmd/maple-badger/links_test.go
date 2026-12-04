package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/config"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// bound waits for the listener to be on loopback, or on all interfaces.
func bound(t *testing.T, s *wirelessSupervisor, loopback bool) {
	t.Helper()
	want := "loopback"
	if !loopback {
		want = "all interfaces"
	}
	for range 100 {
		if w := s.current(); w != nil && w.Bound() != "" && strings.HasPrefix(w.Bound(), "127.0.0.1:") == loopback {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("listener never bound to %s (got %q)", want, s.current().Bound())
}

func TestWirelessRebindsWhenWiFiToggles(t *testing.T) {
	dir := t.TempDir()
	settings, _ := config.LoadSettings(dir)
	badges, _ := config.LoadBadges(dir)
	cfg := settings.Get()
	cfg.LinkPort = freePort(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &wirelessSupervisor{badges: badges, store: requests.NewStore(nil), settings: settings, log: slog.New(slog.NewTextHandler(io.Discard, nil))}

	s.apply(ctx, cfg)
	bound(t, s, true)
	cfg.WiFiEnabled = true
	s.apply(ctx, cfg)
	bound(t, s, false)
	cfg.WiFiEnabled = false
	s.apply(ctx, cfg)
	bound(t, s, true)
}
