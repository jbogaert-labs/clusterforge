package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const gib = 1 << 30

// poolNode is a node with ZFS and LVM whose commands are answered from
// memory. It counts the commands, so a test sees what one request costs.
type poolNode struct {
	t    *testing.T
	root string
	now  time.Time
	// mu guards calls: the pools are read at the same time.
	mu    sync.Mutex
	calls []string
	// answers per command line; a missing one fails the test.
	out map[string]string
	err map[string]error
}

func newPoolNode(t *testing.T) *poolNode {
	t.Helper()
	n := &poolNode{t: t, root: t.TempDir(), now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), out: map[string]string{}, err: map[string]error{}}
	if err := os.MkdirAll(filepath.Join(n.root, "sys/module/zfs"), 0o755); err != nil {
		t.Fatal(err)
	}
	return n
}

func (n *poolNode) reader() *itemReader {
	return &itemReader{root: n.root, now: func() time.Time { return n.now }, exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
		line := name + " " + strings.Join(args, " ")
		n.mu.Lock()
		n.calls = append(n.calls, line)
		n.mu.Unlock()
		// The longest prefix that fits answers, so one pool can answer
		// differently from the others.
		best, found := "", false
		fits := func(prefix string) {
			if strings.HasPrefix(line, prefix) && (!found || len(prefix) > len(best)) {
				best, found = prefix, true
			}
		}
		for prefix := range n.out {
			fits(prefix)
		}
		for prefix := range n.err {
			fits(prefix)
		}
		if !found {
			n.t.Errorf("unexpected command %q", line)
			return nil, errors.New("unexpected")
		}
		if out, ok := n.out[best]; ok {
			return []byte(out), n.err[best]
		}
		return nil, n.err[best]
	}}
}

// lvsReport writes the answer of lvs as its JSON report, with the text
// values older versions give.
func lvsReport(rows ...[9]string) string {
	keys := []string{"vg_name", "lv_name", "lv_attr", "lv_size", "data_percent", "metadata_percent", "pool_lv", "origin", "lv_time"}
	var lvs []map[string]string
	for _, r := range rows {
		m := map[string]string{}
		for i, k := range keys {
			m[k] = r[i]
		}
		lvs = append(lvs, m)
	}
	b, _ := json.Marshal(map[string]any{"report": []any{map[string]any{"lv": lvs}}})
	return string(b)
}

func TestItemPool(t *testing.T) {
	n := newPoolNode(t)
	size := func(g float64) string { return strings.TrimSuffix(strings.TrimSuffix(jsonNumber(g*gib), ".0"), ".") }
	n.out["zpool list"] = "rpool\tONLINE\ntank\tDEGRADED\n"
	// The root dataset: used and available. tank is 96 % full.
	n.out["zfs list -H -p -d 0"] = "rpool\t" + size(40) + "\t" + size(60) + "\ntank\t" + size(960) + "\t" + size(40) + "\n"
	n.out["zfs list -H -p -r -t filesystem,volume"] = strings.Join([]string{
		// name, usedbydataset, usedbysnapshots, usedbyrefreservation
		"tank\t" + size(1) + "\t0\t0",
		"tank/data\t" + size(0.5) + "\t0\t0",
		"tank/data/vm-101-disk-0\t" + size(200) + "\t" + size(300) + "\t0",
		"tank/data/subvol-105-disk-0\t" + size(90) + "\t" + size(120) + "\t0",
		"tank/data/vm-102-disk-0\t" + size(50) + "\t" + size(4) + "\t" + size(26),
		"tank/data/vm-103-disk-0\t" + size(70) + "\t" + size(2) + "\t0",
		"tank/backup\t" + size(96.5) + "\t0\t0",
		"",
	}, "\n")
	day := func(d int) string { return jsonNumber(float64(n.now.Add(-time.Duration(d) * 24 * time.Hour).Unix())) }
	n.out["zfs list -H -p -r -t snapshot"] = strings.Join([]string{
		"tank/data/vm-101-disk-0@before-upgrade\t" + day(83),
		"tank/data/vm-101-disk-0@auto-1\t" + day(2),
		"tank/data/vm-101-disk-0@auto-2\t" + day(1),
		"tank/data/subvol-105-disk-0@vzdump\t" + day(12),
		"tank/data/vm-102-disk-0@a\t" + day(400),
		"tank/data/vm-103-disk-0@a\t" + day(5),
		"",
	}, "\n")
	n.out["lvs"] = "  WARNING: something about a device\n" + lvsReport(
		[9]string{"pve", "root", "-wi-ao----", size(96), "", "", "", "", "2025-01-05 10:00:00 +0100"},
		[9]string{"pve", "data", "twi-aotz--", size(800), "45.50", "12.25", "", "", "2025-01-05 10:00:00 +0100"},
		[9]string{"pve", "vm-201-disk-0", "Vwi-aotz--", size(500), "60.00", "", "data", "", "2025-06-01 10:00:00 +0200"},
		[9]string{"pve", "vm-202-disk-0", "Vwi-aotz--", size(100), "40.00", "", "data", "", "2025-06-01 10:00:00 +0200"},
		[9]string{"pve", "base-900-disk-0", "Vri---tz-k", size(32), "25.00", "", "data", "", "2025-06-01 10:00:00 +0200"},
		// A linked clone has an origin and is a disk in use.
		[9]string{"pve", "vm-203-disk-0", "Vwi-aotz--", size(32), "30.00", "", "data", "base-900-disk-0", "2025-06-02 10:00:00 +0200"},
		[9]string{"pve", "snap_vm-201-disk-0_before", "Vri---tz-k", size(500), "55.00", "", "data", "vm-201-disk-0", "2026-01-30 12:00:00 +0000"},
		[9]string{"pve", "snap_vm-202-disk-0_before", "Vri---tz-k", size(100), "40.00", "", "data", "vm-202-disk-0", "2026-02-27 12:00:00 +0000"},
		// A thin volume of another pool.
		[9]string{"fast", "pool", "twi-aotz--", size(100), "5.00", "1.00", "", "", "2025-01-05 10:00:00 +0100"},
		[9]string{"fast", "scratch", "Vwi-aotz--", size(50), "10.00", "", "pool", "", "2025-06-01 10:00:00 +0200"},
	)

	r := n.reader()
	want := map[string]string{
		"cf.pool.discovery":           `[{"{#POOLTYPE}":"lvmthin","{#POOL}":"fast/pool"},{"{#POOLTYPE}":"lvmthin","{#POOL}":"pve/data"},{"{#POOLTYPE}":"zfs","{#POOL}":"rpool"},{"{#POOLTYPE}":"zfs","{#POOL}":"tank"}]`,
		"cf.pool[rpool,pused]":        "40.00",
		"cf.pool[tank,pused]":         "96.00",
		"cf.pool[tank]":               "96.00",
		"cf.pool[tank,size]":          size(1000),
		"cf.pool[tank,free]":          size(40),
		"cf.pool[tank,health]":        "DEGRADED",
		"cf.pool[rpool,health]":       "ONLINE",
		"cf.pool[tank,snapshots]":     size(426),
		"cf.pool[tank,detail]":        "top: data/vm-101-disk-0 500 GiB, data/subvol-105-disk-0 210 GiB, backup 96.5 GiB; snapshots: 426 GiB (data/vm-101-disk-0 300 GiB 3× 83d, data/subvol-105-disk-0 120 GiB 1× 12d, data/vm-102-disk-0 4 GiB 1× 400d, +1)",
		"cf.pool[pve/data,pused]":     "45.50",
		"cf.pool[pve/data,meta]":      "12.25",
		"cf.pool[pve/data,size]":      size(800),
		"cf.pool[pve/data,free]":      size(436),
		"cf.pool[pve/data,detail]":    "top: vm-201-disk-0 300 GiB, vm-202-disk-0 40 GiB, vm-203-disk-0 9.6 GiB; snapshots: 2× 30d",
		"cf.pool[fast/pool,detail]":   "top: scratch 5 GiB",
		"cf.pool[fast/pool,pused]":    "5.00",
		"cf.pool[rpool,meta]":         "",
		"cf.pool[pve/data,health]":    "",
		"cf.pool[pve/data,snapshots]": "",
	}
	for key, w := range want {
		v := readItem(r, key)
		if w == "" {
			if !v.NotApplicable {
				t.Errorf("%s: %+v, want it not to apply", key, v)
			}
			continue
		}
		if v.Value != w || v.Error != "" {
			t.Errorf("%s = %q (%s), want %q", key, v.Value, v.Error, w)
		}
	}
	// One request reads the pools once, whatever it asks: the list of
	// zpool, the space of each of the two ZFS pools, and lvs. The
	// datasets of a pool are read once too.
	count := map[string]int{}
	for _, c := range n.calls {
		for _, prefix := range []string{"zpool list", "zfs list -H -p -d 0", "lvs", "zfs list -H -p -r -t filesystem,volume"} {
			if strings.HasPrefix(c, prefix) {
				count[prefix]++
			}
		}
	}
	if count["zpool list"] != 1 || count["zfs list -H -p -d 0"] != 2 || count["lvs"] != 1 || count["zfs list -H -p -r -t filesystem,volume"] != 1 {
		t.Errorf("what one request ran: %v", n.calls)
	}

	// A pool that is not there, a key without a pool, and a name that
	// would be read as an option.
	for _, key := range []string{"cf.pool[nope,pused]", "cf.pool", "cf.pool[tank,colour]", "cf.pool[-rf,detail]"} {
		if v := readItem(n.reader(), key); v.Error == "" || v.NotApplicable {
			t.Errorf("%s: %+v, want an error", key, v)
		}
	}
	for _, c := range n.calls {
		if strings.Contains(c, "-rf") {
			t.Errorf("a name from the key reached a command: %q", c)
		}
	}
}

// jsonNumber writes a whole number without an exponent.
func jsonNumber(f float64) string {
	b, _ := json.Marshal(int64(f))
	return string(b)
}

// What a node has decides what is asked: nothing in a container, no ZFS
// without the module, no LVM without its tools.
func TestItemPoolWhere(t *testing.T) {
	// Without the ZFS module only lvs is asked; a node without LVM has no
	// pools at all.
	n := newPoolNode(t)
	if err := os.Remove(filepath.Join(n.root, "sys/module/zfs")); err != nil {
		t.Fatal(err)
	}
	n.err["lvs"] = &exec.Error{Name: "lvs", Err: exec.ErrNotFound}
	if v := readItem(n.reader(), "cf.pool.discovery"); v.Value != "[]" || v.Error != "" {
		t.Errorf("no ZFS, no LVM: %+v", v)
	}
	if len(n.calls) != 1 || !strings.HasPrefix(n.calls[0], "lvs") {
		t.Errorf("commands: %v", n.calls)
	}
	// LVM without a thin pool.
	n = newPoolNode(t)
	n.out["zpool list"] = "no pools available\n"
	n.out["lvs"] = lvsReport([9]string{"vg0", "root", "-wi-ao----", "1000", "", "", "", "", ""})
	if v := readItem(n.reader(), "cf.pool.discovery"); v.Value != "[]" || v.Error != "" {
		t.Errorf("no pools: %+v", v)
	}
	// The module is loaded and zpool is not installed.
	n = newPoolNode(t)
	n.err["zpool list"] = &exec.Error{Name: "zpool", Err: exec.ErrNotFound}
	n.out["lvs"] = lvsReport()
	if v := readItem(n.reader(), "cf.pool.discovery"); v.Value != "[]" || v.Error != "" {
		t.Errorf("no zpool: %+v", v)
	}
	// In a container the pools of the host are not this node's.
	n = newPoolNode(t)
	if err := os.MkdirAll(filepath.Join(n.root, "run/systemd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(n.root, "run/systemd/container"), []byte("lxc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := readItem(n.reader(), "cf.pool.discovery"); v.Value != "[]" || v.Error != "" {
		t.Errorf("container: %+v", v)
	}
	if v := readItem(n.reader(), "cf.pool[rpool,pused]"); !v.NotApplicable {
		t.Errorf("a pool in a container: %+v", v)
	}
	if len(n.calls) != 0 {
		t.Errorf("a container ran %v", n.calls)
	}
}

// One kind of pool that cannot be read does not take the other kind with
// it: the discovery lists what it could read, and those pools keep their
// values. Only when nothing could be read is the discovery an error.
func TestItemPoolFailure(t *testing.T) {
	n := newPoolNode(t)
	n.out["zpool list"] = "internal error: failed to initialize ZFS library\n"
	n.err["zpool list"] = errors.New("exit status 1")
	n.out["lvs"] = lvsReport([9]string{"pve", "data", "twi-aotz--", "1000", "50.00", "3.00", "", "", ""})
	r := n.reader()
	if v := readItem(r, "cf.pool.discovery"); v.Value != `[{"{#POOLTYPE}":"lvmthin","{#POOL}":"pve/data"}]` || v.Error != "" {
		t.Errorf("discovery with a failing zpool: %+v", v)
	}
	if v := readItem(r, "cf.pool[pve/data,pused]"); v.Value != "50.00" || v.Error != "" {
		t.Errorf("the thin pool next to a failing zpool: %+v", v)
	}
	if v := readItem(r, "cf.pool[tank,pused]"); !strings.Contains(v.Error, "failed to initialize") || v.NotApplicable {
		t.Errorf("the ZFS pool that cannot be read: %+v", v)
	}
	n = newPoolNode(t)
	n.out["zpool list"] = "internal error: failed to initialize ZFS library\n"
	n.err["zpool list"] = errors.New("exit status 1")
	n.out["lvs"] = "  /dev/sdb: read failed after 0 of 4096: Input/output error\n"
	n.err["lvs"] = errors.New("exit status 5")
	if v := readItem(n.reader(), "cf.pool.discovery"); !strings.Contains(v.Error, "failed to initialize") || !strings.Contains(v.Error, "Input/output error") {
		t.Errorf("discovery when nothing can be read: %+v", v)
	}

	// A pool that is suspended does not say how full it is. It keeps its
	// state, and the pool next to it keeps its numbers.
	n = newPoolNode(t)
	n.out["zpool list"] = "rpool\tONLINE\ntank\tSUSPENDED\n"
	n.out["zfs list -H -p -d 0 -o name,used,avail rpool"] = "rpool\t40\t60\n"
	n.out["zfs list -H -p -d 0 -o name,used,avail tank"] = "cannot open 'tank': pool I/O is currently suspended\n"
	n.err["zfs list -H -p -d 0 -o name,used,avail tank"] = errors.New("exit status 1")
	n.out["lvs"] = lvsReport()
	r = n.reader()
	if v := readItem(r, "cf.pool.discovery"); v.Value != `[{"{#POOLTYPE}":"zfs","{#POOL}":"rpool"},{"{#POOLTYPE}":"zfs","{#POOL}":"tank"}]` {
		t.Errorf("discovery with a suspended pool: %+v", v)
	}
	if v := readItem(r, "cf.pool[tank,health]"); v.Value != "SUSPENDED" {
		t.Errorf("health of a suspended pool: %+v", v)
	}
	for _, what := range []string{"pused", "size", "free"} {
		if v := readItem(r, "cf.pool[tank,"+what+"]"); v.Error == "" || !strings.Contains(v.Error, "SUSPENDED") || v.NotApplicable {
			t.Errorf("%s of a suspended pool: %+v", what, v)
		}
	}
	if v := readItem(r, "cf.pool[rpool,pused]"); v.Value != "40.00" || v.Error != "" {
		t.Errorf("the pool next to a suspended one: %+v", v)
	}

	// The detail still names the sizes when the snapshots cannot be listed.
	n = newPoolNode(t)
	n.out["zpool list"] = "tank\tONLINE\n"
	n.out["zfs list -H -p -d 0"] = "tank\t900\t100\n"
	n.out["zfs list -H -p -r -t filesystem,volume"] = "tank\t100\t0\t0\ntank/a\t" + jsonNumber(3*gib) + "\t" + jsonNumber(2*gib) + "\t0\n"
	n.err["zfs list -H -p -r -t snapshot"] = context.DeadlineExceeded
	n.out["lvs"] = lvsReport()
	if v := readItem(n.reader(), "cf.pool[tank,detail]"); v.Value != "top: a 5 GiB, tank 100 B; snapshots: 2 GiB (a 2 GiB)" {
		t.Errorf("detail without the snapshot list: %+v", v)
	}
}

// A zpool that hangs in the kernel does not hold up the request, and is
// not started a second time while the first call still waits.
func TestItemPoolHangs(t *testing.T) {
	old := poolQuick
	poolQuick = 50 * time.Millisecond
	defer func() { poolQuick = old }()
	n := newPoolNode(t)
	release := make(chan struct{})
	started := 0
	var mu sync.Mutex
	hang := func(_ context.Context, name string, _ ...string) ([]byte, error) {
		if name == "zpool" {
			mu.Lock()
			started++
			mu.Unlock()
			// Nothing stops it, not even the end of its time.
			<-release
			return nil, errors.New("killed")
		}
		return []byte(lvsReport([9]string{"pve", "data", "twi-aotz--", "1000", "50.00", "3.00", "", "", ""})), nil
	}
	read := func(key string) (string, string) {
		r := n.reader()
		r.exec = hang
		begin := time.Now()
		v := readItem(r, key)
		if d := time.Since(begin); d > 2*time.Second {
			t.Errorf("%s took %v", key, d)
		}
		return v.Value, v.Error
	}
	if _, e := read("cf.pool[tank,pused]"); !strings.Contains(e, "antwoordt niet") {
		t.Errorf("first request: %q", e)
	}
	// The next request does not start a second zpool, and the thin pool
	// is still listed and still has its value.
	if _, e := read("cf.pool[tank,pused]"); !strings.Contains(e, "hangt") {
		t.Errorf("second request: %q", e)
	}
	if v, e := read("cf.pool.discovery"); v != `[{"{#POOLTYPE}":"lvmthin","{#POOL}":"pve/data"}]` || e != "" {
		t.Errorf("discovery next to a hanging zpool: %q %q", v, e)
	}
	if v, e := read("cf.pool[pve/data,pused]"); v != "50.00" || e != "" {
		t.Errorf("the thin pool next to a hanging zpool: %q %q", v, e)
	}
	mu.Lock()
	if started != 1 {
		t.Errorf("zpool was started %d times", started)
	}
	mu.Unlock()
	// Once it lets go, the next request asks again.
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		poolCalls.Lock()
		busy := len(poolCalls.run)
		poolCalls.Unlock()
		if busy == 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, e := read("cf.pool[tank,pused]"); strings.Contains(e, "hangt") || !strings.Contains(e, "killed") {
		t.Errorf("after it let go: %q", e)
	}
	mu.Lock()
	if started != 2 {
		t.Errorf("zpool was started %d times in all", started)
	}
	mu.Unlock()
}

// Two requests that ask for the pools at the same moment share one run
// of each command: neither is told that the command hangs.
func TestItemPoolShared(t *testing.T) {
	n := newPoolNode(t)
	n.out["zfs list -H -p -d 0"] = "tank\t900\t100\n"
	n.out["lvs"] = lvsReport()
	var mu sync.Mutex
	started := 0
	both := make(chan struct{})
	slow := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name != "zpool" {
			return n.reader().exec(ctx, name, args...)
		}
		mu.Lock()
		started++
		mu.Unlock()
		// It answers once both requests are waiting for it.
		<-both
		return []byte("tank\tONLINE\n"), nil
	}
	var wg sync.WaitGroup
	values := make([]string, 2)
	for i := range values {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := n.reader()
			r.exec = slow
			v := readItem(r, "cf.pool[tank,pused]")
			values[i] = v.Value + v.Error
		}()
	}
	// Both wait for the one zpool that runs.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		waiting := 0
		poolCalls.Lock()
		for line, call := range poolCalls.run {
			if strings.HasPrefix(line, "zpool list") {
				waiting = call.waiting
			}
		}
		poolCalls.Unlock()
		if waiting == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(both)
	wg.Wait()
	for i, v := range values {
		if v != "90.00" {
			t.Errorf("request %d: %q", i, v)
		}
	}
	if started != 1 {
		t.Errorf("zpool ran %d times for two requests at the same moment", started)
	}
}

func TestPoolBytesAndAge(t *testing.T) {
	for n, want := range map[uint64]string{0: "0 B", 1023: "1023 B", 1536: "1.5 KiB", 80 * gib: "80 GiB", 812 * gib: "812 GiB", 1500 * gib: "1.5 TiB", 80*gib + gib/2: "80.5 GiB"} {
		if got := poolBytes(n); got != want {
			t.Errorf("poolBytes(%d) = %q, want %q", n, got, want)
		}
	}
	for d, want := range map[time.Duration]string{83 * 24 * time.Hour: "83d", 5 * time.Hour: "5h", 12 * time.Minute: "12m", -time.Minute: "0m"} {
		if got := age(d); got != want {
			t.Errorf("age(%v) = %q, want %q", d, got, want)
		}
	}
}
