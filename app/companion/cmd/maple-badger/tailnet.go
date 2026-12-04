package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/config"
	"github.com/kinncj/maple-badger/app/companion/core/tailnet"
)

// tailnetSupervisor serves the agent-only API on this machine's Tailscale
// address while tailnet_enabled is on. Tailscale may connect after the
// companion starts or change address, so it re-checks periodically.
type tailnetSupervisor struct {
	handler http.Handler
	port    int
	enabled func() bool
	address func() (netip.Addr, error)
	log     *slog.Logger

	checking sync.Mutex // serialises check between the ticker and settings saves
	mu       sync.Mutex
	addr     string // requested listen address while serving
	bound    string // actual listen address while serving
	err      error  // why it is not serving while enabled
	stop     func()
}

func (s *tailnetSupervisor) run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		s.check(ctx)
		select {
		case <-ctx.Done():
			s.halt(nil)
			return
		case <-t.C:
		}
	}
}

func (s *tailnetSupervisor) check(ctx context.Context) {
	s.checking.Lock()
	defer s.checking.Unlock()
	if ctx.Err() != nil {
		return
	}
	if !s.enabled() {
		s.halt(nil)
		return
	}
	ip, err := s.address()
	if err != nil {
		s.halt(err)
		return
	}
	want := net.JoinHostPort(ip.String(), strconv.Itoa(s.port))
	s.mu.Lock()
	same := s.addr == want
	s.mu.Unlock()
	if same {
		return
	}
	s.halt(nil)
	ln, err := net.Listen("tcp", want)
	if err != nil {
		s.halt(err)
		return
	}
	hs := &http.Server{Handler: s.handler, ReadHeaderTimeout: 5 * time.Second}
	s.mu.Lock()
	s.addr, s.bound, s.err = want, ln.Addr().String(), nil
	s.stop = func() {
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}
	s.mu.Unlock()
	s.log.Info("tailnet agent API listening", "addr", want)
	go func() {
		if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Error("tailnet agent API stopped", "addr", want, "err", err)
			s.halt(err)
		}
	}()
}

// halt stops serving and records why (nil when simply turned off).
func (s *tailnetSupervisor) halt(why error) {
	s.mu.Lock()
	stop, addr := s.stop, s.addr
	s.stop, s.addr, s.bound, s.err = nil, "", "", why
	s.mu.Unlock()
	if stop != nil {
		stop()
		s.log.Info("tailnet agent API stopped", "addr", addr)
	}
}

// status reports the URL remote agents should use, or why there is none.
func (s *tailnetSupervisor) status() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bound != "" {
		return "http://" + s.bound, nil
	}
	if s.err != nil {
		return "", s.err
	}
	return "", errors.New("starting")
}

func newTailnetSupervisor(h http.Handler, port int, settings *config.SettingsStore, log *slog.Logger) *tailnetSupervisor {
	return &tailnetSupervisor{handler: h, port: port, log: log, address: tailnet.Address,
		enabled: func() bool { return settings.Get().TailnetEnabled }}
}
