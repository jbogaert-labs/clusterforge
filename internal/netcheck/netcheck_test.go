package netcheck

import (
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

func TestNTP(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pc.Close() }()
	go func() {
		buf := make([]byte, 48)
		for {
			_, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			resp := make([]byte, 48)
			resp[0], resp[1] = 0x1c, 2 // server, stratum 2
			binary.BigEndian.PutUint32(resp[40:], 3_900_000_000)
			_, _ = pc.WriteTo(resp, addr)
		}
	}()
	_, port, _ := net.SplitHostPort(pc.LocalAddr().String())
	p := func(v ...string) func(int) string {
		return func(i int) string {
			if i < len(v) {
				return v[i]
			}
			return ""
		}
	}
	if v, err := UDPService(context.Background(), "net.udp.service", p("ntp", "127.0.0.1", port), "", time.Second); err != nil || v != "1" {
		t.Fatalf("ntp %q %v", v, err)
	}
	if v, _ := UDPService(context.Background(), "net.udp.service", p("ntp", "127.0.0.1", "1"), "", 300*time.Millisecond); v != "0" {
		t.Fatalf("closed port %q", v)
	}
	if _, err := UDPService(context.Background(), "net.udp.service", p("snmp"), "", time.Second); err == nil {
		t.Fatal("snmp accepted")
	}
	if _, err := DNS(context.Background(), "net.dns", p("not-an-ip", "example.org"), time.Second); err == nil {
		t.Fatal("bad server accepted")
	}
	if _, err := DNS(context.Background(), "net.dns.record", p("", "example.org", "HINFO"), time.Second); err == nil {
		t.Fatal("HINFO accepted")
	}
}
