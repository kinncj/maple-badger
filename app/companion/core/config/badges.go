package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Badge is one paired badge. Key is the shared secret for the encrypted
// wireless link; it never leaves this machine except over USB to the badge.
type Badge struct {
	ID       string    `json:"id"`
	Key      string    `json:"key"` // hex, 32 bytes
	Name     string    `json:"name,omitempty"`
	PairedAt time.Time `json:"paired_at"`
	WiFi     bool      `json:"wifi"`
	BLE      bool      `json:"ble"`
}

// KeyBytes decodes the shared key.
func (b Badge) KeyBytes() ([]byte, bool) {
	k, err := hex.DecodeString(b.Key)
	return k, err == nil && len(k) == 32
}

// BadgeStore persists pairings in $BADGER_HOME/badges.json (0600).
type BadgeStore struct {
	mu     sync.RWMutex
	path   string
	badges map[string]Badge
}

func LoadBadges(dir string) (*BadgeStore, error) {
	st := &BadgeStore{path: filepath.Join(dir, "badges.json"), badges: map[string]Badge{}}
	b, err := os.ReadFile(st.path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Badge
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("%s: %w", st.path, err)
	}
	for _, x := range list {
		st.badges[x.ID] = x
	}
	return st, nil
}

// Key returns the shared key for a badge ID.
func (st *BadgeStore) Key(id string) ([]byte, bool) {
	st.mu.RLock()
	b, ok := st.badges[id]
	st.mu.RUnlock()
	if !ok {
		return nil, false
	}
	return b.KeyBytes()
}

func (st *BadgeStore) Get(id string) (Badge, bool) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	b, ok := st.badges[id]
	return b, ok
}

func (st *BadgeStore) List() []Badge {
	st.mu.RLock()
	out := make([]Badge, 0, len(st.badges))
	for _, b := range st.badges {
		out = append(out, b)
	}
	st.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].PairedAt.Before(out[j].PairedAt) })
	return out
}

// NewPairing returns a badge with a fresh ID and key, reusing the ID (but not
// the key) when re-pairing a known badge.
func NewPairing(id string) (Badge, error) {
	if id == "" {
		buf := make([]byte, 4)
		if _, err := rand.Read(buf); err != nil {
			return Badge{}, err
		}
		id = hex.EncodeToString(buf)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return Badge{}, err
	}
	return Badge{ID: id, Key: hex.EncodeToString(key), PairedAt: time.Now().UTC()}, nil
}

func (st *BadgeStore) Put(b Badge) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	next := make(map[string]Badge, len(st.badges)+1)
	for k, v := range st.badges {
		next[k] = v
	}
	next[b.ID] = b
	if err := st.write(next); err != nil {
		return err
	}
	st.badges = next
	return nil
}

func (st *BadgeStore) Delete(id string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.badges[id]; !ok {
		return nil
	}
	next := make(map[string]Badge, len(st.badges))
	for k, v := range st.badges {
		if k != id {
			next[k] = v
		}
	}
	if err := st.write(next); err != nil {
		return err
	}
	st.badges = next
	return nil
}

func (st *BadgeStore) write(m map[string]Badge) error {
	list := make([]Badge, 0, len(m))
	for _, b := range m {
		list = append(list, b)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(st.path), 0o700); err != nil {
		return err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, st.path)
}
