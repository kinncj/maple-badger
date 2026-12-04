package badge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"syscall"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/link"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

const (
	handshakeTimeout = 10 * time.Second
	maxPending       = 8
	// idleTimeout drops a wireless badge that stops talking; the badge sends
	// a hello at least every heartbeat, and the host syncs every 3 s.
	idleTimeout = 20 * time.Second
)

// Wireless accepts paired badges over the encrypted link: directly over Wi-Fi,
// or from the Bluetooth bridge on loopback.
type Wireless struct {
	Addr   string                         // listen address, e.g. 127.0.0.1:7342 or :7342
	Keys   func(id string) ([]byte, bool) // pairing lookup
	Store  *requests.Store
	Log    *slog.Logger
	Lights func() LightPrefs      // case-light mode, see Session.Lights
	Open   func(url string) error // see Session.Open

	mu    sync.Mutex
	live  map[string]*wirelessConn // badge ID -> current connection
	bound string
}

type wirelessConn struct {
	via    string
	cancel context.CancelFunc
	up     bool
	desk   *Device
}

// Link reports the first connected wireless badge, as "wifi:<id>" or "ble:<id>".
func (w *Wireless) Link() (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, c := range w.live {
		if c.up {
			return c.via + ":" + id, true
		}
	}
	return "wireless", false
}

// Device returns the latest desk reading from a connected wireless badge.
func (w *Wireless) Device() (Device, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range w.live {
		if c.up && c.desk != nil {
			return *c.desk, true
		}
	}
	return Device{}, false
}

// Bound returns the actual listen address once Run has started.
func (w *Wireless) Bound() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.bound
}

func (w *Wireless) Run(ctx context.Context) error {
	if w.Log == nil {
		w.Log = slog.Default()
	}
	ln, err := w.listen(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	w.mu.Lock()
	w.bound = ln.Addr().String()
	w.live = map[string]*wirelessConn{}
	w.mu.Unlock()
	w.Log.Info("badge link listening", "addr", ln.Addr().String())
	go func() { <-ctx.Done(); ln.Close() }()

	sem := make(chan struct{}, maxPending)
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		select {
		case sem <- struct{}{}:
		default:
			c.Close() // too many half-open handshakes
			continue
		}
		go func() {
			released := false
			release := func() {
				if !released {
					released = true
					<-sem
				}
			}
			defer release()
			w.serve(ctx, c, release)
		}()
	}
}

// listen retries for a while: when settings move the listener between
// loopback and all interfaces on the same port, the previous listener closes
// asynchronously and may still hold the port for a moment.
func (w *Wireless) listen(ctx context.Context) (net.Listener, error) {
	var lc net.ListenConfig
	deadline := time.Now().Add(listenRetry)
	for {
		ln, err := lc.Listen(ctx, "tcp", w.Addr)
		if err == nil {
			return ln, nil
		}
		if ctx.Err() != nil || !errors.Is(err, syscall.EADDRINUSE) || time.Now().After(deadline) {
			return nil, fmt.Errorf("badge link listen %s: %w", w.Addr, err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// listenRetry bounds how long Run waits for its port to come free.
const listenRetry = 5 * time.Second

func via(c net.Conn) string {
	if a, ok := c.RemoteAddr().(*net.TCPAddr); ok && a.IP.IsLoopback() {
		return "ble" // only the Bluetooth bridge connects from this machine
	}
	return "wifi"
}

// deadlineConn refreshes the read deadline on every read so a silent peer is
// dropped after idleTimeout.
type deadlineConn struct{ net.Conn }

func (d deadlineConn) Read(p []byte) (int, error) {
	_ = d.Conn.SetReadDeadline(time.Now().Add(idleTimeout))
	return d.Conn.Read(p)
}

func (w *Wireless) serve(ctx context.Context, c net.Conn, handshook func()) {
	defer c.Close()
	kill := time.AfterFunc(handshakeTimeout, func() { c.Close() })
	lc, id, err := link.Accept(deadlineConn{c}, w.Keys)
	if err != nil || !kill.Stop() {
		if errors.Is(err, io.EOF) && id == "" {
			// Liveness probes (the Bluetooth helper's watchdog) connect and close.
			w.Log.Debug("badge link probe", "remote", c.RemoteAddr().String())
			return
		}
		w.Log.Warn("badge link rejected", "remote", c.RemoteAddr().String(), "badge", id, "err", err)
		return
	}
	handshook()

	kind := via(c)
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { <-cctx.Done(); c.Close() }()

	w.mu.Lock()
	if old, ok := w.live[id]; ok {
		old.cancel() // newest connection for a badge wins
	}
	me := &wirelessConn{via: kind, cancel: cancel}
	w.live[id] = me
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		if w.live[id] == me {
			delete(w.live, id)
		}
		w.mu.Unlock()
	}()

	w.Log.Info("badge link up", "badge", id, "via", kind, "remote", c.RemoteAddr().String())
	sess := &Session{Store: w.Store, Log: w.Log.With("badge", id, "via", kind), Lights: w.Lights, Open: w.Open, OnLink: func(up bool) {
		w.mu.Lock()
		me.up = up
		w.mu.Unlock()
	}, OnDevice: func(d Device) {
		w.mu.Lock()
		me.desk = &d
		w.mu.Unlock()
	}}
	err = sess.Run(cctx, lc)
	if ctx.Err() == nil {
		w.Log.Info("badge link down", "badge", id, "via", kind, "err", err)
	}
}
