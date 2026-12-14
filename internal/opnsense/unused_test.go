package opnsense

import (
	"net"
	"strings"
	"testing"
)

// TestPlanUnused: een VLAN zonder verkeer, ARP of node lijkt ongebruikt;
// regels die niet loggen staan in een opmerking (testronde 30/11, punt 16).
func TestPlanUnused(t *testing.T) {
	_, n105, _ := net.ParseCIDR("192.168.105.0/24")
	_, n106, _ := net.ParseCIDR("192.168.106.0/24")
	in := adviceInput{
		VLANsKnown: true,
		VLANs: []vlanIface{
			{Name: "opt5", Device: "vlan0.105", Descr: "Docker", Nets: []*net.IPNet{n105}},
			{Name: "opt6", Device: "vlan0.106", Descr: "Gasten", Nets: []*net.IPNet{n106}, Flows: 12},
			{Name: "opt7", Device: "vlan0.107", Descr: "IoT", ARP: 2},
			{Name: "opt8", Device: "vlan0.108", Descr: "Lab", Node: "lab1"},
		},
		Rules: []haveObj{
			{UUID: "a", F: map[string]string{"interface": "opt5", "action": "pass", "description": "Docker naar DNS", "log": "1"}},
			{UUID: "b", F: map[string]string{"interface": "lan", "action": "pass", "description": "LAN alles"}},
			{UUID: "c", F: map[string]string{"interface": "lan", "action": "pass", "description": "uit", "enabled": "0"}},
		},
	}
	items, notes := planUnused(in)
	if len(items) != 1 || items[0].Key != "vlan:vlan0.105" || items[0].Kind != "vlan" || items[0].Op != "conflict" || items[0].call != nil ||
		items[0].Title != "VLAN Docker (vlan0.105) lijkt ongebruikt" || !strings.Contains(items[0].Detail, "1 regels op: “Docker naar DNS”") {
		t.Fatalf("items: %+v", items)
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "1 doorlaatregels loggen niet (“LAN alles”)") {
		t.Fatalf("notes: %v", notes)
	}
	in.VLANsKnown = false
	if items, _ := planUnused(in); len(items) != 0 {
		t.Fatalf("zonder kennis: %+v", items)
	}
}

func TestParseARPAndVLAN(t *testing.T) {
	for _, raw := range []string{`[{"ip":"1.2.3.4","intf":"vlan0.105"}]`, `{"rows":[{"ip":"1.2.3.4","intf":"vlan0.105"}]}`} {
		got, err := parseARP([]byte(raw))
		if err != nil || len(got) != 1 || got[0].Intf != "vlan0.105" {
			t.Fatalf("%s: %+v %v", raw, got, err)
		}
	}
	for dev, want := range map[string]bool{"vlan0.105": true, "vlan01": true, "igb0_vlan10": true, "igb1.20": true, "igb0": false, "vtnet1": false} {
		if vlanDevice.MatchString(dev) != want {
			t.Errorf("%s: wil %v", dev, want)
		}
	}
}
