package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// mutedFile holds the scopes muted from the badge, e.g. "repo:web".
const mutedFile = "muted.json"

// LoadMuted reads the muted scopes; a missing file means none.
func LoadMuted(dir string) ([]string, error) {
	b, err := os.ReadFile(filepath.Join(dir, mutedFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v struct {
		Muted []string `json:"muted"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	return v.Muted, nil
}

// SaveMuted writes the muted scopes atomically.
func SaveMuted(dir string, scopes []string) error {
	if scopes == nil {
		scopes = []string{}
	}
	return writeJSON(filepath.Join(dir, mutedFile), map[string][]string{"muted": scopes})
}

// parkedFile holds what was snoozed or dismissed from the badge.
const parkedFile = "parked.json"

// LoadParked decodes the saved snoozes and dismissals into v; a missing file
// leaves v untouched.
func LoadParked(dir string, v any) error {
	b, err := os.ReadFile(filepath.Join(dir, parkedFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// SaveParked writes the snoozes and dismissals atomically.
func SaveParked(dir string, v any) error {
	return writeJSON(filepath.Join(dir, parkedFile), v)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
