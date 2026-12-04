package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBadgeStorePersistsPrivately(t *testing.T) {
	dir := t.TempDir()
	st, err := LoadBadges(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewPairing("")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Put(b); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, "badges.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v err %v", fi.Mode(), err)
	}
	again, err := LoadBadges(dir)
	if err != nil {
		t.Fatal(err)
	}
	if k, ok := again.Key(b.ID); !ok || len(k) != 32 {
		t.Fatalf("key not reloaded")
	}
	if err := again.Delete(b.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Key(b.ID); ok {
		t.Fatal("deleted badge still present")
	}
}
