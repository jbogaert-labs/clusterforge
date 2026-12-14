package pvehost

import (
	"context"
	"log/slog"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestParseSmart(t *testing.T) {
	lines := []string{
		smartPrefix + `/dev/nvme0` + "\t" + `{"device":{"type":"nvme"},"model_name":"Samsung SSD 980","serial_number":"S1","nvme_total_capacity":1000204886016,"smart_status":{"passed":true},"nvme_smart_health_information_log":{"percentage_used":7}}`,
		smartPrefix + `/dev/sda` + "\t" + `{"device":{"type":"sat"},"model_name":"Crucial MX500","serial_number":"C1","user_capacity":{"bytes":500107862016},"rotation_rate":0,"smart_status":{"passed":true},"ata_smart_attributes":{"table":[{"id":5,"value":100},{"id":202,"value":88}]}}`,
		smartPrefix + `/dev/sdb` + "\t" + `{"device":{"type":"sat"},"model_name":"WD Red","serial_number":"W1","user_capacity":{"bytes":4000787030016},"rotation_rate":5400,"smart_status":{"passed":false},"ata_smart_attributes":{"table":[{"id":177,"value":50}]}}`,
		smartPrefix + `/dev/sdc` + "\t" + `{"device":{"type":"scsi"}}`, // geen echte schijf
		smartPrefix + `/dev/sdd` + "\t" + `kapot`,
		smartPrefix + `/dev/sde` + "\t",
	}
	disks, ok := parseSmart(lines)
	if !ok || len(disks) != 3 {
		t.Fatalf("schijven: %v %+v", ok, disks)
	}
	n, s, h := disks[0], disks[1], disks[2]
	if n.Type != "nvme" || n.Health != "PASSED" || n.Used == nil || *n.Used != 7 || n.Size != 1000204886016 {
		t.Fatalf("nvme: %+v", n)
	}
	if s.Type != "ssd" || s.Used == nil || *s.Used != 12 || s.Serial != "C1" {
		t.Fatalf("ssd: %+v", s)
	}
	// Een HDD heeft geen slijtage, ook niet als 177 bestaat; SMART-fout.
	if h.Type != "hdd" || h.Used != nil || h.Health != "FAILED" || DiskHealthy(h.Health) {
		t.Fatalf("hdd: %+v", h)
	}
	if _, ok := parseSmart([]string{smartPrefix + "none"}); ok {
		t.Fatal("zonder smartctl: ok moet false zijn")
	}
	var c smartCapture
	c.Logf("%s", "uitleg\n"+smartPrefix+"/dev/sda\t{}\nnog iets")
	if len(c.lines) != 1 {
		t.Fatalf("capture: %+v", c.lines)
	}
}

// TestSmartNodes: alleen gewone nodes die online zijn; geen Proxmox-hosts,
// containers, VM's of afgebouwde nodes.
func TestSmartNodes(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	q := store.New(pool)
	log := slog.New(slog.DiscardHandler)
	s := &Service{pool: pool, q: q, ev: events.NewWriter(q, log), log: log}
	add := func(host, facts, lifecycle, beat string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `WITH n AS (INSERT INTO nodes (hostname, lifecycle) VALUES ($1, $3::node_lifecycle) RETURNING id),
			f AS (INSERT INTO node_facts (node_id, hash, facts, collected_at) SELECT id, 'x', $2::jsonb, now() FROM n),
			a AS (INSERT INTO agents (id, node_id, nkey_public) SELECT gen_random_uuid(), id, 'U' || $1 FROM n)
			INSERT INTO node_status (node_id, heartbeat_at) SELECT id, now() - $4::interval FROM n`, host, facts, lifecycle, beat); err != nil {
			t.Fatal(err)
		}
	}
	add("db1", `{"virtualization":"none"}`, "active", "10 seconds")
	add("docker1", `{}`, "maintenance", "10 seconds")
	add("pve", `{"virtualization":"none","proxmox":{"node":"pve"}}`, "active", "10 seconds")
	add("ct1", `{"virtualization":"lxc"}`, "active", "10 seconds")
	add("vm1", `{"virtualization":"kvm"}`, "active", "10 seconds")
	add("weg", `{"virtualization":"none"}`, "decommissioned", "10 seconds")
	add("stil", `{"virtualization":"none"}`, "active", "2 hours")
	nodes, err := s.smartNodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, n := range nodes {
		names = append(names, n.Hostname)
	}
	if len(names) != 2 || names[0] != "db1" || names[1] != "docker1" {
		t.Fatalf("nodes: %v", names)
	}
}
