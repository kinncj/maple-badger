package tailnet

import (
	"errors"
	"net"
	"testing"
)

func ipnet(s string) net.Addr {
	ip, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	n.IP = ip
	return n
}

func TestPick(t *testing.T) {
	for _, tc := range []struct {
		name  string
		addrs []net.Addr
		want  string
	}{
		{"prefers v4", []net.Addr{ipnet("192.168.1.4/24"), ipnet("fd7a:115c:a1e0::1/128"), ipnet("100.101.102.103/32")}, "100.101.102.103"},
		{"v6 only", []net.Addr{ipnet("10.0.0.2/8"), ipnet("fd7a:115c:a1e0:ab12::5/128")}, "fd7a:115c:a1e0:ab12::5"},
		{"outside cgnat", []net.Addr{ipnet("100.128.0.1/32"), ipnet("127.0.0.1/8")}, ""},
	} {
		got, err := Pick(tc.addrs)
		if tc.want == "" {
			if !errors.Is(err, ErrNoAddress) {
				t.Errorf("%s: got %v, %v; want ErrNoAddress", tc.name, got, err)
			}
			continue
		}
		if err != nil || got.String() != tc.want {
			t.Errorf("%s: got %v, %v; want %s", tc.name, got, err, tc.want)
		}
	}
}
