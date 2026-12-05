// Package blebridge relays the encrypted badge link between a paired badge's
// Bluetooth Nordic UART service and the companion's loopback link listener.
// It only moves ciphertext; the link handshake happens in the companion.
package blebridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"tinygo.org/x/bluetooth"

	"github.com/kinncj/maple-badger/app/companion/core/bridgectl"
)

var (
	nusService = bluetooth.NewUUID([16]byte{0x6e, 0x40, 0x00, 0x01, 0xb5, 0xa3, 0xf3, 0x93, 0xe0, 0xa9, 0xe5, 0x0e, 0x24, 0xdc, 0xca, 0x9e})
	nusRX      = bluetooth.NewUUID([16]byte{0x6e, 0x40, 0x00, 0x02, 0xb5, 0xa3, 0xf3, 0x93, 0xe0, 0xa9, 0xe5, 0x0e, 0x24, 0xdc, 0xca, 0x9e})
	nusTX      = bluetooth.NewUUID([16]byte{0x6e, 0x40, 0x00, 0x03, 0xb5, 0xa3, 0xf3, 0x93, 0xe0, 0xa9, 0xe5, 0x0e, 0x24, 0xdc, 0xca, 0x9e})
)

// Bridge connects to one paired badge at a time and reconnects when it drops.
type Bridge struct {
	Link    string // companion link listener, e.g. 127.0.0.1:7342
	Paired  func(id string) bool
	Home    string // where to write status; empty disables it
	Log     *slog.Logger
	Adapter *bluetooth.Adapter // defaults to bluetooth.DefaultAdapter
}

func (b *Bridge) status(s bridgectl.Status) {
	if b.Home != "" {
		bridgectl.WriteStatus(b.Home, s)
	}
}

func (b *Bridge) Run(ctx context.Context) error {
	if b.Log == nil {
		b.Log = slog.Default()
	}
	if b.Adapter == nil {
		b.Adapter = bluetooth.DefaultAdapter
	}
	b.status(bridgectl.Status{State: "starting"})
	if err := b.Adapter.Enable(); err != nil {
		err = fmt.Errorf("turn on Bluetooth: %w", err)
		b.status(bridgectl.Status{State: "error", Error: err.Error()})
		return err
	}
	backoff := time.Second
	for ctx.Err() == nil {
		b.status(bridgectl.Status{State: "scanning"})
		res, id, err := b.find(ctx)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			b.status(bridgectl.Status{State: "error", Error: err.Error()})
			b.Log.Warn("bluetooth scan failed", "err", err)
		} else {
			b.Log.Info("badge found", "badge", id, "rssi", res.RSSI)
			err = b.session(ctx, res.Address, id)
			b.Log.Info("bluetooth session ended", "badge", id, "err", err)
			if err == nil {
				backoff = time.Second
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 15*time.Second)
	}
	b.status(bridgectl.Status{State: "stopped"})
	return nil
}

// find scans until a paired badge advertises.
func (b *Bridge) find(ctx context.Context) (bluetooth.ScanResult, string, error) {
	var (
		found bluetooth.ScanResult
		id    string
	)
	stop := context.AfterFunc(ctx, func() { _ = b.Adapter.StopScan() })
	defer stop()
	err := b.Adapter.Scan(func(a *bluetooth.Adapter, r bluetooth.ScanResult) {
		name := r.LocalName()
		bid, ok := bridgectl.BadgeID(name)
		if !ok || (b.Paired != nil && !b.Paired(bid)) {
			return
		}
		found, id = r, bid
		_ = a.StopScan()
	})
	if err != nil {
		return found, "", err
	}
	if id == "" {
		return found, "", ctx.Err()
	}
	return found, id, nil
}

// session connects to the badge and the companion and pipes bytes both ways
// until either side drops.
func (b *Bridge) session(ctx context.Context, addr bluetooth.Address, id string) error {
	dev, err := b.Adapter.Connect(addr, bluetooth.ConnectionParams{ConnectionTimeout: bluetooth.NewDuration(10 * time.Second)})
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer dev.Disconnect()
	svcs, err := dev.DiscoverServices([]bluetooth.UUID{nusService})
	if err != nil || len(svcs) == 0 {
		return fmt.Errorf("discover service: %v", err)
	}
	chars, err := svcs[0].DiscoverCharacteristics([]bluetooth.UUID{nusRX, nusTX})
	if err != nil {
		return fmt.Errorf("discover characteristics: %w", err)
	}
	var rx, tx bluetooth.DeviceCharacteristic
	var haveRX, haveTX bool
	for _, c := range chars {
		switch c.UUID() {
		case nusRX:
			rx, haveRX = c, true
		case nusTX:
			tx, haveTX = c, true
		}
	}
	if !haveRX || !haveTX {
		return errors.New("badge is missing the UART characteristics")
	}
	conn, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", b.Link)
	if err != nil {
		return fmt.Errorf("companion link %s: %w", b.Link, err)
	}
	defer conn.Close()

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var once sync.Once
	fail := func(e error) { once.Do(func() { err = e; cancel() }) }
	context.AfterFunc(sctx, func() { conn.Close() })

	// Notifications arrive on the Bluetooth event goroutine; never block it.
	down := make(chan []byte, 256)
	if e := tx.EnableNotifications(func(buf []byte) {
		select {
		case down <- append([]byte(nil), buf...):
		default:
			fail(errors.New("companion is not keeping up"))
		}
	}); e != nil {
		return fmt.Errorf("enable notifications: %w", e)
	}
	go func() {
		for {
			select {
			case <-sctx.Done():
				return
			case p := <-down:
				if _, e := conn.Write(p); e != nil {
					fail(e)
					return
				}
			}
		}
	}()

	chunk := 20
	if mtu, e := rx.GetMTU(); e == nil {
		chunk = writeChunk(int(mtu))
	}
	// Tell the badge we are subscribed; it starts the handshake on this byte.
	if _, e := rx.WriteWithoutResponse([]byte{0}); e != nil {
		return fmt.Errorf("signal badge: %w", e)
	}
	b.status(bridgectl.Status{State: "connected", Badge: id})
	b.Log.Info("bluetooth link up", "badge", id, "chunk", chunk)
	go func() {
		buf := make([]byte, 2048)
		for {
			n, e := conn.Read(buf)
			if e != nil {
				fail(e)
				return
			}
			for p := buf[:n]; len(p) > 0; {
				m := min(chunk, len(p))
				if _, e := rx.WriteWithoutResponse(p[:m]); e != nil {
					fail(fmt.Errorf("write to badge: %w", e))
					return
				}
				p = p[m:]
			}
		}
	}()
	// The library has no per-device disconnect callback on every platform, so poll.
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-sctx.Done():
			if ctx.Err() != nil {
				return nil
			}
			return err
		case <-t.C:
			if ok, e := dev.Connected(); e == nil && !ok {
				fail(errors.New("badge disconnected"))
			}
		}
	}
}

// maxAttr is the longest attribute value Bluetooth allows (Core spec, ATT), and
// the size of the badge's receive buffer: a longer write arrives cut short.
const maxAttr = 512

// writeChunk is the most to write at once for a negotiated ATT MTU: the MTU
// less the 3-byte header, never more than maxAttr. Linux (BlueZ) negotiates
// 517, which would otherwise give 514.
func writeChunk(mtu int) int {
	if mtu <= 23 {
		return 20
	}
	return min(mtu-3, maxAttr)
}
