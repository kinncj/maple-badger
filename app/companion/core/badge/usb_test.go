package badge

import (
	"bytes"
	"testing"
	"time"

	"go.bug.st/serial"
)

// replPort is a scripted MicroPython REPL: it answers Ctrl-A, Ctrl-D and app
// source the way the badge does, and records everything written.
type replPort struct {
	serial.Port
	wrote    bytes.Buffer
	out      bytes.Buffer
	raw      bool
	pending  int
	noReboot bool // the soft reset hangs, as if boot.py started something
	resets   int
}

func (p *replPort) SetReadTimeout(time.Duration) error { return nil }

func (p *replPort) Read(b []byte) (int, error) {
	if p.out.Len() == 0 {
		return 0, nil
	}
	return p.out.Read(b)
}

func (p *replPort) Write(b []byte) (int, error) {
	p.wrote.Write(b)
	for _, c := range b {
		switch c {
		case 0x01:
			p.raw, p.pending = true, 0
			p.out.WriteString(rawPrompt)
		case 0x03:
			p.raw = false
		case 0x04:
			if !p.raw {
				continue
			}
			if p.pending > 0 {
				p.out.WriteString("OK")
				p.pending = 0
				continue
			}
			p.resets++
			if p.noReboot {
				p.raw = false
				continue
			}
			p.out.WriteString("\r\nMPY: soft reboot\r\n" + rawPrompt)
		default:
			if p.raw && c != '\r' {
				p.pending++
			}
		}
	}
	return len(b), nil
}

func TestLaunchFreshSoftResetsBeforeTheApp(t *testing.T) {
	p := &replPort{}
	if err := launchFresh(p, []byte("print(1)")); err != nil {
		t.Fatal(err)
	}
	if p.resets != 1 {
		t.Fatalf("soft resets = %d, want 1", p.resets)
	}
	w := p.wrote.String()
	if n := bytes.Count([]byte(w), []byte{0x01}); n != 1 {
		t.Fatalf("entered raw REPL %d times, want 1 (fell back): %q", n, w)
	}
	if i, j := bytes.IndexByte([]byte(w), 0x04), bytes.Index([]byte(w), []byte("print(1)")); i < 0 || j < i {
		t.Fatalf("app sent before the reset: %q", w)
	}
}

func TestLaunchFreshFallsBackWhenResetHangs(t *testing.T) {
	p := &replPort{noReboot: true}
	if err := launchFresh(p, []byte("print(1)")); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(p.wrote.Bytes(), []byte("print(1)\x04")) {
		t.Fatalf("app not launched after fallback: %q", p.wrote.String())
	}
}
