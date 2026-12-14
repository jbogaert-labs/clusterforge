package security

import (
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Backlog 22: de statistiek van HAProxy zonder login wordt een bevinding,
// uit een ingelezen rapport (http-title) en uit de eigen scanner, maar
// nooit twee keer.
func TestHAProxyStatsFinding(t *testing.T) {
	port := protocol.ScanPort{Port: 7000, Proto: "tcp", Service: "http", Scripts: map[string]string{"http-title": "Statistics Report for HAProxy"}}
	res := &protocol.ScanResult{Hosts: []protocol.ScanHost{{Addr: "192.168.10.191", Ports: []protocol.ScanPort{port}}}}

	_, drafts, _ := analyzeHosts(res, nil, nil, time.Now())
	ds := drafts["192.168.10.191"]
	if len(ds) != 1 || ds[0].Key != "dienst:haproxy-stats:7000/tcp" || ds[0].Severity != SevMedium || !strings.Contains(ds[0].Fix, "stats auth") {
		t.Fatalf("import: %+v", ds)
	}

	probes := []protocol.ProbeResult{{Addr: "192.168.10.191", Port: 7000, Hits: []protocol.ProbeHit{{ID: "haproxy-admin", Detail: "statistiekpagina met beheeracties, zonder login"}}}}
	_, drafts, _ = analyzeHosts(res, nil, probes, time.Now())
	ds = drafts["192.168.10.191"]
	var stats int
	for _, d := range ds {
		if strings.HasPrefix(d.Key, "dienst:haproxy-") {
			stats++
		}
	}
	if stats != 1 || ds[0].Key != "dienst:haproxy-admin:7000/tcp" { // alleen de zwaardere
		t.Fatalf("scan: %+v", ds)
	}
	probes[0].Hits[0].ID = "haproxy-stats"
	_, drafts, _ = analyzeHosts(res, nil, probes, time.Now())
	if ds = drafts["192.168.10.191"]; len(ds) != 1 {
		t.Fatalf("dubbele bevinding: %+v", ds)
	}

	// Poort 7000 zonder -sV-naam wordt toch aangesproken.
	res.Hosts[0].Ports[0].Service = "afs3-fileserver"
	if ts := probeTargets(res); len(ts) != 1 || ts[0].Kind != protocol.ProbeHTTP {
		t.Fatalf("doelen: %+v", ts)
	}
}
