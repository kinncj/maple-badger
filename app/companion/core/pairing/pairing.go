// Package pairing sets up a USB-connected badge for the wireless link: it
// installs the menu app, creates a shared key, and writes the link config.
package pairing

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/badge"
	"github.com/kinncj/maple-badger/app/companion/core/bridgectl"
	"github.com/kinncj/maple-badger/app/companion/core/config"
)

var (
	ErrNoTransport = errors.New("choose Wi-Fi, Bluetooth, or both")
	ErrNoNetwork   = errors.New("the badge has no saved Wi-Fi network; enter one")
	ErrNoHosts     = errors.New("this computer has no private IPv4 address the badge could reach over Wi-Fi")
)

// Service coordinates the USB badge, the pairing store, and settings.
type Service struct {
	USB       *badge.USB
	Badges    *config.BadgeStore
	Settings  *config.SettingsStore
	AppSource []byte
	AppIcon   []byte          // menu icon.png; optional
	Hosts     func() []string // defaults to the .local name, then HostIPv4s
	Bridge    func() (bridgectl.Status, bool)
	Log       func(string)
}

// Pairing is a paired badge as shown to clients. It never includes the key.
type Pairing struct {
	ID       string    `json:"id"`
	PairedAt time.Time `json:"paired_at"`
	WiFi     bool      `json:"wifi"`
	BLE      bool      `json:"ble"`
}

// Status is the badge as the setup page sees it.
type Status struct {
	USB      bool        `json:"usb"`             // the companion can talk to a badge over USB
	Badge    *badge.Info `json:"badge,omitempty"` // read over USB; nil when not attached
	Hosts    []string    `json:"hosts"`           // addresses a Wi-Fi badge would be given
	Pairings []Pairing   `json:"pairings"`
	// Bluetooth bridge health; nil when it has never run.
	Bridge *bridgectl.Status `json:"ble_bridge,omitempty"`
}

func view(b config.Badge) Pairing {
	return Pairing{ID: b.ID, PairedAt: b.PairedAt, WiFi: b.WiFi, BLE: b.BLE}
}

// Status reports pairings, and what the badge has saved if it is on USB.
func (s *Service) Status(ctx context.Context) Status {
	st := Status{Pairings: []Pairing{}, Hosts: s.hosts()}
	for _, b := range s.Badges.List() {
		st.Pairings = append(st.Pairings, view(b))
	}
	if s.Bridge != nil {
		if b, ok := s.Bridge(); ok {
			st.Bridge = &b
		}
	}
	if st.Hosts == nil {
		st.Hosts = []string{}
	}
	if s.USB == nil {
		return st
	}
	if info, err := badge.ReadInfo(ctx, s.USB); err == nil {
		st.USB, st.Badge = true, &info
	}
	return st
}

// Request chooses the transports. SSID/Password override the network saved
// on the badge; both go to the badge only and are never stored here.
type Request struct {
	WiFi     bool   `json:"wifi"`
	BLE      bool   `json:"ble"`
	SSID     string `json:"ssid,omitempty"`
	Password string `json:"password,omitempty"`
}

// Pair (re)keys the attached badge and turns on the chosen transports.
func (s *Service) Pair(ctx context.Context, r Request) (Pairing, error) {
	if !r.WiFi && !r.BLE {
		return Pairing{}, ErrNoTransport
	}
	if s.USB == nil {
		return Pairing{}, badge.ErrNoUSB
	}
	info, err := badge.ReadInfo(ctx, s.USB)
	if err != nil {
		return Pairing{}, err
	}
	r.SSID = strings.TrimSpace(r.SSID)
	if r.SSID == "" {
		r.Password = ""
	}
	var hosts []string
	if r.WiFi {
		if r.SSID == "" && info.WiFiSSID == "" {
			return Pairing{}, ErrNoNetwork
		}
		if hosts = s.hosts(); len(hosts) == 0 {
			return Pairing{}, ErrNoHosts
		}
	}
	b, err := config.NewPairing(info.BadgeID)
	if err != nil {
		return Pairing{}, err
	}
	b.WiFi, b.BLE = r.WiFi, r.BLE
	cur := s.Settings.Saved()
	// Store first so the listener knows the key before the badge can use it.
	if err := s.Badges.Put(b); err != nil {
		return Pairing{}, err
	}
	if err := badge.Provision(ctx, s.USB, badge.LinkConfig{
		BadgeID: b.ID, Key: b.Key, Hosts: hosts, Port: cur.LinkPort,
		WiFi: r.WiFi, BLE: r.BLE, SSID: r.SSID, Password: r.Password,
	}); err != nil {
		return Pairing{}, fmt.Errorf("write badge config: %w", err)
	}
	cur.WiFiEnabled = cur.WiFiEnabled || r.WiFi
	cur.BLEEnabled = cur.BLEEnabled || r.BLE
	if err := s.Settings.Save(cur); err != nil {
		return Pairing{}, err
	}
	return view(b), nil
}

// Unpair forgets a badge here, and on the badge too when it is attached.
// An empty id means the attached badge.
func (s *Service) Unpair(ctx context.Context, id string) error {
	if s.USB != nil {
		if info, err := badge.ReadInfo(ctx, s.USB); err == nil && info.BadgeID != "" && (id == "" || info.BadgeID == id) {
			if err := badge.Unprovision(ctx, s.USB); err != nil {
				return err
			}
			id = info.BadgeID
		}
	}
	if id == "" {
		return badge.ErrNoUSB
	}
	return s.Badges.Delete(id)
}

// InstallApp puts Maple Badger in the badge menu so it runs without USB.
func (s *Service) InstallApp(ctx context.Context) error {
	if s.USB == nil {
		return badge.ErrNoUSB
	}
	return badge.InstallApp(ctx, s.USB, s.AppSource, s.AppIcon, s.Log)
}

func (s *Service) hosts() []string {
	if s.Hosts != nil {
		return s.Hosts()
	}
	return withName(LocalName(), HostIPv4s())
}

// withName puts this computer's .local name ahead of its addresses, so a
// badge still finds it after DHCP hands out a new address. With no address
// there is no reachable network, and the name alone would not help.
func withName(name string, ips []string) []string {
	if name == "" || len(ips) == 0 {
		return ips
	}
	return append([]string{name}, ips...)
}

// LocalName is this computer's multicast DNS name, such as "Kevins-Mac.local",
// or "" when it has none.
func LocalName() string {
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("scutil", "--get", "LocalHostName").Output(); err == nil {
			if n := strings.TrimSpace(string(out)); n != "" {
				return n + ".local"
			}
		}
	}
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	h, _, _ = strings.Cut(h, ".")
	if h == "" || h == "localhost" {
		return ""
	}
	return h + ".local"
}

// HostIPv4s lists this computer's private IPv4 addresses on interfaces that
// are up, likely home LAN first. The badge tries them in order.
func HostIPv4s() []string {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if ip := n.IP.To4(); ip != nil && ip.IsPrivate() {
					out = append(out, ip.String())
				}
			}
		}
	}
	return rankHosts(out)
}

// rankHosts puts 192.168/16 before 10/8 and 172.16/12, which are more often
// VPNs or VMs, and keeps at most four.
func rankHosts(in []string) []string {
	rank := func(s string) int {
		switch {
		case strings.HasPrefix(s, "192.168."):
			return 0
		case strings.HasPrefix(s, "10."):
			return 1
		}
		return 2
	}
	sort.SliceStable(in, func(i, j int) bool { return rank(in[i]) < rank(in[j]) })
	if len(in) > 4 {
		in = in[:4]
	}
	return in
}
