package badge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

func TestSnapshotCarriesLightsMode(t *testing.T) {
	mode := "questions"
	s := &Session{Store: requests.NewStore(nil), Lights: func() LightPrefs { return LightPrefs{Mode: mode} }}
	if got := s.snapshot().Lights; got != "questions" {
		t.Fatalf("lt = %q, want questions", got)
	}
	mode = "off"
	if got := s.snapshot().Lights; got != "off" {
		t.Fatalf("lt = %q after change, want off", got)
	}
	// DND off must still be sent, or the badge keeps its default (on).
	if b, _ := json.Marshal(s.snapshot()); !strings.Contains(string(b), `"dl":false`) {
		t.Fatalf("sync %s lacks dl:false", b)
	}
	if got := (&Session{Store: requests.NewStore(nil)}).snapshot().Lights; got != "" {
		t.Fatalf("lt = %q without a source, want empty", got)
	}
}

// silentBadge accepts syncs but never answers, like a badge that reset to its menu.
type silentBadge struct{ r *io.PipeReader }

func (b silentBadge) Read(p []byte) (int, error) { return b.r.Read(p) }
func (silentBadge) Write(p []byte) (int, error)  { return len(p), nil }

func TestSessionEndsWhenBadgeGoesSilent(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	s := &Session{Store: requests.NewStore(nil), Silence: 50 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go func() {
		// One message keeps it alive past the first deadline, then nothing.
		_, _ = w.Write([]byte(LinePrefix + `{"t":"ping"}` + "\n"))
	}()
	if err := s.Run(ctx, silentBadge{r}); !errors.Is(err, ErrBadgeSilent) {
		t.Fatalf("Run = %v, want ErrBadgeSilent", err)
	}
}

func TestHelloLogsErrorFromEarlierRun(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	var logs lockedBuf
	s := &Session{
		Store:   requests.NewStore(nil),
		Silence: 50 * time.Millisecond,
		Log:     slog.New(slog.NewTextHandler(&logs, nil)),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go func() {
		_, _ = w.Write([]byte(LinePrefix + `{"t":"hello","v":1,"err":"Traceback: MemoryError"}` + "\n"))
	}()
	_ = s.Run(ctx, silentBadge{r})
	if out := logs.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "MemoryError") {
		t.Fatalf("logs = %q, want a warning with the traceback", out)
	}
}

// lockedBuf is a log sink safe to read while the session's reader still runs.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestPingReportsDeskReading(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	var mu sync.Mutex
	var got []Device
	s := &Session{Store: requests.NewStore(nil), Silence: 50 * time.Millisecond, OnDevice: func(d Device) {
		mu.Lock()
		got = append(got, d)
		mu.Unlock()
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go func() {
		_, _ = w.Write([]byte(LinePrefix + `{"t":"ping"}` + "\n")) // older app: no reading
		_, _ = w.Write([]byte(LinePrefix + `{"t":"ping","mf":2097152,"dnd":true,"bl":10,"b":64,"ch":false,"lx":220}` + "\n"))
	}()
	_ = s.Run(ctx, silentBadge{r})
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("readings = %d, want 1", len(got))
	}
	d := got[0]
	if !d.DND || d.Charging || *d.Battery != 64 || *d.Light != 220 || *d.Backlight != 10 || *d.MemFreeKB != 2048 {
		t.Fatalf("reading = %+v", d)
	}
}

func TestWaitSettledRestartsOnGap(t *testing.T) {
	var mu sync.Mutex
	up := true
	set := func(v bool) { mu.Lock(); up = v; mu.Unlock() }
	present := func() bool { mu.Lock(); defer mu.Unlock(); return up }

	// A second reset mid-wait (like an install) pushes the launch out.
	go func() {
		time.Sleep(60 * time.Millisecond)
		set(false)
		time.Sleep(30 * time.Millisecond)
		set(true)
	}()
	start := time.Now()
	if err := waitSettled(context.Background(), present, 100*time.Millisecond, 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if el := time.Since(start); el < 180*time.Millisecond {
		t.Fatalf("settled after %v, want the gap to restart the wait", el)
	}

	set(false)
	if err := waitSettled(context.Background(), present, 20*time.Millisecond, 5*time.Millisecond); !errors.Is(err, errBadgeGone) {
		t.Fatalf("missing port: err = %v, want errBadgeGone", err)
	}
}

func TestActOpensAndTriages(t *testing.T) {
	store := requests.NewStore(nil)
	store.SyncSource("github", []requests.Status{{Key: "github:u", Agent: "web#7", State: "blocked", Text: "x", Kind: requests.KindPR, URL: "https://github.com/o/web/pull/7"}})
	var opened string
	s := &Session{Store: store, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Open: func(u string) error { opened = u; return nil }}
	a := s.snapshot().Agents[0]
	if a.Kind != "pr" || a.Open != 1 || a.Mute != "repo web" {
		t.Fatalf("wire agent %+v", a)
	}
	if res := s.act(a.ID, "open"); !res.OK || opened != "https://github.com/o/web/pull/7" {
		t.Fatalf("open: %+v opened %q", res, opened)
	}
	if res := s.act(a.ID, "dismiss"); !res.OK || res.Act != "dismiss" {
		t.Fatalf("dismiss: %+v", res)
	}
	if len(s.snapshot().Agents) != 0 {
		t.Fatal("dismissed item still synced")
	}
	if res := s.act(a.ID, "snooze"); res.OK || res.Why != "gone" {
		t.Fatalf("act on hidden item: %+v", res)
	}
}

func TestActUnmutesFromBadge(t *testing.T) {
	store := requests.NewStore(nil)
	store.SyncSource("github", []requests.Status{{Key: "github:u", Agent: "web#7", State: "blocked", Text: "x", Kind: requests.KindPR}})
	s := &Session{Store: store, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if res := s.act(s.snapshot().Agents[0].ID, "mute"); !res.OK {
		t.Fatalf("mute: %+v", res)
	}
	snap := s.snapshot()
	if len(snap.Agents) != 0 || len(snap.Muted) != 1 || snap.Muted[0].Label != "repo web" {
		t.Fatalf("after mute: %+v", snap)
	}
	if res := s.act(snap.Muted[0].ID, "unmute"); !res.OK || res.Act != "unmute" {
		t.Fatalf("unmute: %+v", res)
	}
	if snap := s.snapshot(); len(snap.Agents) != 1 || len(snap.Muted) != 0 {
		t.Fatalf("after unmute: %+v", snap)
	}
	if res := s.act(snap.Muted[0].ID, "unmute"); res.OK || res.Why != "gone" {
		t.Fatalf("second unmute: %+v", res)
	}
}

func TestSnapshotListsEveryMutedScope(t *testing.T) {
	store := requests.NewStore(nil)
	var sts []requests.Status
	for i := range 12 {
		sts = append(sts, requests.Status{Key: fmt.Sprintf("github:%d", i), Agent: fmt.Sprintf("repo%d#1", i), State: "blocked", Text: "x", Kind: requests.KindPR})
	}
	store.SyncSource("github", sts)
	s := &Session{Store: store, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for range 12 {
		if res := s.act(s.snapshot().Agents[0].ID, "mute"); !res.OK {
			t.Fatalf("mute: %+v", res)
		}
	}
	snap := s.snapshot()
	if len(snap.Muted) != 12 {
		t.Fatalf("muted on badge = %d, want 12", len(snap.Muted))
	}
	if res := s.act(snap.Muted[11].ID, "unmute"); !res.OK {
		t.Fatalf("unmute the 12th: %+v", res)
	}
}

func TestActUnparksFromBadge(t *testing.T) {
	store := requests.NewStore(nil)
	store.SyncSource("github", []requests.Status{{Key: "github:u", Agent: "web#7", State: "blocked", Text: "x", Kind: requests.KindPR}})
	s := &Session{Store: store, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if res := s.act(s.snapshot().Agents[0].ID, "dismiss"); !res.OK {
		t.Fatalf("dismiss: %+v", res)
	}
	if snap := s.snapshot(); len(snap.Agents) != 0 || snap.Parked != 1 {
		t.Fatalf("after dismiss: %+v", snap)
	}
	if res := s.act("~pk", "unpark"); !res.OK {
		t.Fatalf("unpark: %+v", res)
	}
	if snap := s.snapshot(); len(snap.Agents) != 1 || snap.Parked != 0 {
		t.Fatalf("after unpark: %+v", snap)
	}
	if res := s.act("~pk", "unpark"); res.OK || res.Why != "gone" {
		t.Fatalf("second unpark: %+v", res)
	}
}
