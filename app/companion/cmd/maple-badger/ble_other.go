//go:build !darwin

package main

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
)

// newBLESupervisor runs the helper as a plain child process; BlueZ needs no
// app bundle.
func newBLESupervisor(home string, log *slog.Logger) *bleSupervisor {
	return &bleSupervisor{home: home, log: log, launch: func(ctx context.Context, helper string) error {
		f, err := os.OpenFile(filepath.Join(home, "ble-bridge.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		cmd := exec.Command(helper, "--home", home)
		cmd.Stdout, cmd.Stderr = f, f
		if err := cmd.Start(); err != nil {
			f.Close()
			return err
		}
		go func() { _ = cmd.Wait(); f.Close() }()
		return nil
	}}
}
