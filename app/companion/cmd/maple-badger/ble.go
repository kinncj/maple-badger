package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/kinncj/maple-badger/app/companion/core/bridgectl"
	"github.com/kinncj/maple-badger/app/companion/core/config"
)

// helperPath finds maple-badger-ble next to this binary, then on PATH.
func helperPath() (string, error) {
	if self, err := os.Executable(); err == nil {
		if self, err = filepath.EvalSymlinks(self); err == nil {
			p := filepath.Join(filepath.Dir(self), bridgectl.HelperName)
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				return p, nil
			}
		}
	}
	if p, err := exec.LookPath(bridgectl.HelperName); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("%s not found next to maple-badger or on PATH; reinstall maple-badger", bridgectl.HelperName)
}

// bleSupervisor starts the helper when Bluetooth is on. The helper stops
// itself when Bluetooth is turned off or serve exits.
type bleSupervisor struct {
	home   string
	log    *slog.Logger
	launch func(ctx context.Context, helper string) error
}

func (b *bleSupervisor) apply(ctx context.Context, s config.Settings) {
	if !s.BLEEnabled || ctx.Err() != nil || bridgectl.Running(b.home) {
		return
	}
	helper, err := helperPath()
	if err == nil {
		err = b.launch(ctx, helper)
	}
	if err != nil {
		b.log.Error("bluetooth bridge did not start", "err", err)
		bridgectl.WriteStatus(b.home, bridgectl.Status{State: "error", Error: "start bridge: " + err.Error()})
		return
	}
	b.log.Info("bluetooth bridge started", "log", filepath.Join(b.home, "ble-bridge.log"))
}

// stopBridge asks a running bridge to exit when serve stops; its watchdog
// would also notice within about 15 seconds.
func stopBridge(home string) {
	st, ok := bridgectl.ReadStatus(home)
	if !ok || st.PID <= 0 || st.State == "stopped" || !bridgectl.Running(home) {
		return
	}
	if p, err := os.FindProcess(st.PID); err == nil {
		if err := p.Signal(os.Interrupt); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return
		}
	}
}
