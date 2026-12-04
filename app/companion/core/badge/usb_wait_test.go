package badge

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestUSBWaitsQuietlyWithoutABadge(t *testing.T) {
	if _, err := FindPort(); err == nil {
		t.Skip("a badge is plugged in")
	}
	defer func(d time.Duration) { usbIdlePoll = d }(usbIdlePoll)
	usbIdlePoll = 10 * time.Millisecond

	var buf bytes.Buffer
	u := &USB{Log: slog.New(slog.NewTextHandler(&buf, nil))}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	u.Run(ctx)

	out := buf.String()
	if n := strings.Count(out, "no badge on USB"); n != 1 {
		t.Fatalf("logged the wait %d times, want once:\n%s", n, out)
	}
	if strings.Contains(out, "level=WARN") {
		t.Fatalf("warned while simply waiting for USB:\n%s", out)
	}
}
