package pvehost

import (
	"strings"
	"testing"
)

// TestFindHost (8/12): de camera-node zoekt zijn Proxmox-host op naam in
// elke koppeling: eerst de naam in Proxmox, dan de hostname van de agent,
// dan zonder hoofdletters; twee treffers is een fout.
func TestFindHost(t *testing.T) {
	hosts := []Host{
		{PVENode: "I9", Hostname: "i9"},
		{PVENode: "DomoticaPI", Hostname: "domotica-pi"},
		{PVENode: "z2mini", Hostname: "Z2"},
		{PVENode: "z2", Hostname: "z2b"},
	}
	for name, want := range map[string]string{
		"DomoticaPI": "DomoticaPI", "domotica-pi": "DomoticaPI", "domoticapi": "DomoticaPI", "i9": "I9", "Z2": "z2mini", "z2": "z2",
	} {
		h, err := FindHost(hosts, name)
		if err != nil || h.PVENode != want {
			t.Errorf("%s: %s %v", name, h.PVENode, err)
		}
	}
	if _, err := FindHost(hosts, "pi"); err == nil || !strings.Contains(err.Error(), "Agent installeren") {
		t.Fatalf("onbekend: %v", err)
	}
	if _, err := FindHost(append(hosts, Host{PVENode: "domoticapi"}), "DOMOTICAPI"); err == nil || !strings.Contains(err.Error(), "2 Proxmox-hosts") {
		t.Fatalf("dubbel: %v", err)
	}
}
