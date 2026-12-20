package opnsense

import (
	"encoding/json"
	"testing"
)

func TestParseNeighbours(t *testing.T) {
	arp := parseNeighbours(json.RawMessage(`[{"mac":"AA:BB:CC:00:11:22","ip":"192.0.2.10","intf":"vlan01","manufacturer":"Acme","hostname":"cam1","permanent":false},
		{"mac":"aa:bb:cc:00:11:ff","ip":"192.0.2.1","intf":"vlan01","permanent":true},{"mac":"(incomplete)","ip":"192.0.2.99","intf":"vlan01"}]`), "arp")
	if len(arp) != 2 || arp[0].MAC != "aa:bb:cc:00:11:22" || arp[0].Vendor != "Acme" || arp[0].Interface != "vlan01" || !arp[1].Permanent {
		t.Fatalf("arp: %+v", arp)
	}
	leases := parseNeighbours(json.RawMessage(`{"rows":[{"address":"192.0.2.20","hwaddr":"aa-bb-cc-00-11-33","hostname":"tv","if":"vlan02","state":"active"},
		{"address":"192.0.2.21","mac":"aa:bb:cc:00:11:44","hostname":"old","if":"vlan02","state":"expired"}]}`), "lease")
	if len(leases) != 1 || leases[0].MAC != "aa:bb:cc:00:11:33" || leases[0].Hostname != "tv" || leases[0].Interface != "vlan02" {
		t.Fatalf("leases: %+v", leases)
	}
	if parseNeighbours(json.RawMessage(`"nope"`), "ndp") != nil {
		t.Fatal("garbage")
	}
}
