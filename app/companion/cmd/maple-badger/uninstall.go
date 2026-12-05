package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/config"
	"github.com/kinncj/maple-badger/app/companion/core/hooks"
	"github.com/kinncj/maple-badger/app/companion/core/service"
)

// uninstall removes what badger added to this computer: its hooks in every
// harness config and its data directory. It leaves the binary, project skills
// and the badge itself alone, and says how to remove those.
func uninstall(args []string, in io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("uninstall", flag.ExitOnError)
	yes := fs.Bool("yes", false, "don't ask for confirmation")
	dry := fs.Bool("dry-run", false, "show what would be removed")
	keepHooks := fs.Bool("keep-hooks", false, "leave harness hooks in place")
	keepData := fs.Bool("keep-data", false, "keep the token, pairings and settings")
	addr := fs.String("addr", config.DefaultAddr, "companion address, to check it is stopped")
	_ = fs.Parse(args)

	svc, _ := service.New(runtime.GOOS)
	var svcState service.State
	if svc != nil {
		svcState, _ = svc.Status()
	}
	// The login service is stopped below; a companion started by hand must be stopped first.
	if listening(*addr) && !*dry && !svcState.Running {
		return fmt.Errorf("the companion is running on %s; stop `maple-badger serve` first (it would recreate its files)", *addr)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dataDir, err := config.Home()
	if err != nil {
		return err
	}

	var plan []string
	if svcState.Installed {
		plan = append(plan, "the login service at "+svcState.Path+" (stopped first)")
	}
	var targets []hooks.Target
	if !*keepHooks {
		targets = hooks.Targets(home)
		for _, r := range hooks.Uninstall(targets, true) {
			if r.Action == hooks.Removed || r.Action == hooks.Updated {
				plan = append(plan, fmt.Sprintf("badger's hooks in %s (%s)", r.Path, r.Harness))
			}
		}
	}
	removeData := false
	if _, err := os.Stat(dataDir); err == nil && !*keepData {
		removeData = true
		plan = append(plan, dataDir+" (API token, badge pairings and keys, settings, BLE helper and its log)")
	}

	if len(plan) == 0 {
		fmt.Fprintln(out, "Nothing to remove: no maple-badger hooks or data found.")
	} else {
		fmt.Fprintln(out, "This removes:")
		for _, p := range plan {
			fmt.Fprintln(out, "  -", p)
		}
	}
	if *dry || len(plan) == 0 {
		if *dry {
			fmt.Fprintln(out, "Dry run: nothing removed.")
		}
		leftovers(out)
		return nil
	}
	if !*yes && !confirm(in, out, "Continue? [y/N] ") {
		return errors.New("cancelled")
	}

	if svcState.Installed {
		if err := svc.Uninstall(); err != nil {
			return fmt.Errorf("login service: %w", err)
		}
		fmt.Fprintf(out, "%-9s %-9s %s\n", "service", "removed", svcState.Path)
		// It may have been running: wait for the port to close so it can't recreate the data folder.
		if !waitFor(5*time.Second, func() bool { return !listening(*addr) }) {
			return fmt.Errorf("the companion is still running on %s after stopping the login service; stop it and run this again", *addr)
		}
	}

	failed := 0
	if targets != nil {
		for _, r := range hooks.Uninstall(targets, false) {
			if r.Err != nil {
				failed++
				fmt.Fprintf(out, "%-9s skipped   %s\n          %v\n", r.Harness, r.Path, r.Err)
			} else if r.Action == hooks.Removed || r.Action == hooks.Updated {
				fmt.Fprintf(out, "%-9s %-9s %s\n", r.Harness, r.Action, r.Path)
			}
		}
	}
	if removeData {
		if err := os.RemoveAll(dataDir); err != nil {
			return err
		}
		fmt.Fprintln(out, "removed  ", dataDir)
	}
	leftovers(out)
	if failed > 0 {
		return fmt.Errorf("%d hook config(s) left alone; see above", failed)
	}
	return nil
}

// leftovers lists what uninstall deliberately does not touch.
func leftovers(out io.Writer) {
	var notes []string
	if m, err := service.New(runtime.GOOS); err == nil {
		if p, err := m.Path(); err == nil {
			if _, err := os.Stat(p); err == nil {
				notes = append(notes, "A login service is still installed at "+p+"; run `maple-badger service uninstall`.")
			}
		}
	}
	notes = append(notes,
		"Skills added with `maple-badger install-skills` stay in each project (.github/skills, .claude/skills).",
		"The badge keeps Maple Badger in its menu; delete /system/apps/maple_badger over USB mass storage to remove it.",
		"The maple-badger binaries themselves are not removed.",
	)
	fmt.Fprintln(out, "Left in place:")
	for _, n := range notes {
		fmt.Fprintln(out, "  -", n)
	}
}

func confirm(in io.Reader, out io.Writer, prompt string) bool {
	fmt.Fprint(out, prompt)
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}
