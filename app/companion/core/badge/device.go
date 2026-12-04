package badge

import "time"

// Device is the latest desk reading a badge reported in hello/ping
// (docs/protocol.md). Pointer fields are nil when the badge did not send them.
type Device struct {
	Battery   *int      `json:"battery,omitempty"`   // percent, 0-100
	Charging  bool      `json:"charging"`            // on USB power and charging
	DND       bool      `json:"dnd"`                 // face down: do not disturb
	Light     *int      `json:"light,omitempty"`     // ambient light sensor reading
	Backlight *int      `json:"backlight,omitempty"` // current screen backlight level
	MemFreeKB *int      `json:"mem_free_kb,omitempty"`
	At        time.Time `json:"at"`
}

// device builds a reading from a hello or ping, or reports false when the
// message carries no desk fields (older badge apps).
func (m inbound) device(now time.Time) (Device, bool) {
	if m.Battery == nil && m.DND == nil && m.Light == nil && m.Backlight == nil && m.MemFree == nil {
		return Device{}, false
	}
	d := Device{Battery: m.Battery, Light: m.Light, Backlight: m.Backlight, At: now}
	if m.Charging != nil {
		d.Charging = *m.Charging
	}
	if m.DND != nil {
		d.DND = *m.DND
	}
	if m.MemFree != nil {
		kb := *m.MemFree >> 10
		d.MemFreeKB = &kb
	}
	return d, true
}
