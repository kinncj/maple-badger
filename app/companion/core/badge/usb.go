package badge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"go.bug.st/serial"
	"go.bug.st/serial/enumerator"

	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

const (
	badgeVID = "2E8A"
	badgePID = "1101"
)

// PortInfo describes a serial port for the settings page.
type PortInfo struct {
	Name  string `json:"name"`
	Badge bool   `json:"badge"`
	Label string `json:"label,omitempty"`
}

// Ports lists USB serial ports, flagging the ones that look like a badge.
func Ports() ([]PortInfo, error) {
	ports, err := enumerator.GetDetailedPortsList()
	if err != nil {
		return nil, err
	}
	res := []PortInfo{}
	for _, p := range ports {
		if !p.IsUSB {
			continue
		}
		name := p.Name
		if runtime.GOOS == "darwin" && strings.HasPrefix(name, "/dev/tty.") {
			name = "/dev/cu." + strings.TrimPrefix(name, "/dev/tty.") // cu.* does not wait for carrier
		}
		res = append(res, PortInfo{
			Name:  name,
			Badge: strings.EqualFold(p.VID, badgeVID) && strings.EqualFold(p.PID, badgePID),
			Label: strings.TrimSpace(p.Product),
		})
	}
	return res, nil
}

// FindPort returns the serial device of the first connected badge.
func FindPort() (string, error) {
	ports, err := enumerator.GetDetailedPortsList()
	if err == nil {
		for _, p := range ports {
			if p.IsUSB && strings.EqualFold(p.VID, badgeVID) && strings.EqualFold(p.PID, badgePID) {
				name := p.Name
				if runtime.GOOS == "darwin" && strings.HasPrefix(name, "/dev/tty.") {
					name = "/dev/cu." + strings.TrimPrefix(name, "/dev/tty.")
				}
				return name, nil
			}
		}
	}
	pattern := "/dev/ttyACM*"
	if runtime.GOOS == "darwin" {
		pattern = "/dev/cu.usbmodem*"
	}
	if m, _ := filepath.Glob(pattern); len(m) == 1 {
		return m[0], nil
	}
	return "", ErrNoPort
}

// ErrNoPort means no badge is plugged in over USB. That is normal when the
// badge is on Bluetooth or Wi-Fi, so Run waits for one quietly.
// ErrNoAccess is a badge port this user may not open (Linux without the udev rule).
var ErrNoAccess = errors.New("no permission to open the badge's serial port")

var ErrNoPort = errors.New("no badge found on USB")

// usbIdlePoll is how often Run looks for a USB badge while none is plugged in.
var usbIdlePoll = 2 * time.Second

// USB keeps a badge connected over USB serial, launching the companion app via
// the MicroPython raw REPL and reconnecting when the cable or app goes away.
type USB struct {
	Port      string // empty = autodetect
	AppSource []byte
	Store     *requests.Store
	Log       *slog.Logger
	Lights    func() LightPrefs
	Open      func(url string) error // see Session.Open

	mu        sync.Mutex
	connected bool
	device    string
	desk      *Device // latest desk reading; nil until the app reports one
	jobsOnce  sync.Once
	jobs      chan usbJob
	info      *Info  // cached ReadInfo result; reading it interrupts the badge app
	denied    string // port this user may not open, while that lasts
}

// ErrNoUSB means no badge app session is running on USB to take a job.
var ErrNoUSB = errors.New("badge is not connected over USB")

type usbJob struct {
	src     []byte
	timeout time.Duration
	detach  bool // the script reboots the badge; don't wait for output
	query   bool // read-only; keeps the cached Info
	done    chan jobResult
}

type jobResult struct {
	out string
	err error
}

func (u *USB) jobq() chan usbJob {
	u.jobsOnce.Do(func() { u.jobs = make(chan usbJob) })
	return u.jobs
}

// Exec pauses the badge app, runs a MicroPython script in the raw REPL,
// returns its stdout, and relaunches the app. A script error is returned with
// its traceback.
func (u *USB) Exec(ctx context.Context, src []byte, timeout time.Duration) (string, error) {
	return u.submit(ctx, usbJob{src: src, timeout: timeout})
}

// ExecDetached runs a script that drops the badge off the bus (reboot, USB
// disk mode). It returns once the script has started.
func (u *USB) ExecDetached(ctx context.Context, src []byte) error {
	_, err := u.submit(ctx, usbJob{src: src, timeout: 3 * time.Second, detach: true})
	return err
}

func (u *USB) submit(ctx context.Context, j usbJob) (string, error) {
	if !j.query {
		u.setInfo(nil)
		defer u.setInfo(nil)
	}
	u.mu.Lock()
	denied := u.denied
	u.mu.Unlock()
	if denied != "" {
		return "", fmt.Errorf("%w: %s", ErrNoAccess, denied)
	}
	j.done = make(chan jobResult, 1)
	wait := time.NewTimer(5 * time.Second)
	defer wait.Stop()
	select {
	case u.jobq() <- j:
	case <-wait.C:
		return "", ErrNoUSB
	case <-ctx.Done():
		return "", ctx.Err()
	}
	select {
	case r := <-j.done:
		return r.out, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// NoAccessFix is how to let this user open the badge's port.
const NoAccessFix = "on Linux, install the udev rule (`maple-badger service udev | sudo tee /etc/udev/rules.d/70-badger-badge.rules`, then `sudo udevadm control --reload && sudo udevadm trigger`) and replug the badge"

// Problem explains why a badge on USB isn't connected, or is empty.
func (u *USB) Problem() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.denied == "" || u.connected {
		return ""
	}
	return "the badge is on USB (" + u.denied + "), but this user may not open it: " + NoAccessFix
}

func (u *USB) setDenied(port string) {
	u.mu.Lock()
	u.denied = port
	u.mu.Unlock()
}

func (u *USB) Link() (string, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.device == "" {
		return "usb", u.connected
	}
	return "usb:" + u.device, u.connected
}

func (u *USB) cachedInfo() (Info, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.info == nil {
		return Info{}, false
	}
	return *u.info, true
}

func (u *USB) setInfo(i *Info) {
	u.mu.Lock()
	u.info = i
	u.mu.Unlock()
}

func (u *USB) setLink(c bool) {
	u.mu.Lock()
	u.connected = c
	if !c {
		u.desk = nil
	}
	u.mu.Unlock()
}

func (u *USB) setDevice(d Device) {
	u.mu.Lock()
	u.desk = &d
	u.mu.Unlock()
}

// Device returns the latest desk reading while the USB badge is connected.
func (u *USB) Device() (Device, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.connected || u.desk == nil {
		return Device{}, false
	}
	return *u.desk, true
}

func (u *USB) Run(ctx context.Context) {
	if u.Log == nil {
		u.Log = slog.Default()
	}
	backoff := time.Second
	// Only the first launch is immediate: any later one follows a reset, an
	// unplug or a job that dropped the badge off USB, and may land mid-boot.
	settle := false
	waiting := false // logged "waiting for a USB badge" since the last port
	denied := false  // logged "no permission" since the port last changed
	for ctx.Err() == nil {
		err := u.once(ctx, settle)
		settle = true
		u.setLink(false)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, ErrNoPort) {
			u.setDenied("")
			if !waiting {
				u.Log.Info("no badge on USB; watching for one (Bluetooth and Wi-Fi badges still connect)")
				waiting = true
			}
			select {
			case <-ctx.Done():
			case <-time.After(usbIdlePoll):
			}
			continue
		}
		waiting = false
		if errors.Is(err, ErrNoAccess) {
			u.setDenied(strings.TrimPrefix(err.Error(), ErrNoAccess.Error()+": "))
			if !denied {
				u.Log.Warn("badge on USB, but this user may not open it", "err", err,
					"fix", "Linux: install the udev rule (maple-badger service udev), then unplug and plug the badge in")
				denied = true
			}
			settle = false // nothing booted; no need to wait for it again
			select {
			case <-ctx.Done():
			case <-time.After(usbIdlePoll):
			}
			continue
		}
		denied = false
		u.setDenied("")
		if errors.Is(err, errDetached) {
			u.Log.Info("badge left USB serial for a job; waiting for it to return")
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
			continue
		}
		if errors.Is(err, ErrBadgeCrashed) || errors.Is(err, errNoReply) {
			backoff = min(backoff*2, 30*time.Second)
		} else {
			backoff = 2 * time.Second
		}
		u.Log.Warn("badge link down; retrying", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
	}
}

func (u *USB) once(ctx context.Context, settle bool) error {
	port := u.Port
	if port == "" {
		p, err := FindPort()
		if err != nil {
			return err
		}
		port = p
	}
	if settle {
		u.Log.Info("badge found; waiting for it to finish starting", "port", port, "for", usbSettle)
		if err := waitSettled(ctx, func() bool { return portPresent(u.Port, port) }, usbSettle, 250*time.Millisecond); err != nil {
			return err
		}
	}
	sp, err := serial.Open(port, &serial.Mode{BaudRate: 115200})
	if err != nil {
		var pe *serial.PortError
		if errors.Is(err, os.ErrPermission) || (errors.As(err, &pe) && pe.Code() == serial.PermissionDenied) {
			return fmt.Errorf("%w: %s", ErrNoAccess, port)
		}
		return fmt.Errorf("open %s: %w", port, err)
	}
	u.mu.Lock()
	u.device = port
	u.info = nil // possibly a different badge, or edited in USB disk mode
	u.mu.Unlock()
	defer sp.Close()
	u.Log.Info("badge port opened", "port", port)

	detached := false
	defer func() {
		if !detached {
			restore(sp)
		}
	}()
	// Read the badge details now, before the app starts, so the setup page's
	// first look does not interrupt the running app for them.
	if out, err := runScript(sp, []byte(infoScript), 5*time.Second, false); err == nil {
		if info, err := parseInfo(out); err == nil {
			u.setInfo(&info)
		}
	} else if errors.Is(err, errNoReply) {
		return err
	}
	src := append([]byte("BADGER_LINK = \"usb\"\n"), u.AppSource...)
	for {
		if err := launchFresh(sp, src); err != nil {
			return err
		}
		sess := &Session{Store: u.Store, Log: u.Log, OnLink: u.setLink, OnDevice: u.setDevice, Lights: u.Lights, Open: u.Open, Silence: usbSilence}
		runCtx, cancel := context.WithCancel(ctx)
		taken := make(chan usbJob, 1)
		go func() {
			select {
			case j := <-u.jobq():
				taken <- j
				cancel()
			case <-runCtx.Done():
			}
		}()
		// Unblock the reader on shutdown; serial reads ignore ctx.
		go func() { <-runCtx.Done(); _ = sp.SetReadTimeout(time.Millisecond) }()
		err := sess.Run(runCtx, &timeoutReader{sp: sp, ctx: runCtx})
		cancel()
		var j usbJob
		select {
		case j = <-taken:
		default:
			return err
		}
		u.setLink(false)
		out, jerr := runScript(sp, j.src, j.timeout, j.detach)
		j.done <- jobResult{out, jerr}
		if j.detach {
			detached = true
			return errDetached
		}
	}
}

var errDetached = errors.New("badge left USB serial for a job")

// usbSettle is how long the port must stay present before the app launches
// after a reconnect. An install resets the badge twice about 10 s apart, and
// an app launched while the firmware is still booting can draw one frame and
// then never update the screen again (while still answering pings).
const usbSettle = 8 * time.Second

var errBadgeGone = errors.New("badge left USB while starting")

// waitSettled returns once present() has held for d without a gap, restarting
// the wait whenever it reports false. It gives up after 5*d in total.
func waitSettled(ctx context.Context, present func() bool, d, tick time.Duration) error {
	t := time.NewTicker(tick)
	defer t.Stop()
	start := time.Now()
	since := start
	for {
		if !present() {
			since = time.Now()
		}
		now := time.Now()
		if now.Sub(since) >= d {
			return nil
		}
		if now.Sub(start) >= 5*d {
			return errBadgeGone
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// portPresent reports whether the badge's serial device is still there: the
// fixed port when one is configured, otherwise the auto-detected one.
func portPresent(fixed, port string) bool {
	if fixed != "" {
		_, err := os.Stat(fixed)
		return err == nil
	}
	p, err := FindPort()
	return err == nil && p == port
}

// usbSilence covers three badge pings (PING_MS in the app) plus launch time.
const usbSilence = 15 * time.Second

// runScript executes src in the raw REPL. Output framing: "OK", stdout,
// \x04, stderr, \x04, ">".
func runScript(sp serial.Port, src []byte, timeout time.Duration, detach bool) (string, error) {
	if err := launch(sp, src); err != nil {
		return "", err
	}
	if detach {
		return "", nil
	}
	deadline := time.Now().Add(timeout)
	var got []byte
	buf := make([]byte, 512)
	for time.Now().Before(deadline) {
		n, err := sp.Read(buf)
		if err != nil {
			return "", err
		}
		got = append(got, buf[:n]...)
		if parts := bytes.SplitN(got, []byte{4}, 3); len(parts) == 3 {
			if stderr := strings.TrimSpace(string(parts[1])); stderr != "" {
				return string(parts[0]), fmt.Errorf("badge script failed: %s", tail([]byte(stderr), 400))
			}
			return string(parts[0]), nil
		}
	}
	return string(got), fmt.Errorf("badge script timed out after %s", timeout)
}

// timeoutReader turns serial read timeouts (0, nil) into retries until ctx ends.
type timeoutReader struct {
	sp  serial.Port
	ctx context.Context
}

func (t *timeoutReader) Read(p []byte) (int, error) {
	for {
		n, err := t.sp.Read(p)
		if n > 0 || err != nil {
			return n, err
		}
		if t.ctx.Err() != nil {
			return 0, io.EOF
		}
	}
}

func (t *timeoutReader) Write(p []byte) (int, error) { return t.sp.Write(p) }

const rawPrompt = "raw REPL; CTRL-B to exit\r\n>"

// launch interrupts whatever is running, enters raw REPL and executes src.
func launch(sp serial.Port, src []byte) error {
	if err := enterRaw(sp); err != nil {
		return err
	}
	return execRaw(sp, src)
}

// launchFresh is launch with a soft reset first. Ctrl-C only interrupts: an
// app the badge started by itself (the menu copy, at boot) leaves its radio
// callbacks, timers and display state behind, and our app then draws one frame
// and freezes. A soft reset in raw REPL clears the interpreter without running
// main.py, so the menu does not start again. If the badge does not come back
// to the raw prompt, interrupt again and launch without the reset.
func launchFresh(sp serial.Port, src []byte) error {
	if err := enterRaw(sp); err != nil {
		return err
	}
	if _, err := sp.Write([]byte("\x04")); err != nil {
		return err
	}
	// The banner and prompt often arrive in one read, so wait for the prompt
	// alone: after Ctrl-D it only appears once the reset is done.
	if err := expect(sp, rawPrompt, 5*time.Second); err == nil {
		return execRaw(sp, src)
	}
	return launch(sp, src)
}

func enterRaw(sp serial.Port) error {
	if err := sp.SetReadTimeout(100 * time.Millisecond); err != nil {
		return err
	}
	if _, err := sp.Write([]byte("\r\x03")); err != nil {
		return err
	}
	time.Sleep(150 * time.Millisecond)
	if _, err := sp.Write([]byte("\x03")); err != nil {
		return err
	}
	time.Sleep(150 * time.Millisecond)
	drain(sp)
	if _, err := sp.Write([]byte("\r\x01")); err != nil {
		return err
	}
	if err := expect(sp, rawPrompt, 3*time.Second); err != nil {
		return fmt.Errorf("enter raw REPL: %w", err)
	}
	return nil
}

func execRaw(sp serial.Port, src []byte) error {
	for off := 0; off < len(src); off += 256 {
		end := min(off+256, len(src))
		if _, err := sp.Write(src[off:end]); err != nil {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := sp.Write([]byte("\x04")); err != nil {
		return err
	}
	if err := expect(sp, "OK", 3*time.Second); err != nil {
		return fmt.Errorf("start badge app: %w", err)
	}
	return nil
}

// restore stops the app and soft-resets the badge back to its normal menu.
func restore(sp serial.Port) {
	_, _ = sp.Write([]byte("\r\x03\x03"))
	time.Sleep(200 * time.Millisecond)
	_, _ = sp.Write([]byte("\x02"))
	time.Sleep(200 * time.Millisecond)
	_, _ = sp.Write([]byte("\x04"))
	time.Sleep(200 * time.Millisecond)
}

func drain(sp serial.Port) {
	buf := make([]byte, 1024)
	for {
		n, err := sp.Read(buf)
		if n == 0 || err != nil {
			return
		}
	}
}

func expect(sp serial.Port, want string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var got []byte
	buf := make([]byte, 256)
	for time.Now().Before(deadline) {
		n, err := sp.Read(buf)
		if err != nil {
			return err
		}
		got = append(got, buf[:n]...)
		if bytes.Contains(got, []byte(want)) {
			return nil
		}
	}
	return fmt.Errorf("%w: timed out waiting for %q (got %q)", errNoReply, want, tail(got, 120))
}

// errNoReply means the port is open but the badge did not answer, as when its
// USB stack is wedged. Retrying slowly avoids hammering it with Ctrl-C.
var errNoReply = errors.New("badge did not reply")

func tail(b []byte, n int) []byte {
	if len(b) > n {
		return b[len(b)-n:]
	}
	return b
}
