package monproxy

import (
	"net"
	"slices"
	"testing"
)

func TestInterfaceNetworks(t *testing.T) {
	addr := func(s string) net.Addr {
		ip, n, err := net.ParseCIDR(s)
		if err != nil {
			t.Fatal(err)
		}
		n.IP = ip
		return n
	}
	got := interfaceNetworks([]net.Addr{addr("192.0.2.10/24"), addr("127.0.0.1/8"), addr("fe80::1/64"), addr("2001:db8::5/64")})
	if !slices.Equal(got, []string{"192.0.2.0/24", "2001:db8::/64"}) {
		t.Fatalf("networks: %v", got)
	}
	if !virtualInterface("docker0") || !virtualInterface("veth12ab") || virtualInterface("eth0") {
		t.Fatal("virtual interfaces")
	}
	if !slices.Equal(splitList("192.0.2.0/24, 10.0.0.0/8"), []string{"192.0.2.0/24", "10.0.0.0/8"}) {
		t.Fatal("split")
	}
}
