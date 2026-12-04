package badge

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestReadInfoCache(t *testing.T) {
	u := &USB{}
	u.setInfo(&Info{BadgeID: "abc"})

	// Cached: answered without a USB job, so without pausing the badge app.
	info, err := ReadInfo(context.Background(), u)
	if err != nil || info.BadgeID != "abc" {
		t.Fatalf("cached ReadInfo = %+v, %v", info, err)
	}

	short := func() context.Context {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		t.Cleanup(cancel)
		return ctx
	}
	// Fresh bypasses the cache; with no USB session it must try (and fail).
	if _, err := ReadInfo(Fresh(short()), u); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("fresh ReadInfo err = %v, want deadline", err)
	}
	if _, ok := u.cachedInfo(); !ok {
		t.Fatal("a failed read-only query must keep the cache")
	}

	// Any other job may change the badge, so it drops the cache.
	_, _ = u.Exec(short(), []byte("pass"), time.Second)
	if _, ok := u.cachedInfo(); ok {
		t.Fatal("Exec must invalidate the cached Info")
	}
}

func TestMemWatchWarnsOnceWhenLow(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	var m memWatch
	m.observe(log, 7<<20)
	m.observe(log, lowMemory-1)
	m.observe(log, lowMemory-2)
	if n := strings.Count(buf.String(), "badge memory low"); n != 1 {
		t.Fatalf("low-memory warnings = %d, want 1:\n%s", n, buf.String())
	}
}
