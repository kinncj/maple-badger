// maple-badger-ble relays a paired badge's Bluetooth link to the companion.
// `maple-badger serve` starts it when Bluetooth is on; it stops itself when
// Bluetooth is turned off or the companion exits. It is a separate binary
// because on macOS linking Bluetooth requires running inside an app bundle.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/blebridge"
	"github.com/kinncj/maple-badger/app/companion/core/bridgectl"
	"github.com/kinncj/maple-badger/app/companion/core/config"
)

var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "maple-badger-ble:", err)
		os.Exit(1)
	}
}

func run() error {
	home := flag.String("home", "", "badger config dir (default: $BADGER_HOME or ~/.config/badger)")
	showVersion := flag.Bool("version", false, "print version")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	if *home == "" {
		h, err := config.Home()
		if err != nil {
			return err
		}
		*home = h
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	lock, err := bridgectl.Lock(*home)
	if err != nil {
		return err
	}
	defer lock.Close()
	settings, err := config.LoadSettings(*home)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go bridgectl.Watchdog(ctx, cancel, *home, 5*time.Second, func(why string) { log.Info("stopping", "why", why) })
	br := &blebridge.Bridge{Link: bridgectl.LinkAddr(settings.Get()), Paired: bridgectl.Paired(*home), Home: *home, Log: log}
	return br.Run(ctx)
}
