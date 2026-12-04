package badge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// AppSlug is the badge menu folder the companion installs into. The stock
// menu splits folder names on "_" and capitalises each word, so it shows
// "Maple Badger" (a hyphen would read "Maple-badger").
const AppSlug = "maple_badger"

// legacySlugs are folders earlier versions installed into. Install removes
// them, but only when they hold our app, so the menu has one entry.
var legacySlugs = []string{"agent_desk"}

// appMarker appears in every version of the badge app's docstring.
var appMarker = []byte("the badge side of MAPLE Badger")

// Info is what the companion can learn about a USB-connected badge.
type Info struct {
	BadgeID      string `json:"badge_id"`      // from /state/badger.json, empty when unpaired
	WiFiSSID     string `json:"wifi_ssid"`     // network saved in the badge's secrets.py
	AppInstalled bool   `json:"app_installed"` // the app is in the badge menu (current folder)
	Configured   string `json:"configured"`    // links in /state/badger.json, e.g. "wifi,ble"
}

const infoScript = `import json, os
r = {"badge_id": "", "wifi_ssid": "", "app_installed": False, "configured": ""}
try:
    import secrets
    r["wifi_ssid"] = getattr(secrets, "WIFI_SSID", "") or ""
except Exception:
    pass
try:
    with open("/state/badger.json") as f:
        c = json.load(f)
    r["badge_id"] = c.get("badge_id", "")
    r["configured"] = ",".join(k for k in ("wifi", "ble") if c.get(k))
except Exception:
    pass
try:
    os.stat("/system/apps/` + AppSlug + `/__init__.py")
    r["app_installed"] = True
except OSError:
    pass
print("@J" + json.dumps(r))
`

type freshKey struct{}

// Fresh makes ReadInfo ask the badge again instead of using its cache.
func Fresh(ctx context.Context) context.Context {
	return context.WithValue(ctx, freshKey{}, true)
}

// ReadInfo asks the badge what it has saved. Asking pauses and relaunches the
// badge app, so the answer is cached until the port reopens or another job
// (install, pair) runs.
func ReadInfo(ctx context.Context, u *USB) (Info, error) {
	if fresh, _ := ctx.Value(freshKey{}).(bool); !fresh {
		if info, ok := u.cachedInfo(); ok {
			return info, nil
		}
	}
	out, err := u.submit(ctx, usbJob{src: []byte(infoScript), timeout: 5 * time.Second, query: true})
	if err != nil {
		return Info{}, err
	}
	info, err := parseInfo(out)
	if err != nil {
		return info, err
	}
	u.setInfo(&info)
	return info, nil
}

func parseInfo(out string) (Info, error) {
	var info Info
	for _, line := range strings.Split(out, "\n") {
		if j, ok := strings.CutPrefix(strings.TrimSpace(line), "@J"); ok {
			err := json.Unmarshal([]byte(j), &info)
			return info, err
		}
	}
	return info, fmt.Errorf("unexpected badge output: %q", tail([]byte(out), 200))
}

// LinkConfig is written to /state/badger.json so the menu app can reach the
// companion without USB.
type LinkConfig struct {
	BadgeID  string   `json:"badge_id"`
	Key      string   `json:"key"` // hex
	Hosts    []string `json:"hosts"`
	Port     int      `json:"port"`
	WiFi     bool     `json:"wifi"`
	BLE      bool     `json:"ble"`
	SSID     string   `json:"ssid,omitempty"`     // empty: use the badge's secrets.py
	Password string   `json:"password,omitempty"` // only with SSID
}

// Provision writes the link config atomically on the badge.
func Provision(ctx context.Context, u *USB, c LinkConfig) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	// A JSON string literal is also a valid Python string literal.
	lit, err := json.Marshal(string(b))
	if err != nil {
		return err
	}
	src := fmt.Sprintf(`import os
try:
    os.mkdir("/state")
except OSError:
    pass
with open("/state/badger.json.tmp", "w") as f:
    f.write(%s)
try:
    os.remove("/state/badger.json")
except OSError:
    pass
os.rename("/state/badger.json.tmp", "/state/badger.json")
print("@OK")
`, lit)
	out, err := u.Exec(ctx, []byte(src), 5*time.Second)
	if err != nil {
		return err
	}
	if !strings.Contains(out, "@OK") {
		return fmt.Errorf("badge did not confirm: %q", tail([]byte(out), 200))
	}
	return nil
}

// Unprovision removes the link config, so the badge forgets this computer.
func Unprovision(ctx context.Context, u *USB) error {
	_, err := u.Exec(ctx, []byte(`import os
try:
    os.remove("/state/badger.json")
except OSError:
    pass
`), 5*time.Second)
	return err
}

// ErrNoVolume means the badge's USB disk did not appear.
var ErrNoVolume = errors.New("badge USB disk did not appear")

// volumeCandidates lists where the BADGER disk mounts.
func volumeCandidates() []string {
	if runtime.GOOS == "darwin" {
		return []string{"/Volumes/BADGER"}
	}
	user := os.Getenv("USER")
	return []string{"/media/" + user + "/BADGER", "/run/media/" + user + "/BADGER", "/media/BADGER"}
}

func findVolume() string {
	for _, v := range volumeCandidates() {
		if fi, err := os.Stat(filepath.Join(v, "apps")); err == nil && fi.IsDir() {
			return v
		}
	}
	return ""
}

// InstallApp copies the app into the badge menu. The badge's system disk is
// read-only while MicroPython runs, so this reboots it into USB-disk mode,
// writes the files, and ejects, which reboots it back to normal. A stock menu
// ignores icon.png and shows its default icon until the menu is patched.
func InstallApp(ctx context.Context, u *USB, src, icon []byte, log func(string)) error {
	if log == nil {
		log = func(string) {}
	}
	vol := findVolume()
	if vol == "" {
		log("switching badge to USB disk mode")
		if err := u.ExecDetached(ctx, []byte("import powman\npowman.reset_into_msc()\n")); err != nil {
			return err
		}
		deadline := time.Now().Add(45 * time.Second)
		for vol == "" {
			if time.Now().After(deadline) {
				return fmt.Errorf("%w (looked in %s); on Linux mount it, then retry", ErrNoVolume, strings.Join(volumeCandidates(), ", "))
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
			vol = findVolume()
		}
	}
	log("writing app to " + vol)
	if err := writeApp(vol, src, icon); err != nil {
		return err
	}
	log("ejecting badge disk")
	return eject(ctx, vol)
}

func writeApp(vol string, src, icon []byte) error {
	dir := filepath.Join(vol, "apps", AppSlug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := writeVerified(filepath.Join(dir, "__init__.py"), src); err != nil {
		return err
	}
	if icon != nil {
		if err := writeVerified(filepath.Join(dir, "icon.png"), icon); err != nil {
			return err
		}
	}
	return removeLegacy(vol)
}

func removeLegacy(vol string) error {
	for _, slug := range legacySlugs {
		dir := filepath.Join(vol, "apps", slug)
		src, err := os.ReadFile(filepath.Join(dir, "__init__.py"))
		if err != nil || !bytes.Contains(src, appMarker) {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("remove old app folder %s: %w", slug, err)
		}
	}
	return nil
}

// writeVerified writes and syncs data, then reads it back: the badge disk is
// FAT on flash and an eject too soon after a write can lose it silently.
func writeVerified(path string, data []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	got, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, data) {
		return fmt.Errorf("%s verification failed after write", filepath.Base(path))
	}
	return nil
}

func eject(ctx context.Context, vol string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.CommandContext(ctx, "diskutil", "eject", vol)
	} else {
		dev, err := exec.CommandContext(ctx, "findmnt", "-n", "-o", "SOURCE", "--target", vol).Output()
		if err != nil {
			return fmt.Errorf("find badge disk: %w", err)
		}
		d := strings.TrimSpace(string(dev))
		if out, err := exec.CommandContext(ctx, "udisksctl", "unmount", "-b", d).CombinedOutput(); err != nil {
			return fmt.Errorf("unmount: %v: %s", err, out)
		}
		cmd = exec.CommandContext(ctx, "udisksctl", "power-off", "-b", d)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("eject %s: %v: %s", vol, err, strings.TrimSpace(string(out)))
	}
	return nil
}
