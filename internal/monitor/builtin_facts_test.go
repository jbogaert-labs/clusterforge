package monitor

import (
	"encoding/json"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestFactItems(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	id := uuid.New()
	f := &protocol.Facts{
		Kernel: "6.8.12-1", KernelInstalled: "6.8.12-4", RebootRequired: true,
		AptUpdatedAt: now.Add(-30 * time.Hour),
		Upgrades:     &protocol.Upgrades{Total: 12, Security: 3},
		Docker: &protocol.Docker{Containers: 7, Projects: []protocol.ComposeProject{
			{Name: "web", Status: "running(3)"}, {Name: "db", Status: "running(1), exited(1)"}, {Name: "old", Status: "running(1)", Missing: []string{"x.yml"}},
		}},
		Keepalived:   &protocol.Keepalived{Active: "active", VIPs: []string{"192.0.2.10"}, Instances: []protocol.VRRPInstance{{Name: "VI_1", VIPs: []string{"192.0.2.10/24"}, Interface: "eth0", VRID: 51, State: "MASTER"}}},
		Services:     []protocol.Service{{Name: "nginx.service", Active: "active"}},
		Listeners:    []protocol.Listener{{Proto: "tcp", Port: 443}},
		Faults:       []string{"a", "b"},
		Certificates: []protocol.Certificate{{NotAfter: now.Add(10 * 24 * time.Hour)}, {NotAfter: now.Add(90 * 24 * time.Hour)}},
		Filesystems:  []protocol.Filesystem{{Mount: "/", Type: "ext4", SizeBytes: 100, UsedBytes: 40}, {Mount: "/data", Device: "tank/data", Type: "zfs", SizeBytes: 100, UsedBytes: 85}, {Mount: "/run", Type: "tmpfs", SizeBytes: 100, UsedBytes: 99}},
		Interfaces:   []protocol.Interface{{Name: "lo"}, {Name: "eth0", Kind: "physical", Addresses: []string{"192.0.2.21/24", "192.0.2.10/32"}}, {Name: "veth12ab", Kind: "veth"}, {Name: "br-3f2a", Kind: "bridge"}, {Name: "vmbr0", Kind: "bridge"}},
		Apps:         []protocol.AppStatus{{App: "media", Version: "1.2.0", Checks: []protocol.AppCheck{{ID: "db", OK: true}, {ID: "disk", OK: false, Detail: "90%"}}}},
	}
	r := &builtinRun{s: &Service{}, now: now, factsCache: map[uuid.UUID]*protocol.Facts{id: f}}
	h := &engHost{nodeID: &id}
	for key, want := range map[string]string{
		"cf.reboot.required": "1", "cf.kernel.pending": "1", "cf.upgrades[security]": "3", "cf.upgrades": "12",
		"cf.apt.age": "30", "cf.docker.containers": "7", "cf.docker.projects.down": "2",
		"cf.docker.projects.down.list": "db (running(1), exited(1)), old (running(1))",
		"cf.docker.project.up[web]":    "1", "cf.docker.project.up[db]": "0",
		"cf.vrrp.state[VI_1]": "1", "cf.vrrp.vips": "1", "cf.vrrp.active": "1",
		"cf.service.active[nginx]": "1", "cf.service.active[apache2]": "0",
		"cf.listen[443,tcp]": "1", "cf.listen[80]": "0", "cf.faults": "2",
		"cf.certs.local.days": "10", "cf.fs.pused.max": "85", "cf.fs.pused.max.name": "/data",
		"cf.app.check[media,disk]": "0", "cf.app.check.detail[media,disk]": "90%", "cf.app.checks.failed": "1",
		"cf.app.version[media]": "1.2.0",
	} {
		got, err := r.value(h, key)
		if err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", key, got, err, want)
		}
	}
	if v, err := r.value(h, "vfs.fs.discovery"); err != nil || v != `[{"{#FSDEVICE}":"","{#FSNAME}":"/","{#FSPOOL}":"","{#FSTYPE}":"ext4"},{"{#FSDEVICE}":"tank/data","{#FSNAME}":"/data","{#FSPOOL}":"tank","{#FSTYPE}":"zfs"}]` {
		t.Errorf("fs discovery: %s %v", v, err)
	}
	if v, err := r.value(h, "net.if.discovery"); err != nil || v != `[{"{#IFKIND}":"physical","{#IFNAME}":"eth0"},{"{#IFKIND}":"bridge","{#IFNAME}":"vmbr0"}]` {
		t.Errorf("if discovery: %s %v", v, err)
	}
	v, err := r.value(h, "cf.docker.discovery")
	var rows []map[string]string
	if err != nil || json.Unmarshal([]byte(v), &rows) != nil || len(rows) != 3 || rows[0]["{#PROJECT}"] != "web" {
		t.Fatalf("discovery %s %v", v, err)
	}
	if _, err := r.value(&engHost{}, "cf.faults"); err == nil {
		t.Fatal("host without agent")
	}
}

// Service discovery comes from the listeners the agent reports: one row
// per service, protocol and fixed port.
func TestServiceDiscovery(t *testing.T) {
	id := uuid.New()
	f := &protocol.Facts{Listeners: []protocol.Listener{
		{Proto: "tcp", Addr: "0.0.0.0", Port: 443, Unit: "nginx"},
		{Proto: "tcp", Addr: "::", Port: 443, Unit: "nginx"},
		{Proto: "tcp", Addr: "127.0.0.1", Port: 5432, Unit: "postgresql@16-main"},
		{Proto: "udp", Addr: "0.0.0.0", Port: 45123, Unit: "rpc-statd"},
		{Proto: "tcp", Addr: "0.0.0.0", Port: 22},
		// RPC client sockets from bindresvport(), as pvestatd opens them.
		{Proto: "udp", Addr: "0.0.0.0", Port: 600, Unit: "pvestatd"},
		{Proto: "udp", Addr: "0.0.0.0", Port: 1021, Unit: "nfs-client"},
	}}
	r := &builtinRun{s: &Service{}, now: time.Now(), factsCache: map[uuid.UUID]*protocol.Facts{id: f}}
	h := &engHost{nodeID: &id}
	v, err := r.value(h, "cf.service.discovery")
	want := `[{"{#ADDR}":"0.0.0.0","{#PORT}":"443","{#PROTO}":"tcp","{#SCOPE}":"network","{#SERVICE}":"nginx"},` +
		`{"{#ADDR}":"127.0.0.1","{#PORT}":"5432","{#PROTO}":"tcp","{#SCOPE}":"local","{#SERVICE}":"postgresql@16-main"}]`
	if err != nil || v != want {
		t.Fatalf("discovery:\n%s\n%v", v, err)
	}
	for key, want := range map[string]string{
		"cf.service.listening[nginx,tcp,443]": "1", "cf.service.listening[nginx,udp,443]": "0",
		"cf.service.listening[nginx,,443]": "1", "cf.service.listening[nginx,tcp,80]": "0",
		"cf.services.listening": "2",
	} {
		if got, err := r.value(h, key); err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", key, got, err, want)
		}
	}
	if _, err := r.value(h, "cf.service.listening[nginx,tcp,x]"); err == nil {
		t.Error("bad port accepted")
	}
	// A service that really stops listening is still reported.
	f.Listeners = f.Listeners[1:2]
	if got, _ := r.value(h, "cf.service.listening[nginx,tcp,443]"); got != "1" {
		t.Errorf("one address left: %q", got)
	}
	f.Listeners = nil
	if got, _ := r.value(h, "cf.service.listening[nginx,tcp,443]"); got != "0" {
		t.Errorf("nginx gone: %q", got)
	}
}

// The ports that come and go: the reserved client range for UDP only, and
// the services skipped by default, while a fixed service is kept.
func TestServiceTransientPorts(t *testing.T) {
	for _, c := range []struct {
		proto string
		port  int
		want  bool
	}{{"udp", 599, false}, {"udp", 600, true}, {"udp", 1021, true}, {"udp", 1023, true}, {"udp", 1024, false},
		{"tcp", 636, false}, {"tcp", 993, false}, {"udp", 32768, true}, {"tcp", 40000, true}, {"tcp", 443, false}} {
		if got := transientPort(c.proto, c.port); got != c.want {
			t.Errorf("%s/%d: %v", c.proto, c.port, got)
		}
	}
	re := regexp.MustCompile(serviceIgnoreDefault)
	for unit, skip := range map[string]bool{"pvestatd": true, "docker": true, "containerd": true, "cf-agent": true,
		"systemd-resolved": true, "nginx": false, "pveproxy": false, "dockerd-extra": false, "postgresql@16-main": false} {
		if re.MatchString(unit) != skip {
			t.Errorf("%s: skip %v", unit, !skip)
		}
	}
}
