package monproxy

import (
	"context"
	"encoding/json"
	"net"
	"strconv"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

func TestDiscover(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	params := map[string]any{"ports": []any{float64(port)}, "exclude": []any{"127.0.0.2"}}
	v, err := runCheck(context.Background(), monitor.CheckRequest{Key: "net.discover[127.0.0.0/29]", Params: params})
	if err != nil {
		t.Fatal(err)
	}
	var hits []monitor.SubnetHit
	if err := json.Unmarshal([]byte(v), &hits); err != nil {
		t.Fatal(err)
	}
	var one *monitor.SubnetHit
	for i, h := range hits {
		if h.IP == "127.0.0.2" || h.IP == "127.0.0.0" || h.IP == "127.0.0.7" {
			t.Fatalf("excluded or network address scanned: %+v", h)
		}
		if h.IP == "127.0.0.1" {
			one = &hits[i]
		}
	}
	if one == nil || len(one.Ports) != 1 || strconv.Itoa(one.Ports[0]) != strconv.Itoa(port) {
		t.Fatalf("127.0.0.1 with its port: %+v", hits)
	}
	if _, err := runCheck(context.Background(), monitor.CheckRequest{Key: "net.discover[10.0.0.0/16]"}); err == nil {
		t.Fatal("scanned a /16")
	}
}
