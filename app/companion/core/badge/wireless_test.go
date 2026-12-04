package badge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/link"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

func startWireless(t *testing.T, key []byte) (*Wireless, *requests.Store) {
	t.Helper()
	store := requests.NewStore(nil)
	w := &Wireless{
		Addr:  "127.0.0.1:0",
		Keys:  func(id string) ([]byte, bool) { return key, id == "0a1b2c3d" },
		Store: store,
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go w.Run(ctx)
	for i := 0; w.Bound() == "" && i < 100; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	return w, store
}

func TestWirelessAnswerRoundTrip(t *testing.T) {
	key := bytes.Repeat([]byte{3}, link.KeySize)
	w, store := startWireless(t, key)
	req, err := store.Create(requests.NewRequest{SessionID: "s1", Agent: "copilot", Question: "Pick", Choices: []string{"Red", "Blue"}, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}

	c, err := net.Dial("tcp", w.Bound())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	lc, err := link.Dial(c, "0a1b2c3d", key)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(lc, "%s{\"t\":\"hello\"}\n", LinePrefix)

	r := bufio.NewReader(lc)
	var sync syncMsg
	for len(sync.Reqs) == 0 {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal([]byte(line), &sync)
	}
	// A pending request can be synced before the session handles hello.
	via, up := w.Link()
	for i := 0; !up && i < 100; i++ {
		time.Sleep(10 * time.Millisecond)
		via, up = w.Link()
	}
	if !up || via != "ble:0a1b2c3d" {
		t.Fatalf("link = %q %v", via, up)
	}
	fmt.Fprintf(lc, "%s{\"t\":\"ans\",\"id\":%q,\"v\":%d,\"s\":\"s1\",\"c\":1}\n", LinePrefix, req.ID, req.Version)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(line, `"t":"res"`) {
			if !strings.Contains(line, `"ok":true`) {
				t.Fatalf("rejected: %s", line)
			}
			break
		}
	}
	got, _ := store.Get(req.ID)
	if got.Answer == nil || got.Answer.Choice != "Blue" {
		t.Fatalf("answer not stored: %+v", got)
	}
}

func TestWirelessRejectsWrongKey(t *testing.T) {
	w, _ := startWireless(t, bytes.Repeat([]byte{3}, link.KeySize))
	c, err := net.Dial("tcp", w.Bound())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := link.Dial(c, "0a1b2c3d", bytes.Repeat([]byte{4}, link.KeySize)); err == nil {
		t.Fatal("handshake succeeded with wrong key")
	}
	if _, up := w.Link(); up {
		t.Fatal("link up after failed handshake")
	}
}

func TestWirelessWaitsForBusyPort(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := busy.Addr().String()
	w := &Wireless{Addr: addr, Keys: func(string) ([]byte, bool) { return nil, false },
		Store: requests.NewStore(nil), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	time.Sleep(200 * time.Millisecond) // Run is retrying while the port is taken
	busy.Close()
	for i := 0; w.Bound() == "" && i < 200; i++ {
		select {
		case err := <-done:
			t.Fatalf("Run gave up: %v", err)
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	if w.Bound() != addr {
		t.Fatalf("bound %q, want %q", w.Bound(), addr)
	}
}
