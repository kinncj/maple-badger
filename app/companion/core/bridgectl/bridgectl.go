// Package bridgectl is the Bluetooth bridge's control surface shared by the
// companion and the maple-badger-ble helper: status file, single-instance lock, and
// the watchdog. It must not import Bluetooth code: on macOS merely linking it
// makes the process need an app bundle.
package bridgectl

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/config"
)

// HelperName is the Bluetooth helper binary, installed next to badger.
const HelperName = "maple-badger-ble"

const namePrefix = "badger-"

// AdvertisedName is what a badge advertises over Bluetooth.
func AdvertisedName(id string) string { return namePrefix + id }

// BadgeID extracts the badge ID from an advertised name.
func BadgeID(name string) (string, bool) {
	id, ok := strings.CutPrefix(name, namePrefix)
	return id, ok && id != ""
}

// Status is the bridge's last reported state.
type Status struct {
	State   string    `json:"state"` // starting, scanning, connected, error, stopped
	Badge   string    `json:"badge,omitempty"`
	Error   string    `json:"error,omitempty"`
	PID     int       `json:"pid"`
	Updated time.Time `json:"updated"`
}

func StatusPath(home string) string { return filepath.Join(home, "ble-bridge.json") }

// WriteStatus records s atomically.
func WriteStatus(home string, s Status) {
	s.PID, s.Updated = os.Getpid(), time.Now().UTC()
	buf, _ := json.Marshal(s)
	p := StatusPath(home)
	tmp := p + ".tmp" + strconv.Itoa(os.Getpid())
	if os.WriteFile(tmp, buf, 0o600) == nil {
		_ = os.Rename(tmp, p)
	}
}

// ReadStatus reads the status file; ok is false when there is none.
func ReadStatus(home string) (Status, bool) {
	buf, err := os.ReadFile(StatusPath(home))
	if err != nil {
		return Status{}, false
	}
	var s Status
	return s, json.Unmarshal(buf, &s) == nil
}

var ErrRunning = errors.New("a Bluetooth bridge is already running")

// Lock holds an exclusive lock for the life of the process so only one
// bridge talks to the radio.
func Lock(home string) (*os.File, error) {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(home, "ble-bridge.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, ErrRunning
	}
	return f, nil
}

// Running reports whether a bridge holds the lock.
func Running(home string) bool {
	f, err := Lock(home)
	if err != nil {
		return errors.Is(err, ErrRunning)
	}
	f.Close()
	return false
}

// LinkAddr is the loopback address of the companion's link listener.
func LinkAddr(s config.Settings) string { return "127.0.0.1:" + strconv.Itoa(s.LinkPort) }

// Watchdog cancels when Bluetooth is turned off in saved settings or the
// companion stops answering on its link port for three checks in a row.
func Watchdog(ctx context.Context, cancel context.CancelFunc, home string, every time.Duration, why func(string)) {
	misses := 0
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		cur := config.DefaultSettings()
		if st, err := config.LoadSettings(home); err == nil {
			cur = st.Get()
		}
		if !cur.BLEEnabled {
			why("bluetooth turned off in settings")
			cancel()
			return
		}
		c, err := net.DialTimeout("tcp", LinkAddr(cur), time.Second)
		if err != nil {
			if misses++; misses >= 3 {
				why("companion is not running")
				cancel()
				return
			}
			continue
		}
		c.Close()
		misses = 0
	}
}

// Paired reloads the pairing store on each lookup, so a badge paired after
// the bridge started is still accepted.
func Paired(home string) func(string) bool {
	return func(id string) bool {
		st, err := config.LoadBadges(home)
		if err != nil {
			return false
		}
		_, ok := st.Key(id)
		return ok
	}
}
