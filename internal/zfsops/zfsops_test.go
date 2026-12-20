package zfsops

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// statusJSON is zpool status -jP tank as OpenZFS 2.3 prints it (shortened).
const statusJSON = `{"output_version":{"command":"zpool status","vers_major":0,"vers_minor":1},"pools":{"tank":{"name":"tank","state":"ONLINE",` +
	`"scan_stats":{"function":"SCRUB","state":"FINISHED"},` +
	`"vdevs":{"tank":{"name":"tank","vdev_type":"root","state":"ONLINE","vdevs":{` +
	`"mirror-0":{"name":"mirror-0","vdev_type":"mirror","state":"ONLINE","vdevs":{` +
	`"/dev/disk/by-id/ata-WDC_A-part1":{"name":"/dev/disk/by-id/ata-WDC_A-part1","vdev_type":"disk","state":"ONLINE","path":"/dev/disk/by-id/ata-WDC_A-part1"},` +
	`"/dev/disk/by-id/ata-WDC_B-part1":{"name":"/dev/disk/by-id/ata-WDC_B-part1","vdev_type":"disk","state":"FAULTED","path":"/dev/disk/by-id/ata-WDC_B-part1"}}}}}},` +
	`"logs":{"/dev/disk/by-id/nvme-SLOG-part1":{"name":"/dev/disk/by-id/nvme-SLOG-part1","vdev_type":"disk","state":"ONLINE","path":"/dev/disk/by-id/nvme-SLOG-part1"}},` +
	`"l2cache":{"/dev/disk/by-id/nvme-L2-part2":{"name":"/dev/disk/by-id/nvme-L2-part2","vdev_type":"disk","state":"ONLINE","path":"/dev/disk/by-id/nvme-L2-part2"}}}}}`

func sample() []string {
	return []string{
		"CFZO pool\ttank\t8000000000000\t2000000000000\t6000000000000\t3\t25\tONLINE\toff\ton",
		"CFZO status\t" + statusJSON,
		"CFZO ds\ttank\tfilesystem\t2000\t6000\t100\t/tank\tlz4\t131072\toff\tstandard\t0\t0\t1.20x",
		"CFZO ds\ttank/media\tfilesystem\t1500\t6000\t1500\t/tank/media\tzstd\t1048576\toff\tstandard\t0\t0\t1.01x",
		"CFZO snap\ttank/media@auto-1\t10\t1500\t1700000000",
		"CFZO snapcount\t1",
		"CFZO arc\t0\t-\t4000\t5000\t16000\t90\t10\t0",
		"CFZO mem\t34359738368",
		"some other line from the agent",
	}
}

func TestParseState(t *testing.T) {
	st := ParseState(sample())
	if !st.ZFS || !st.DevicesKnown || st.Truncated {
		t.Fatalf("flags: %+v", st)
	}
	if len(st.Pools) != 1 {
		t.Fatalf("pools: %+v", st.Pools)
	}
	p := st.Pools[0]
	if p.Name != "tank" || p.Layout != "mirror" || p.Scrubbing || !p.Autotrim || p.Autoexpand || *p.Frag != 3 || p.Cap != 25 {
		t.Fatalf("pool: %+v", p)
	}
	classes := map[string]string{}
	for _, d := range p.Devices {
		classes[d.Path] = d.Class + "/" + d.Parent + "/" + d.State
	}
	want := map[string]string{
		"/dev/disk/by-id/ata-WDC_A-part1": "data/mirror-0/ONLINE",
		"/dev/disk/by-id/ata-WDC_B-part1": "data/mirror-0/FAULTED",
		"/dev/disk/by-id/nvme-SLOG-part1": "log//ONLINE",
		"/dev/disk/by-id/nvme-L2-part2":   "cache//ONLINE",
	}
	for k, v := range want {
		if classes[k] != v {
			t.Errorf("%s: got %q want %q", k, classes[k], v)
		}
	}
	if len(st.Datasets) != 2 || st.Datasets[1].Recordsize != "1M" || st.Datasets[0].Recordsize != "128K" {
		t.Fatalf("datasets: %+v", st.Datasets)
	}
	if len(st.Snapshots) != 1 || st.ARC.CMax != 16000 || st.ARC.Configured != nil || st.MemTotal != 34359738368 {
		t.Fatalf("snap/arc: %+v %+v", st.Snapshots, st.ARC)
	}
	if !st.member("/dev/disk/by-id/ata-WDC_A") || st.member("/dev/disk/by-id/ata-NEW") {
		t.Fatal("member")
	}
	if none := ParseState([]string{"CFZO none"}); none.ZFS {
		t.Fatal("no zfs")
	}
}

func TestMakeEveryAction(t *testing.T) {
	st := ParseState(sample())
	cases := []struct {
		action string
		p      Params
		cmd    string
		warn   []string
	}{
		{ScrubStart, Params{Pool: "tank"}, "zpool scrub tank", nil},
		{ScrubStop, Params{Pool: "tank"}, "zpool scrub -s tank", nil},
		{SnapshotCreate, Params{Dataset: "tank/media", Name: "before-move", Recursive: true}, "zfs snapshot -r tank/media@before-move", nil},
		{SnapshotDestroy, Params{Snapshot: "tank/media@auto-1"}, "zfs destroy tank/media@auto-1", []string{"snapshot_gone"}},
		{PoolAdd, Params{Pool: "tank", Layout: "mirror", Devices: []string{"/dev/disk/by-id/ata-NEW1", "/dev/disk/by-id/ata-NEW2"}},
			"zpool add tank mirror /dev/disk/by-id/ata-NEW1 /dev/disk/by-id/ata-NEW2", []string{"add_permanent"}},
		{PoolAdd, Params{Pool: "tank", Devices: []string{"/dev/sdx"}}, "zpool add tank /dev/sdx", []string{"add_permanent", "no_redundancy", "layout_differs"}},
		{PoolAttach, Params{Pool: "tank", Device: "/dev/disk/by-id/ata-WDC_A-part1", NewDevice: "/dev/disk/by-id/ata-NEW3"},
			"zpool attach tank /dev/disk/by-id/ata-WDC_A-part1 /dev/disk/by-id/ata-NEW3", []string{"resilver"}},
		{PoolReplace, Params{Pool: "tank", Device: "/dev/disk/by-id/ata-WDC_B-part1", NewDevice: "/dev/disk/by-id/ata-NEW3"},
			"zpool replace tank /dev/disk/by-id/ata-WDC_B-part1 /dev/disk/by-id/ata-NEW3", []string{"resilver"}},
		{PoolExpand, Params{Pool: "tank", Device: "/dev/disk/by-id/ata-WDC_A-part1"}, "zpool online -e tank /dev/disk/by-id/ata-WDC_A-part1", nil},
		{PoolAddLog, Params{Pool: "tank", Devices: []string{"/dev/nvme1n1p1", "/dev/nvme2n1p1"}}, "zpool add tank log mirror /dev/nvme1n1p1 /dev/nvme2n1p1", nil},
		{PoolAddCache, Params{Pool: "tank", Devices: []string{"/dev/nvme1n1"}}, "zpool add tank cache /dev/nvme1n1", nil},
		{PoolAddSpecial, Params{Pool: "tank", Devices: []string{"/dev/nvme1n1", "/dev/nvme2n1"}}, "zpool add tank special mirror /dev/nvme1n1 /dev/nvme2n1", []string{"special_permanent"}},
		{PoolRemove, Params{Pool: "tank", Device: "/dev/disk/by-id/nvme-SLOG-part1"}, "zpool remove tank /dev/disk/by-id/nvme-SLOG-part1", nil},
		{PoolSet, Params{Pool: "tank", Prop: "autoexpand", Value: "on"}, "zpool set autoexpand=on tank", nil},
		{DatasetCreate, Params{Dataset: "tank/media/films", Props: map[string]string{"recordsize": "1M", "compression": "zstd"}},
			"zfs create -o compression=zstd -o recordsize=1M tank/media/films", nil},
		{DatasetSet, Params{Dataset: "tank/media", Props: map[string]string{"sync": "disabled"}}, "zfs set sync=disabled tank/media", []string{"sync_disabled"}},
	}
	for _, c := range cases {
		plan, err := Make(&st, c.action, c.p)
		if err != nil {
			t.Errorf("%s: %v", c.action, err)
			continue
		}
		if plan.Command != c.cmd {
			t.Errorf("%s: command %q want %q", c.action, plan.Command, c.cmd)
		}
		if !strings.Contains(plan.Script, c.cmd+"\n") || !strings.HasPrefix(plan.Script, "set -eu\n") {
			t.Errorf("%s: script %q", c.action, plan.Script)
		}
		w := c.warn
		if w == nil {
			w = []string{}
		}
		if !slices.Equal(plan.Warnings, w) {
			t.Errorf("%s: warnings %v want %v", c.action, plan.Warnings, w)
		}
		for _, d := range plan.Devices {
			if !strings.Contains(plan.Script, "need_empty "+d+"\n") {
				t.Errorf("%s: no empty check for %s", c.action, d)
			}
		}
	}
	arc, err := Make(&st, ArcMax, Params{Bytes: 8 << 30})
	if err != nil || !strings.Contains(arc.Script, "echo 8589934592 > \"$p\"") || !slices.Equal(arc.Warnings, []string{}) {
		t.Fatalf("arc: %v %+v", err, arc)
	}
}

func TestMakeRefuses(t *testing.T) {
	st := ParseState(sample())
	cases := []struct {
		action string
		p      Params
		code   string
	}{
		{"zpool destroy", Params{Pool: "tank"}, "action"},
		{ScrubStart, Params{Pool: "nope"}, "pool"},
		{ScrubStart, Params{Pool: "tank; rm -rf /"}, "pool"},
		{SnapshotCreate, Params{Dataset: "tank/media", Name: "a b"}, "snapshot_name"},
		{SnapshotCreate, Params{Dataset: "tank/media", Name: "auto-1"}, "snapshot_exists"},
		{SnapshotDestroy, Params{Snapshot: "tank/media"}, "snapshot"},
		{SnapshotDestroy, Params{Snapshot: "tank/media@nope"}, "snapshot"},
		{PoolAdd, Params{Pool: "tank", Layout: "raidz", Devices: []string{"/dev/sdx", "/dev/sdy"}}, "layout_disks"},
		{PoolAdd, Params{Pool: "tank", Layout: "raid5", Devices: []string{"/dev/sdx"}}, "layout"},
		{PoolAdd, Params{Pool: "tank", Layout: "mirror", Devices: []string{"/dev/sdx", "/dev/sdx"}}, "devices"},
		{PoolAdd, Params{Pool: "tank", Layout: "mirror", Devices: []string{"/dev/sdx", "/dev/sdx1"}}, "device"},
		{PoolAdd, Params{Pool: "tank", Layout: "mirror", Devices: []string{"/dev/disk/by-id/ata-WDC_A", "/dev/sdy"}}, "device_in_pool"},
		{PoolAdd, Params{Pool: "tank", Devices: []string{"/dev/sdx $(reboot)"}}, "device"},
		{PoolAdd, Params{Pool: "tank", Devices: []string{"/dev/disk/by-id/../../sda"}}, "device"},
		{PoolAttach, Params{Pool: "tank", Device: "/dev/disk/by-id/nvme-SLOG-part1", NewDevice: "/dev/sdx"}, "attach"},
		{PoolReplace, Params{Pool: "tank", Device: "/dev/sdq", NewDevice: "/dev/sdx"}, "device"},
		{PoolRemove, Params{Pool: "tank", Device: "/dev/disk/by-id/ata-WDC_A-part1"}, "remove"},
		{PoolAddSpecial, Params{Pool: "tank", Devices: []string{"/dev/nvme1n1"}}, "layout_disks"},
		{PoolAddLog, Params{Pool: "tank", Devices: []string{"/dev/sdx", "/dev/sdy", "/dev/sdz"}}, "layout_disks"},
		{PoolSet, Params{Pool: "tank", Prop: "readonly", Value: "on"}, "prop"},
		{DatasetCreate, Params{Dataset: "tank"}, "dataset"},
		{DatasetCreate, Params{Dataset: "tank/nope/x"}, "dataset_parent"},
		{DatasetCreate, Params{Dataset: "tank/media"}, "dataset_exists"},
		{DatasetCreate, Params{Dataset: "tank/x", Props: map[string]string{"exec": "off"}}, "prop"},
		{DatasetCreate, Params{Dataset: "tank/x", Props: map[string]string{"mountpoint": "/a b"}}, "value"},
		{DatasetSet, Params{Dataset: "tank/media", Props: map[string]string{"casesensitivity": "mixed"}}, "prop"},
		{DatasetSet, Params{Dataset: "tank/media"}, "props"},
		{ArcMax, Params{Bytes: 1 << 20}, "arc_max"},
		{ArcMax, Params{Bytes: 64 << 30}, "arc_max"},
	}
	for _, c := range cases {
		_, err := Make(&st, c.action, c.p)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Code != c.code {
			t.Errorf("%s %+v: got %v, want code %s", c.action, c.p, err, c.code)
		}
	}
	// Without zpool status -j the members are unknown
	old := ParseState([]string{sample()[0], sample()[2]})
	if _, err := Make(&old, PoolExpand, Params{Pool: "tank", Device: "/dev/sda1"}); err == nil || err.(*FieldError).Code != "zfs_version" {
		t.Fatalf("old zfs: %v", err)
	}
	// A running scrub
	st.Pools[0].Scrubbing = true
	if _, err := Make(&st, ScrubStart, Params{Pool: "tank"}); err == nil {
		t.Fatal("scrub twice")
	}
}

type fakeRunner struct {
	scripts []string
	fail    bool
}

func (f *fakeRunner) DoWith(_ context.Context, log noderun.Log, _ noderun.StepState, _ uuid.UUID, spec protocol.RunSpec) (protocol.RunStatus, error) {
	f.scripts = append(f.scripts, spec.Script)
	if spec.Script == StateScript {
		for _, l := range sample() {
			log.Logf("%s", l)
		}
		return protocol.RunStatus{State: protocol.RunOK}, nil
	}
	log.Logf("ran")
	if f.fail {
		exit := 1
		return protocol.RunStatus{State: protocol.RunFailed, Exit: &exit}, nil
	}
	return protocol.RunStatus{State: protocol.RunOK}, nil
}

type fakeHosts struct{ hosts []pvehost.Host }

func (f fakeHosts) Hosts(context.Context) ([]pvehost.Host, []pvehost.Missing, error) {
	return f.hosts, nil, nil
}

func TestServiceDo(t *testing.T) {
	r := &fakeRunner{}
	hosts := fakeHosts{[]pvehost.Host{
		{NodeID: uuid.New(), PVENode: "pve1", Protocol: protocol.PVESince, Online: true, Supported: true},
		{NodeID: uuid.New(), PVENode: "pve2", Protocol: protocol.PVESince, Online: false, Supported: true},
	}}
	s := NewService(nil, nil, r, hosts)
	ctx := context.Background()

	list, err := s.List(ctx)
	if err != nil || len(list) != 2 || list[0].Problem != "" || list[1].Problem == "" {
		t.Fatalf("list: %v %+v", err, list)
	}
	if _, err := s.State(ctx, "nope"); !errors.Is(err, ErrNoHost) {
		t.Fatalf("unknown host: %v", err)
	}
	var he *HostError
	if _, err := s.State(ctx, "pve2"); !errors.As(err, &he) {
		t.Fatalf("offline host: %v", err)
	}

	res, err := s.Do(ctx, "media", "pve1", ScrubStart, Params{Pool: "tank"}, true)
	if err != nil || !res.DryRun || res.Plan.Command != "zpool scrub tank" || len(r.scripts) != 1 {
		t.Fatalf("dry run: %v %+v %d", err, res, len(r.scripts))
	}
	res, err = s.Do(ctx, "media", "pve1", ScrubStart, Params{Pool: "tank"}, false)
	if err != nil || res.DryRun || len(r.scripts) != 3 || !strings.Contains(r.scripts[2], "zpool scrub tank") {
		t.Fatalf("run: %v %+v %d", err, res, len(r.scripts))
	}
	r.fail = true
	_, err = s.Do(ctx, "media", "pve1", ScrubStop, Params{Pool: "tank"}, false)
	var re *RunError
	if !errors.As(err, &re) || len(re.Output) == 0 {
		t.Fatalf("failed run: %v", err)
	}
	// A refused action never runs
	n := len(r.scripts)
	if _, err := s.Do(ctx, "media", "pve1", "rm", Params{}, false); err == nil || len(r.scripts) != n+1 {
		t.Fatalf("refused: %v", err)
	}
}
