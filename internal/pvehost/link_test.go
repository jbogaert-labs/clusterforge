package pvehost

import (
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestMatchGuest(t *testing.T) {
	c := uuid.New()
	g := func(vmid int, name, net string) GuestMatch {
		return GuestMatch{ConnectionID: c, Host: "pve1", Guest: protocol.PVEGuest{VMID: vmid, Name: name, Nets: []string{net}}}
	}
	all := []GuestMatch{
		g(146, "jbogaertmedia", "name=eth0,bridge=vmbr0,ip=192.168.103.146/24"),
		g(147, "JbogaertMedia2", "name=eth0,bridge=vmbr0,ip=192.168.103.147/24"),
		g(148, "jbogaertmedia3", "name=eth0,bridge=vmbr0,ip=dhcp"),
		{ConnectionID: c, Host: "pve1", Guest: protocol.PVEGuest{VMID: 9000, Name: "jbogaertmedia2", Template: true}},
	}
	if m, ok, why := MatchGuest("jbogaertmedia2", "", all); !ok || m.Guest.VMID != 147 {
		t.Fatalf("op naam: %+v %s", m, why)
	}
	if m, ok, _ := MatchGuest("media-x.lan", "192.168.103.146", all); !ok || m.Guest.VMID != 146 {
		t.Fatalf("op adres: %+v", m)
	}
	if m, ok, _ := MatchGuest("jbogaertmedia3.jbogaert.be", "", all); !ok || m.Guest.VMID != 148 {
		t.Fatalf("korte naam: %+v", m)
	}
	if _, ok, why := MatchGuest("onbekend", "10.0.0.1", all); ok || why == "" {
		t.Fatal("geen treffer verwacht")
	}
	dup := append(all, g(200, "jbogaertmedia", ""))
	if _, ok, why := MatchGuest("jbogaertmedia", "", dup); ok || why == "" {
		t.Fatal("twee treffers: niet koppelen")
	}
}
