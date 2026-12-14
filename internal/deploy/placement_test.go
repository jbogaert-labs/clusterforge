package deploy

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/proxmox"
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// 7/12: een keuze voor rol "node" bij een template met rol "relay" werd stil
// genegeerd.
func TestUnknownPlacement(t *testing.T) {
	nodes := []plannedNode{{Role: "relay", Index: 1}, {Role: "relay", Index: 2}}
	if err := unknownPlacement([]Placement{{Role: "relay", Index: 2, Host: "pve1"}}, nodes); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		pl   Placement
		want string
	}{
		{Placement{Role: "node", Index: 1, Host: "pve1"}, `kent de rol "node" niet; kies uit relay (1-2)`},
		{Placement{Role: "relay", Index: 3, Host: "pve1"}, "heeft maar 2 node(s)"},
	} {
		err := unknownPlacement([]Placement{c.pl}, nodes)
		var ve ValidationError
		if !errors.As(err, &ve) || ve.Field != "target.placement" || !strings.Contains(ve.Msg, c.want) {
			t.Errorf("%+v: %v", c.pl, err)
		}
	}
}

// 7/12: de echte reden waarom een host niet kan, niet "offline of heeft
// geen agent".
func TestHostUnusable(t *testing.T) {
	hosts := []proxmox.HostInfo{{Name: "elitedeskmini", Online: true}, {Name: "i9", Online: false}, {Name: "pve3", Online: true}}
	old := time.Now().Add(-5 * time.Minute)
	agents := map[string]pvehost.Host{
		"elitedeskmini": {PVENode: "elitedeskmini", Protocol: protocol.Version, HeartbeatAt: &old},
		"pve3":          {PVENode: "pve3", Online: true, Protocol: 1},
	}
	for name, want := range map[string]string{
		"onbekend":      "bestaat niet in deze Proxmox-koppeling",
		"i9":            "Proxmox meldt host i9 als offline",
		"elitedeskmini": "laatste hartslag 5m0s geleden",
		"pve3":          "is te oud",
	} {
		if got := hostUnusable(name, hosts, agents, true); !strings.Contains(got, want) {
			t.Errorf("%s: %q, wil %q", name, got, want)
		}
	}
	delete(agents, "elitedeskmini")
	if got := hostUnusable("elitedeskmini", hosts, agents, true); !strings.Contains(got, "geen agent") {
		t.Errorf("zonder agent: %q", got)
	}
}

// fakeHostAgents kent alleen Find; placeNodes met enkel eigen CT's vraagt
// niets anders.
type fakeHostAgents struct {
	HostAgents
	hosts []pvehost.Host
}

func (f fakeHostAgents) Find(_ context.Context, name string) (pvehost.Host, error) {
	return pvehost.FindHost(f.hosts, name)
}

// TestPlaceOwnCT (8/12): een eigen CT (vm.net) komt op zijn host, ook
// buiten de koppeling van het cluster en zonder Proxmox-API.
func TestPlaceOwnCT(t *testing.T) {
	now := time.Now()
	s := &Service{Hosts: fakeHostAgents{hosts: []pvehost.Host{
		{PVENode: "DomoticaPI", Hostname: "domotica-pi", Protocol: protocol.Version, Online: true, HeartbeatAt: &now, Supported: true},
		{PVENode: "oud", Protocol: protocol.Version, Online: false, HeartbeatAt: &now, Supported: true},
	}}}
	own := &templates.OwnCT{Address: "192.168.30.204/24", Gateway: "192.168.30.1", Bridge: "vmbr0", Storage: "local"}
	p := &params{Nodes: []plannedNode{{Hostname: "media-camera-01", Role: "camera", Index: 1,
		VM: templates.VMShape{Host: "domotica-pi", Own: own}}}}
	if err := s.placeNodes(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if n := p.Nodes[0]; n.Host != "DomoticaPI" || n.Storage != "local" {
		t.Fatalf("plaatsing %+v", n)
	}
	p.Nodes[0].VM.Host = "oud"
	err := s.placeNodes(context.Background(), p)
	var ve ValidationError
	if !errors.As(err, &ve) || !strings.Contains(ve.Msg, "offline") {
		t.Fatalf("offline host: %v", err)
	}
}

func TestOwnStorage(t *testing.T) {
	inv := protocol.PVEInventory{Node: "DomoticaPI", Storages: []protocol.PVEStorage{
		{Name: "local", Content: "vztmpl,iso,backup", Active: true, Avail: 900 << 30},
		{Name: "ssd", Content: "rootdir,images", Active: true, Avail: 100 << 30},
		{Name: "weg", Content: "rootdir", Active: false, Avail: 2000 << 30},
	}}
	if st, err := ownStorage(inv, ""); err != nil || st != "ssd" {
		t.Fatalf("auto: %s %v", st, err)
	}
	if _, err := ownStorage(inv, "local"); err == nil || !strings.Contains(err.Error(), "pvesm set local --content vztmpl,iso,backup,rootdir") {
		t.Fatalf("local zonder containers: %v", err)
	}
	if _, err := ownStorage(inv, "weg"); err == nil || !strings.Contains(err.Error(), "niet actief") {
		t.Fatalf("niet actief: %v", err)
	}
	if _, err := ownStorage(protocol.PVEInventory{Node: "pi"}, ""); err == nil {
		t.Fatal("geen storage aanvaard")
	}
}
