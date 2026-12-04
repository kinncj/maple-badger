package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Settings are the user-editable companion preferences, persisted in
// $BADGER_HOME/config.json. Every field has a `maple-badger serve` flag equivalent.
type Settings struct {
	BadgePort            string `json:"badge_port"`             // auto, none, or a device path
	HerdrEnabled         bool   `json:"herdr_enabled"`          // mirror Herdr agent states
	HerdrIntervalSeconds int    `json:"herdr_interval_seconds"` // poll interval for Herdr and Rex
	RexEnabled           bool   `json:"rex_enabled"`            // mirror agents running in Rex terminals
	DefaultTTLSeconds    int    `json:"default_ttl_seconds"`    // used when an agent omits --ttl
	WiFiEnabled          bool   `json:"wifi_enabled"`           // accept paired badges over the LAN
	BLEEnabled           bool   `json:"ble_enabled"`            // run the Bluetooth bridge
	LinkPort             int    `json:"link_port"`              // TCP port for the encrypted badge link
	Lights               string `json:"lights"`                 // case-light patterns: all, questions, off
	DNDLights            bool   `json:"dnd_lights"`             // keep case lights on while the badge is face-down
	GitHubEnabled        bool   `json:"github_enabled"`         // mirror pull requests that need you, via gh
	TailnetEnabled       bool   `json:"tailnet_enabled"`        // serve the agent API on this machine's Tailscale address
}

func DefaultSettings() Settings {
	return Settings{BadgePort: "auto", HerdrEnabled: true, HerdrIntervalSeconds: 2, RexEnabled: true, DefaultTTLSeconds: 300, LinkPort: 7342, Lights: LightsAll, DNDLights: true}
}

var ErrInvalidSettings = errors.New("invalid settings")

// Case-light modes. "all" signals every state; "questions" only a waiting question.
const (
	LightsAll       = "all"
	LightsQuestions = "questions"
	LightsOff       = "off"
)

func (s Settings) Validate() error {
	p := strings.TrimSpace(s.BadgePort)
	switch {
	case p == "auto" || p == "none":
	case strings.HasPrefix(p, "/dev/") && !strings.ContainsAny(p, " \t\n"):
	case strings.HasPrefix(strings.ToUpper(p), "COM") && len(p) <= 6:
	default:
		return fmt.Errorf("%w: badge_port must be auto, none, or a device path", ErrInvalidSettings)
	}
	if s.HerdrIntervalSeconds < 1 || s.HerdrIntervalSeconds > 60 {
		return fmt.Errorf("%w: herdr_interval_seconds must be 1-60", ErrInvalidSettings)
	}
	if s.DefaultTTLSeconds < 5 || s.DefaultTTLSeconds > 3600 {
		return fmt.Errorf("%w: default_ttl_seconds must be 5-3600", ErrInvalidSettings)
	}
	if s.LinkPort < 1024 || s.LinkPort > 65535 {
		return fmt.Errorf("%w: link_port must be 1024-65535", ErrInvalidSettings)
	}
	switch s.Lights {
	case LightsAll, LightsQuestions, LightsOff:
	default:
		return fmt.Errorf("%w: lights must be all, questions, or off", ErrInvalidSettings)
	}
	return nil
}

func (s Settings) HerdrInterval() time.Duration {
	return time.Duration(s.HerdrIntervalSeconds) * time.Second
}

func (s Settings) DefaultTTL() time.Duration {
	return time.Duration(s.DefaultTTLSeconds) * time.Second
}

// SettingsStore holds the saved settings, the live settings (saved plus this
// run's flag overrides), and persists changes. Overrides are never saved.
type SettingsStore struct {
	mu        sync.RWMutex
	path      string
	saved     Settings
	cur       Settings
	overrides []func(*Settings)
	onChange  []func(Settings)
}

// LoadSettings reads config.json from dir, falling back to defaults for a
// missing file. A corrupt file is an error rather than a silent reset.
func LoadSettings(dir string) (*SettingsStore, error) {
	st := &SettingsStore{path: filepath.Join(dir, "config.json"), saved: DefaultSettings(), cur: DefaultSettings()}
	b, err := os.ReadFile(st.path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	s := DefaultSettings()
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", st.path, err)
	}
	if err := s.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", st.path, err)
	}
	st.saved, st.cur = s, s
	return st, nil
}

// Get returns the live settings, including this run's overrides.
func (st *SettingsStore) Get() Settings {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.cur
}

// Saved returns the settings as stored, without this run's overrides. Edit
// these and pass them to Save; editing Get would persist the overrides.
func (st *SettingsStore) Saved() Settings {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.saved
}

// Override changes the live settings for this run only (explicit serve flags).
// f is re-applied after every Save, so it must only assign fields.
func (st *SettingsStore) Override(f func(*Settings)) {
	st.mu.Lock()
	st.overrides = append(st.overrides, f)
	f(&st.cur)
	st.mu.Unlock()
}

// OnChange registers a callback run after every successful Save.
func (st *SettingsStore) OnChange(f func(Settings)) {
	st.mu.Lock()
	st.onChange = append(st.onChange, f)
	st.mu.Unlock()
}

func (st *SettingsStore) Save(s Settings) error {
	s.BadgePort = strings.TrimSpace(s.BadgePort)
	if err := s.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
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
	if err := os.Rename(tmp, st.path); err != nil {
		return err
	}
	st.mu.Lock()
	st.saved, st.cur = s, s
	for _, f := range st.overrides {
		f(&st.cur)
	}
	live := st.cur
	hooks := append([]func(Settings){}, st.onChange...)
	st.mu.Unlock()
	for _, f := range hooks {
		f(live)
	}
	return nil
}
