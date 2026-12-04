// Package config resolves where the companion keeps its local state.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const DefaultAddr = "127.0.0.1:7341"

func Home() (string, error) {
	if h := os.Getenv("BADGER_HOME"); h != "" {
		return h, nil
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "badger"), nil
	}
	// ~/.config on macOS too, so CLI users find it where they expect.
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".config", "badger"), nil
}

// EnsureToken returns the API token, creating a random one (0600) on first use.
func EnsureToken() (string, error) {
	dir, err := Home()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "token")
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return strings.TrimSpace(string(b)), nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(buf)
	if err := os.WriteFile(path, []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	return tok, nil
}

func WriteEndpoint(addr string) error {
	dir, err := Home()
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "endpoint"), []byte(addr+"\n"), 0o600)
}

// Client returns the base URL and token a CLI client should use.
func Client() (url, token string, err error) {
	url, token = os.Getenv("BADGER_URL"), os.Getenv("BADGER_TOKEN")
	dir, herr := Home()
	if url == "" {
		addr := DefaultAddr
		if herr == nil {
			if b, e := os.ReadFile(filepath.Join(dir, "endpoint")); e == nil {
				addr = strings.TrimSpace(string(b))
			}
		}
		url = "http://" + addr
	}
	if token == "" {
		if herr != nil {
			return "", "", herr
		}
		b, e := os.ReadFile(filepath.Join(dir, "token"))
		if e != nil {
			return "", "", errors.New("no companion token found; is `maple-badger serve` running?")
		}
		token = strings.TrimSpace(string(b))
	}
	return strings.TrimRight(url, "/"), token, nil
}
