package bridgectl

import (
	"errors"
	"testing"
)

func TestLockIsExclusiveAndStatusRoundTrips(t *testing.T) {
	home := t.TempDir()
	if Running(home) {
		t.Fatal("running before lock")
	}
	f, err := Lock(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(home); !errors.Is(err, ErrRunning) || !Running(home) {
		t.Fatalf("second lock: %v", err)
	}
	f.Close()
	if Running(home) {
		t.Fatal("still running after release")
	}
	WriteStatus(home, Status{State: "connected", Badge: "ab12"})
	if s, ok := ReadStatus(home); !ok || s.State != "connected" || s.Badge != "ab12" || s.PID == 0 {
		t.Fatalf("status %+v %v", s, ok)
	}
	if id, ok := BadgeID(AdvertisedName("ab12")); !ok || id != "ab12" {
		t.Fatal("badge id round trip")
	}
	if _, ok := BadgeID("badger-"); ok {
		t.Fatal("empty id accepted")
	}
}
