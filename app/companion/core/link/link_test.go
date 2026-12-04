package link

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"testing"
)

var testKey = bytes.Repeat([]byte{7}, KeySize)

func pair(t *testing.T, badgeKey []byte) (host, badge *Conn, hostErr, badgeErr error) {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	done := make(chan struct{})
	go func() {
		defer close(done)
		badge, badgeErr = Dial(b, "0a1b2c3d", badgeKey)
		if badgeErr != nil {
			b.Close()
		}
	}()
	host, _, hostErr = Accept(a, func(id string) ([]byte, bool) { return testKey, id == "0a1b2c3d" })
	if hostErr != nil {
		a.Close()
	}
	<-done
	return
}

func TestRoundTrip(t *testing.T) {
	host, badge, he, be := pair(t, testKey)
	if he != nil || be != nil {
		t.Fatalf("handshake: %v %v", he, be)
	}
	go func() {
		badge.Write([]byte("@B hello\n"))
		badge.Write(bytes.Repeat([]byte("x"), MaxPlaintext+10))
		badge.Write([]byte("\n"))
	}()
	r := bufio.NewReader(host)
	if l, _ := r.ReadString('\n'); l != "@B hello\n" {
		t.Fatalf("got %q", l)
	}
	if l, _ := r.ReadString('\n'); len(l) != MaxPlaintext+11 {
		t.Fatalf("got len %d", len(l))
	}
	go host.Write([]byte("sync\n"))
	if l, _ := bufio.NewReader(badge).ReadString('\n'); l != "sync\n" {
		t.Fatalf("got %q", l)
	}
}

func TestWrongKey(t *testing.T) {
	_, _, he, be := pair(t, bytes.Repeat([]byte{8}, KeySize))
	if !errors.Is(be, ErrAuth) {
		t.Fatalf("badge err = %v, want ErrAuth", be)
	}
	if he == nil {
		t.Fatal("host accepted wrong key")
	}
}

func TestUnknownBadge(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	go func() { Dial(b, "ffffffff", testKey); b.Close() }()
	if _, _, err := Accept(a, func(string) ([]byte, bool) { return nil, false }); !errors.Is(err, ErrUnknown) {
		t.Fatalf("err = %v", err)
	}
}

// capture returns the raw frames a Conn writes.
func capture(t *testing.T, msgs ...string) (*Conn, []byte) {
	t.Helper()
	var buf bytes.Buffer
	nb, nh := make([]byte, nonceSize), make([]byte, nonceSize)
	w, _ := newConn(&struct {
		io.Reader
		io.Writer
	}{bytes.NewReader(nil), &buf}, testKey, nb, nh, "b2h", "h2b")
	for _, m := range msgs {
		w.Write([]byte(m))
	}
	return w, buf.Bytes()
}

func reader(raw []byte) *Conn {
	nb, nh := make([]byte, nonceSize), make([]byte, nonceSize)
	c, _ := newConn(&struct {
		io.Reader
		io.Writer
	}{bytes.NewReader(raw), io.Discard}, testKey, nb, nh, "h2b", "b2h")
	return c
}

func TestTamperRejected(t *testing.T) {
	_, raw := capture(t, "ans r1 Blue\n")
	raw[12] ^= 1
	if _, err := reader(raw).Read(make([]byte, 64)); !errors.Is(err, ErrAuth) {
		t.Fatalf("err = %v", err)
	}
}

func TestReplayRejected(t *testing.T) {
	_, raw := capture(t, "ans r1 Blue\n")
	dup := append(append([]byte{}, raw...), raw...)
	c := reader(dup)
	buf := make([]byte, 64)
	if _, err := c.Read(buf); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(buf); !errors.Is(err, ErrBadCounter) {
		t.Fatalf("err = %v", err)
	}
}

func TestKnownVector(t *testing.T) {
	// Pins the wire format so the MicroPython implementation can be checked
	// against the same bytes.
	_, raw := capture(t, "hi")
	want := "001a0000000000000000"
	if got := bytes.ToLower([]byte(hexs(raw[:10]))); string(got) != want {
		t.Fatalf("header %s", got)
	}
	if len(raw) != 2+8+2+tagSize {
		t.Fatalf("len %d", len(raw))
	}
}

func hexs(b []byte) string {
	const d = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, d[c>>4], d[c&15])
	}
	return string(out)
}
