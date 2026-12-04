package integration

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/badge"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

// TestBadgeChannelInterop runs the badge app's own MicroPython channel code
// (under CPython) against the Go link listener and answers a question.
func TestBadgeChannelInterop(t *testing.T) {
	for _, bin := range []string{"python3", "openssl"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not installed", bin)
		}
	}
	key := bytes.Repeat([]byte{0x5a}, 32)
	store := requests.NewStore(nil)
	w := &badge.Wireless{
		Addr:  "127.0.0.1:0",
		Keys:  func(id string) ([]byte, bool) { return key, id == "0a1b2c3d" },
		Store: store,
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	go w.Run(ctx)
	for i := 0; w.Bound() == "" && i < 100; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	req, err := store.Create(requests.NewRequest{SessionID: "s1", Agent: "copilot", Question: "Pick a color", Choices: []string{"Red", "Green", "Blue"}, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	host, port, _ := strings.Cut(w.Bound(), ":")
	cmd := exec.CommandContext(ctx, "python3", "testdata/badge_channel.py", "../../app/badge/companion/__init__.py", host, port, "0a1b2c3d", "5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("badge channel: %v\n%s", err, out)
	}
	got, _ := store.Get(req.ID)
	if got.Answer == nil || got.Answer.Choice != "Blue" {
		t.Fatalf("answer not applied: %+v\n%s", got, out)
	}
}
