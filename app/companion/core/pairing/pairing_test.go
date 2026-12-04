package pairing

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/kinncj/maple-badger/app/companion/core/badge"
	"github.com/kinncj/maple-badger/app/companion/core/config"
)

func service(t *testing.T) *Service {
	t.Helper()
	dir := t.TempDir()
	b, err := config.LoadBadges(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := config.LoadSettings(dir)
	if err != nil {
		t.Fatal(err)
	}
	return &Service{Badges: b, Settings: s, Hosts: func() []string { return []string{"192.168.1.5"} }}
}

func TestPairNeedsTransportThenUSB(t *testing.T) {
	s := service(t)
	if _, err := s.Pair(context.Background(), Request{}); !errors.Is(err, ErrNoTransport) {
		t.Fatalf("got %v", err)
	}
	if _, err := s.Pair(context.Background(), Request{BLE: true}); !errors.Is(err, badge.ErrNoUSB) {
		t.Fatalf("got %v", err)
	}
}

func TestStatusNeverIncludesKey(t *testing.T) {
	s := service(t)
	b, _ := config.NewPairing("ab12")
	b.BLE = true
	if err := s.Badges.Put(b); err != nil {
		t.Fatal(err)
	}
	st := s.Status(context.Background())
	if st.USB || len(st.Pairings) != 1 || st.Pairings[0].ID != "ab12" || !st.Pairings[0].BLE {
		t.Fatalf("status %+v", st)
	}
	out, _ := json.Marshal(st)
	if strings.Contains(string(out), b.Key) {
		t.Fatal("status leaked the pairing key")
	}
}

func TestWithNamePutsNameFirstOnlyWhenReachable(t *testing.T) {
	if got := withName("mac.local", []string{"192.168.1.9"}); !reflect.DeepEqual(got, []string{"mac.local", "192.168.1.9"}) {
		t.Fatalf("got %v", got)
	}
	if got := withName("mac.local", nil); len(got) != 0 {
		t.Fatalf("name without an address: %v", got)
	}
}

func TestRankHostsPrefersHomeLANAndCaps(t *testing.T) {
	got := rankHosts([]string{"172.16.0.2", "10.0.0.4", "192.168.1.9", "100.64.0.1", "10.1.1.1"})
	want := []string{"192.168.1.9", "10.0.0.4", "10.1.1.1", "172.16.0.2"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}
