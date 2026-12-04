// Package tailnet finds this machine's Tailscale address so the companion can
// serve its agent API to other machines on the same tailnet, and nowhere else.
package tailnet

import (
	"errors"
	"net"
	"net/netip"
)

// Tailscale assigns IPv4 addresses from the CGNAT range and IPv6 addresses
// from its own ULA prefix.
var (
	cgnat = netip.MustParsePrefix("100.64.0.0/10")
	ula   = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// ErrNoAddress means no interface carries a Tailscale address.
var ErrNoAddress = errors.New("no Tailscale address found; is Tailscale connected?")

// IsTailnet reports whether ip belongs to a Tailscale range.
func IsTailnet(ip netip.Addr) bool {
	ip = ip.Unmap()
	return cgnat.Contains(ip) || ula.Contains(ip)
}

// Pick returns the first Tailscale address in addrs, preferring IPv4.
func Pick(addrs []net.Addr) (netip.Addr, error) {
	var v6 netip.Addr
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		if !ok || !IsTailnet(ip) {
			continue
		}
		ip = ip.Unmap()
		if ip.Is4() {
			return ip, nil
		}
		if !v6.IsValid() {
			v6 = ip
		}
	}
	if v6.IsValid() {
		return v6, nil
	}
	return netip.Addr{}, ErrNoAddress
}

// Address returns this machine's Tailscale address.
func Address() (netip.Addr, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return netip.Addr{}, err
	}
	return Pick(addrs)
}
