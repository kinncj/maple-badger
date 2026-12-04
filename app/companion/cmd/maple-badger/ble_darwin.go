package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/kinncj/maple-badger/app/companion/core/bridgectl"
)

const bundleID = "dev.badger.companion"

const infoPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key><string>` + bundleID + `</string>
	<key>CFBundleName</key><string>Badger</string>
	<key>CFBundleExecutable</key><string>` + bridgectl.HelperName + `</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleVersion</key><string>1</string>
	<key>LSUIElement</key><true/>
	<key>NSBluetoothAlwaysUsageDescription</key><string>Badger connects to your paired badge over Bluetooth to show agent questions.</string>
</dict>
</plist>
`

// newBLESupervisor runs the helper as Badger.app: macOS grants Bluetooth to
// app bundles, and kills a bare process that touches it.
func newBLESupervisor(home string, log *slog.Logger) *bleSupervisor {
	return &bleSupervisor{home: home, log: log, launch: func(ctx context.Context, helper string) error {
		app, err := ensureBundle(home, helper)
		if err != nil {
			return err
		}
		logPath := filepath.Join(home, "ble-bridge.log")
		out, err := exec.CommandContext(ctx, "open", "-g", "-n", "--stdout", logPath, "--stderr", logPath,
			app, "--args", "--home", home).CombinedOutput()
		if err != nil {
			return fmt.Errorf("open %s: %v: %s", app, err, bytes.TrimSpace(out))
		}
		return nil
	}}
}

func fileSum(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// ensureBundle (re)builds $BADGER_HOME/Badger.app around the helper, only
// when the helper changed, so the signature (and the permission) stays stable.
func ensureBundle(home, helper string) (string, error) {
	app := filepath.Join(home, "Badger.app")
	exe := filepath.Join(app, "Contents", "MacOS", bridgectl.HelperName)
	plist := filepath.Join(app, "Contents", "Info.plist")
	marker := filepath.Join(app, "Contents", "source.sha256")
	want, err := fileSum(helper)
	if err != nil {
		return "", err
	}
	if got, err := os.ReadFile(marker); err == nil && string(got) == want {
		if cur, err := os.ReadFile(plist); err == nil && string(cur) == infoPlist {
			return app, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(plist, []byte(infoPlist), 0o644); err != nil {
		return "", err
	}
	src, err := os.ReadFile(helper)
	if err != nil {
		return "", err
	}
	tmp := exe + ".tmp" + strconv.Itoa(os.Getpid())
	if err := os.WriteFile(tmp, src, 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, exe); err != nil {
		return "", err
	}
	if out, err := exec.Command("codesign", "-s", "-", "-f", "--deep", app).CombinedOutput(); err != nil {
		return "", fmt.Errorf("codesign: %v: %s", err, bytes.TrimSpace(out))
	}
	return app, os.WriteFile(marker, []byte(want), 0o644)
}
