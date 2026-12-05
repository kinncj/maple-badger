package main

import (
	"context"
	"log/slog"
	"strconv"
	"sync"

	"github.com/kinncj/maple-badger/app/companion/core/api"
	"github.com/kinncj/maple-badger/app/companion/core/badge"
	"github.com/kinncj/maple-badger/app/companion/core/config"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

// links reports the first connected transport: USB, then wireless badges.
type links struct {
	usb      api.LinkState
	wireless *wirelessSupervisor
}

func (l *links) Link() (string, bool) {
	if l.usb != nil {
		if t, ok := l.usb.Link(); ok {
			return t, true
		}
	}
	if w := l.wireless.current(); w != nil {
		if t, ok := w.Link(); ok {
			return t, true
		}
	}
	if l.usb != nil {
		t, _ := l.usb.Link()
		return t, false
	}
	return "none", false
}

// Problem is why the USB badge isn't connected, if known.
func (l *links) Problem() string {
	if p, ok := l.usb.(api.LinkProblem); ok {
		return p.Problem()
	}
	return ""
}

// Device returns the desk reading of the badge Link reports, in the same order.
func (l *links) Device() (badge.Device, bool) {
	if d, ok := l.usb.(api.DeviceState); ok {
		if r, ok := d.Device(); ok {
			return r, true
		}
	}
	if w := l.wireless.current(); w != nil {
		return w.Device()
	}
	return badge.Device{}, false
}

// wirelessSupervisor keeps the encrypted link listener in step with settings:
// loopback only (for the Bluetooth bridge) unless Wi-Fi is on, then all
// interfaces. Changes apply without restarting serve.
type wirelessSupervisor struct {
	badges   *config.BadgeStore
	store    *requests.Store
	settings *config.SettingsStore
	log      *slog.Logger

	mu     sync.Mutex
	addr   string
	w      *badge.Wireless
	cancel context.CancelFunc
}

func linkAddr(s config.Settings) string {
	host := "127.0.0.1"
	if s.WiFiEnabled {
		host = "0.0.0.0"
	}
	return host + ":" + strconv.Itoa(s.LinkPort)
}

func (s *wirelessSupervisor) current() *badge.Wireless {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w
}

func (s *wirelessSupervisor) apply(ctx context.Context, cfg config.Settings) {
	addr := linkAddr(cfg)
	s.mu.Lock()
	defer s.mu.Unlock()
	if addr == s.addr || ctx.Err() != nil {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	wctx, cancel := context.WithCancel(ctx)
	w := &badge.Wireless{Addr: addr, Keys: s.badges.Key, Store: s.store, Log: s.log,
		Lights: lightPrefs(s.settings), Open: openURL}
	s.addr, s.w, s.cancel = addr, w, cancel
	go func() {
		if err := w.Run(wctx); err != nil {
			s.log.Error("badge link stopped", "addr", addr, "err", err)
		}
	}()
}
