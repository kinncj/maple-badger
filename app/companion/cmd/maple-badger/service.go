package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/config"
	"github.com/kinncj/maple-badger/app/companion/core/service"
)

func serviceCmd(args []string) error {
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	if sub == "udev" {
		fmt.Print(service.UdevRules())
		return nil
	}
	m, err := service.New(runtime.GOOS)
	if err != nil {
		return err
	}
	switch sub {
	case "install":
		return serviceInstall(m)
	case "uninstall":
		if err := m.Uninstall(); err != nil {
			return err
		}
		fmt.Println("Removed. maple-badger no longer starts at login.")
		return nil
	case "status":
		st, err := m.Status()
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(st)
	}
	return fmt.Errorf("unknown service command %q (install, uninstall, status, udev)", sub)
}

func serviceInstall(m *service.Manager) error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	if bin, err = filepath.EvalSymlinks(bin); err != nil {
		return err
	}
	st, err := m.Status()
	if err != nil {
		return err
	}
	// A companion started from a terminal holds the port; the service would
	// fail to bind and restart forever.
	if !st.Running && listening(config.DefaultAddr) {
		return errors.New("a companion is already running on " + config.DefaultAddr + "; stop that `maple-badger serve` first, then run this again")
	}
	if err := m.Install(service.DefaultSpec(bin, os.Getenv)); err != nil {
		return err
	}
	fmt.Printf("Installed %s\nRuns %s serve at login.\n", st.Path, bin)
	if strings.Contains(bin, string(filepath.Separator)+"bin"+string(filepath.Separator)) && !strings.HasPrefix(bin, "/usr/") {
		fmt.Println("The service runs this exact file; after a rebuild, run `maple-badger service install` again to restart it.")
	}
	if waitListening(config.DefaultAddr, 10*time.Second) {
		fmt.Println("Companion is up. Run `maple-badger ui` to open the setup page.")
		return nil
	}
	if l := m.LogPath(); l != "" {
		return fmt.Errorf("service installed but the companion is not answering yet; check %s", l)
	}
	return errors.New("service installed but the companion is not answering yet; check `journalctl --user -u " + service.Unit + "`")
}

func listening(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func waitListening(addr string, d time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	for {
		if listening(addr) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(250 * time.Millisecond):
		}
	}
}
