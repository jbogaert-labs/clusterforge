package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func writeFile(t *testing.T, root, p, content string) {
	t.Helper()
	full := filepath.Join(root, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseKeepalivedVIPs(t *testing.T) {
	conf := `
vrrp_instance VI_1 {
    state MASTER
    interface eth0
    virtual_router_id 51
    virtual_ipaddress {
        10.0.10.100/24 dev eth0 # web
        10.0.10.101
    }
    track_script { chk_nginx }
}
vrrp_instance VI_2 {
    virtual_ipaddress
    {
        2001:db8::10/64
        10.0.10.100
    }
}
`
	got := parseKeepalivedVIPs(conf)
	want := []string{"10.0.10.100", "10.0.10.101", "2001:db8::10"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParseAptSimulation(t *testing.T) {
	out := `Reading package lists...
Inst libssl3 [3.0.11-1] (3.0.15-1~deb12u1 Debian-Security:12/stable-security [amd64])
Inst curl [7.88.1-10] (7.88.1-10+deb12u8 Debian:12.8/stable [amd64])
Conf libssl3 (3.0.15-1~deb12u1 Debian-Security:12/stable-security [amd64])
`
	u := parseAptSimulation([]byte(out))
	if u.Total != 2 || u.Security != 1 || !slices.Equal(u.Packages, []string{"libssl3", "curl"}) {
		t.Fatalf("got %+v", u)
	}
}

func TestParseSystemctlShow(t *testing.T) {
	out := "Id=ssh.service\nLoadState=loaded\nActiveState=active\nUnitFileState=enabled\n\n" +
		"Id=keepalived.service\nLoadState=not-found\nActiveState=inactive\nUnitFileState=\n\n" +
		"Id=docker.service\nLoadState=loaded\nActiveState=failed\nUnitFileState=enabled\n"
	got := parseSystemctlShow([]byte(out))
	if len(got) != 2 || got[0].Name != "ssh" || got[1].Active != "failed" {
		t.Fatalf("got %+v", got)
	}
}

// De PostgreSQL-instantie komt via een patroon in dezelfde aanroep mee.
func TestServicesWithPattern(t *testing.T) {
	var args []string
	c := &Collector{Run: func(_ context.Context, name string, a ...string) ([]byte, error) {
		args = a
		return []byte("Id=postgresql.service\nLoadState=loaded\nActiveState=active\nUnitFileState=enabled\n\n" +
			"Id=postgresql@16-main.service\nLoadState=loaded\nActiveState=failed\nUnitFileState=enabled-runtime\n"), nil
	}}
	got := c.services(context.Background())
	if !slices.Contains(args, "postgresql@*-main.service") || !slices.Contains(args, "redis-server.service") || !slices.Contains(args, "php8.4-fpm.service") {
		t.Fatalf("systemctl %v", args)
	}
	if len(got) != 2 || got[1].Name != "postgresql@16-main" || got[1].Active != "failed" {
		t.Fatalf("got %+v", got)
	}
}

func TestFactsFromRoot(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "/etc/os-release", "PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nID=debian\nVERSION_ID=\"13\"\nVERSION_CODENAME=trixie\n")
	writeFile(t, root, "/etc/machine-id", "0123456789abcdef0123456789ABCDEF\n")
	writeFile(t, root, "/proc/meminfo", "MemTotal:        2048000 kB\nSwapTotal:        512000 kB\n")
	writeFile(t, root, "/proc/stat", "cpu 1 2 3\nbtime 1759600000\n")
	writeFile(t, root, "/proc/sys/kernel/osrelease", "6.12.0-amd64\n")
	writeFile(t, root, "/proc/uptime", "12345.67 100.00\n")
	writeFile(t, root, "/proc/loadavg", "0.10 0.20 0.30 1/100 1234\n")
	writeFile(t, root, "/etc/keepalived/keepalived.conf", "vrrp_instance X {\n virtual_ipaddress {\n  10.1.1.1\n }\n}\n")
	c := &Collector{
		Root: root,
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			switch name {
			case "systemctl":
				return []byte("Id=keepalived.service\nLoadState=loaded\nActiveState=active\nUnitFileState=enabled\n"), nil
			case "systemd-detect-virt":
				return []byte("kvm\n"), nil
			}
			return nil, errors.New("niet gevonden")
		},
		Addresses: func() []string { return []string{"10.1.1.1"} },
	}
	f := c.Facts(context.Background())
	if f.OS.ID != "debian" || f.OS.VersionID != "13" || f.OS.PrettyName != "Debian GNU/Linux 13 (trixie)" {
		t.Errorf("os: %+v", f.OS)
	}
	if f.MachineID != "0123456789abcdef0123456789abcdef" || f.Kernel != "6.12.0-amd64" || f.Virtualization != "kvm" {
		t.Errorf("facts: %+v", f)
	}
	if f.MemoryBytes != 2048000*1024 || f.SwapBytes != 512000*1024 || f.BootTime.Unix() != 1759600000 {
		t.Errorf("geheugen of boottijd: %+v", f)
	}
	if f.Keepalived == nil || f.Keepalived.Active != "active" || !slices.Equal(f.Keepalived.VIPs, []string{"10.1.1.1"}) {
		t.Errorf("keepalived: %+v", f.Keepalived)
	}
	if f.Docker != nil || f.Upgrades != nil {
		t.Errorf("docker of apt zonder binaries: %+v %+v", f.Docker, f.Upgrades)
	}
	hb := c.Heartbeat(context.Background(), "1.0")
	if hb.UptimeSeconds != 12345 || hb.Load != [3]float64{0.1, 0.2, 0.3} || hb.Services["keepalived"] != "active" {
		t.Errorf("heartbeat: %+v", hb)
	}
}

// A share, a FUSE mount and a second mount of a disk are reported by
// their mount point, next to the file systems that are measured.
func TestOtherMounts(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "/proc/mounts", strings.Join([]string{
		"/dev/sda1 / ext4 rw 0 0",
		"proc /proc proc rw 0 0",
		"tmpfs /run tmpfs rw 0 0",
		"overlay /var/lib/docker/overlay2/abc/merged overlay rw 0 0",
		"nas.example.com:/export /mnt/nas nfs4 rw 0 0",
		"/dev/sdb1 /mnt/usb\\040disk fuseblk rw 0 0",
		"/dev/sda1 /srv/again ext4 rw 0 0",
		"tank/data /tank/data zfs rw 0 0",
		"nas.example.com:/export /mnt/nas nfs4 rw 0 0",
		"",
	}, "\n"))
	c := &Collector{Root: root, Statfs: func(string) (uint64, uint64, uint64, bool) { return 100, 50, 50, true }}
	fs := c.filesystems()
	var measured []string
	for _, f := range fs {
		measured = append(measured, f.Mount)
	}
	if !slices.Equal(measured, []string{"/", "/tank/data"}) {
		t.Fatalf("measured: %v", measured)
	}
	if got, want := c.otherMounts(fs), []string{"/mnt/nas", "/srv/again", "/mnt/usb disk"}; !slices.Equal(got, want) {
		t.Errorf("other mounts: %q, want %q", got, want)
	}
	// Nothing else mounted still says so on the wire: the server tells an
	// agent that knows the list from an older one by it.
	writeFile(t, root, "/proc/mounts", "/dev/sda1 / ext4 rw 0 0\n")
	f := c.Facts(context.Background())
	if f.Mounts == nil || len(f.Mounts.Other) != 0 {
		t.Fatalf("no other mounts: %+v", f.Mounts)
	}
	b, _ := json.Marshal(f)
	var back protocol.Facts
	if err := json.Unmarshal(b, &back); err != nil || back.Mounts == nil {
		t.Errorf("the empty list is lost on the wire: %v, %s", err, b)
	}
	// It changes with every backup, so it is not part of what counts as a
	// change of the node, and the stable facts of a node look as before.
	stable, _ := json.Marshal(f.Stable())
	if strings.Contains(string(stable), "mounts") {
		t.Errorf("stable facts name the mounts: %s", stable)
	}
}

func TestHeartbeatStateAutoRestart(t *testing.T) {
	for _, tc := range []struct {
		u    UnitInfo
		want string
	}{
		{UnitInfo{Active: "activating", Result: "exit-code"}, "auto-restart"},
		{UnitInfo{Active: "activating", Result: "success"}, "activating"},
		{UnitInfo{Active: "activating"}, "activating"},
		{UnitInfo{Active: "active", Result: "exit-code"}, "active"},
		{UnitInfo{Active: "failed", Result: "exit-code"}, "failed"},
	} {
		if got := heartbeatState(tc.u); got != tc.want {
			t.Errorf("%+v: %s, wil %s", tc.u, got, tc.want)
		}
	}
}

// Bug 7/12: in een LXC is /proc/loadavg die van de host; de heartbeat
// stuurt daar de CPU-druk van de eigen cgroup mee.
func TestCgroupCPUPressure(t *testing.T) {
	root := t.TempDir()
	c := &Collector{Root: root}
	writeFile(t, root, "sys/fs/cgroup/cpu.pressure", "some avg10=12.50 avg60=3.00 avg300=1.00 total=123\nfull avg10=1.00 avg60=0.00 avg300=0.00 total=1\n")
	if p := c.cgroupCPUPressure(); p != nil {
		t.Fatalf("buiten een container zonder /proc/pressure: %v", *p)
	}
	writeFile(t, root, "proc/pressure/cpu", "some avg10=3.00 avg60=2.00 avg300=1.00 total=9\n")
	if p := c.cgroupCPUPressure(); p == nil || *p != 3 {
		t.Fatalf("op een host: %v", p)
	}
	writeFile(t, root, "run/systemd/container", "lxc\n")
	if p := c.cgroupCPUPressure(); p == nil || *p != 12.5 {
		t.Fatalf("in een LXC: %v", p)
	}
	if p := parseCPUPressure("rommel"); p != nil {
		t.Fatalf("rommel: %v", *p)
	}
}

// Bug 7/12 (homepage b6eec42): een container zonder cpu.pressure stuurt het
// deel van de tijd dat zijn cgroup afgeknepen werd, nooit de druk of load
// van de host; zonder /run/systemd/container herkent de agent een
// container aan container= in de omgeving van PID 1.
func TestContainerCPUPressureFallback(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	c := &Collector{Root: root, now: func() time.Time { return now }}
	writeFile(t, root, "proc/pressure/cpu", "some avg10=90.00 avg60=2.00 avg300=1.00 total=9\n")
	writeFile(t, root, "proc/1/environ", "PATH=/usr/bin\x00container=lxc\x00")
	writeFile(t, root, "sys/fs/cgroup/cpu.stat", "usage_usec 100\nnr_throttled 0\nthrottled_usec 1000000\n")
	if p := c.cgroupCPUPressure(); p != nil {
		t.Fatalf("eerste meting: %v (niet de 90 %% van de host)", *p)
	}
	now = now.Add(10 * time.Second)
	writeFile(t, root, "sys/fs/cgroup/cpu.stat", "usage_usec 100\nnr_throttled 3\nthrottled_usec 3500000\n")
	if p := c.cgroupCPUPressure(); p == nil || *p != 25 {
		t.Fatalf("2,5 s van 10 s afgeknepen: %v", p)
	}
	now = now.Add(10 * time.Second)
	if p := c.cgroupCPUPressure(); p == nil || *p != 0 {
		t.Fatalf("niets afgeknepen: %v", p)
	}
	writeFile(t, root, "sys/fs/cgroup/cpu.pressure", "some avg10=4.00 avg60=3.00 avg300=1.00 total=123\n")
	if p := c.cgroupCPUPressure(); p == nil || *p != 4 {
		t.Fatalf("met cpu.pressure: %v", p)
	}
}
