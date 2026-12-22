package monitor

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// An item without a measurement does not apply when the agent measures the
// node but the thing itself is not there; when it should be there, or the
// node sends nothing at all, it stays an error.
func TestNotApplicable(t *testing.T) {
	node, silent := uuid.New(), uuid.New()
	has := []string{"node_load1)", `node_filesystem_size_bytes{mountpoint="/"})`, `node_filesystem_size_bytes{mountpoint="/boot/efi"})`, "node_db_up{})", `node_db_up{engine="postgresql"})`}
	swap := "0"
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, res := r.URL.Query().Get("query"), ""
		for _, h := range has {
			if q == "max by (node_id) ("+h {
				res = fmt.Sprintf(`{"metric":{"node_id":%q},"value":[0,"1"]}`, node)
			}
		}
		if q == "max by (node_id) (node_memory_SwapTotal_bytes)" {
			res = fmt.Sprintf(`{"metric":{"node_id":%q},"value":[0,%q]}`, node, swap)
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[%s]}}`, res)
	}))
	defer vm.Close()
	s := NewService(nil, nil, nil)
	s.SetMetrics(metrics.NewClient(vm.URL))
	facts := &protocol.Facts{
		Filesystems: []protocol.Filesystem{{Mount: "/", Type: "ext4", SizeBytes: 1}, {Mount: "/boot/efi", Type: "vfat", SizeBytes: 1}, {Mount: "/data", Type: "ext4", SizeBytes: 1}},
		Interfaces:  []protocol.Interface{{Name: "eth0"}, {Name: "fwbr101i0", Kind: "bridge"}},
	}
	for _, c := range []struct {
		node uuid.UUID
		key  string
		na   bool
	}{
		{node, "vfs.fs.inode[/boot/efi,pfree]", true},
		{node, "vfs.fs.inode[/gone,pfree]", true},
		{node, "vfs.fs.inode[/data,pfree]", false}, // not measured at all
		{node, "vfs.fs.size[/gone,pused]", true},
		{node, "vfs.fs.size[/data,pused]", false}, // a mount that does not answer
		{node, "vfs.fs.full.days[/gone]", true},
		{node, "net.if.in[eth1]", true},
		{node, "net.if.in[fwbr101i0,errors]", true},
		{node, "net.if.out[eth0]", false},
		{node, "system.swap.size[,pfree]", true},
		{node, "sensor.temp.max", true},
		{node, "cf.docker.containers", true},
		{node, "cf.db.galera.synced", true},
		{node, "cf.db.replication.lag", false}, // a replica should have a lag
		{node, "cf.db.timeline", false},        // PostgreSQL should have a timeline
		{node, "system.cpu.util", false},
		{node, "vfs.fs.size[/,nope]", false},
		{silent, "vfs.fs.size[/gone,pused]", false},
		{silent, "sensor.temp.max", false},
	} {
		r := s.newBuiltinRun(context.Background(), time.Now())
		r.factsCache = map[uuid.UUID]*protocol.Facts{node: facts, silent: facts}
		_, err := r.value(&engHost{nodeID: &c.node}, c.key)
		if err == nil || (naReason(err) != "") != c.na {
			t.Errorf("%s: %v, want not applicable %v", c.key, err, c.na)
		}
	}
	swap = "1024"
	r := s.newBuiltinRun(context.Background(), time.Now())
	if _, err := r.value(&engHost{nodeID: &node}, "system.swap.size[,pfree]"); err == nil || naReason(err) != "" {
		t.Errorf("swap without a measurement: %v", err)
	}
}

// Inside a container its own interface is a veth and counts; on a host the
// ports of guests do not.
func TestInterfaceDiscovery(t *testing.T) {
	ifs := []protocol.Interface{{Name: "lo"}, {Name: "eth0", Kind: "veth"}, {Name: "veth12ab", Kind: "veth"}, {Name: "fwbr101i0", Kind: "bridge"}, {Name: "vmbr0", Kind: "bridge"}}
	names := func(virt string) string {
		id := uuid.New()
		r := &builtinRun{s: &Service{}, now: time.Now(), factsCache: map[uuid.UUID]*protocol.Facts{id: {Virtualization: virt, Interfaces: ifs}}}
		v, err := r.value(&engHost{nodeID: &id}, "net.if.discovery")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := names("lxc"); !strings.Contains(v, `"eth0"`) || strings.Contains(v, "veth12ab") || strings.Contains(v, "fwbr") {
		t.Errorf("container: %s", v)
	}
	if v := names("none"); strings.Contains(v, `"eth0"`) || strings.Contains(v, "fwbr") || !strings.Contains(v, "vmbr0") {
		t.Errorf("host: %s", v)
	}
}

// An item that does not apply is kept without value or error, and an error
// or value afterwards clears it.
func TestRecordNotApplicable(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	var host uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO mon_hosts (kind, name) VALUES ('device', 'na-01') RETURNING id`).Scan(&host); err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, nil, nil)
	get := func() ItemValue {
		t.Helper()
		vals, err := s.LatestValues(ctx, host)
		if err != nil || len(vals) != 1 {
			t.Fatalf("values: %+v, %v", vals, err)
		}
		return vals[0]
	}
	s.Record(ctx, host, "k", time.Now(), "5", "")
	s.recordNA(ctx, host, "k", time.Now(), "no sensors")
	if v := get(); v.Value != "" || v.Error != "" || v.NotApplicable != "no sensors" {
		t.Errorf("not applicable: %+v", v)
	}
	if n, err := s.freshItems(ctx); err != nil || n[host] != 0 {
		t.Errorf("fresh items: %v, %v", n, err)
	}
	s.Record(ctx, host, "k", time.Now(), "", "broken")
	if v := get(); v.Error != "broken" || v.NotApplicable != "" {
		t.Errorf("error after it: %+v", v)
	}
}

// An hourly item without a measurement is read again after a minute; one
// that is due earlier keeps its time.
func TestRetrySoon(t *testing.T) {
	s := NewService(nil, nil, nil)
	now := time.Now()
	hourly, often := itemRef{uuid.New(), "a"}, itemRef{uuid.New(), "b"}
	s.eng.due[hourly], s.eng.due[often] = now.Add(time.Hour), now.Add(30*time.Second)
	s.retrySoon(hourly, now)
	s.retrySoon(often, now)
	if !s.eng.due[hourly].Equal(now.Add(time.Minute)) || !s.eng.due[often].Equal(now.Add(30*time.Second)) {
		t.Errorf("due: %v, %v", s.eng.due[hourly].Sub(now), s.eng.due[often].Sub(now))
	}
}
