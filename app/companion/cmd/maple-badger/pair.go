package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/pairing"
)

func badgeCmd(args []string) error {
	c, err := client()
	if err != nil {
		return err
	}
	if len(args) > 0 && args[0] == "install" {
		fmt.Fprintln(os.Stderr, "Installing Maple Badger; the badge restarts twice (up to a minute)...")
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := c.InstallBadgeApp(ctx); err != nil {
			return err
		}
		fmt.Println("Installed. Find Maple Badger in the badge menu.")
		return nil
	}
	if len(args) > 0 {
		return fmt.Errorf("unknown badge command %q", args[0])
	}
	st, err := c.BadgeStatus(context.Background())
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(st)
}

func pair(args []string) error {
	fs := flag.NewFlagSet("pair", flag.ExitOnError)
	ble := fs.Bool("ble", false, "connect over Bluetooth")
	wifi := fs.Bool("wifi", false, "connect over Wi-Fi")
	ssid := fs.String("wifi-ssid", "", "Wi-Fi network for the badge (default: the one saved on it)")
	_ = fs.Parse(args)
	if !*ble && !*wifi {
		return errors.New("choose --ble, --wifi, or both")
	}
	req := pairing.Request{BLE: *ble, WiFi: *wifi, SSID: *ssid}
	if *wifi && *ssid != "" {
		req.Password = os.Getenv("BADGER_WIFI_PASSWORD")
		if req.Password == "" {
			fmt.Fprintf(os.Stderr, "Password for %s: ", *ssid)
			line, err := bufio.NewReader(os.Stdin).ReadString('\n')
			if err != nil && line == "" {
				return fmt.Errorf("read password: %w", err)
			}
			req.Password = strings.TrimRight(line, "\r\n")
		}
	}
	c, err := client()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p, err := c.Pair(ctx, req)
	if err != nil {
		return err
	}
	var via []string
	if p.WiFi {
		via = append(via, "Wi-Fi")
	}
	if p.BLE {
		via = append(via, "Bluetooth")
	}
	fmt.Printf("Paired badge %s for %s. Unplug it and open Maple Badger from the badge menu.\n", p.ID, strings.Join(via, " and "))
	return nil
}

func unpair(args []string) error {
	fs := flag.NewFlagSet("unpair", flag.ExitOnError)
	id := fs.String("id", "", "badge ID (default: the badge on USB)")
	_ = fs.Parse(args)
	c, err := client()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.Unpair(ctx, *id); err != nil {
		return err
	}
	fmt.Println("Unpaired.")
	return nil
}
