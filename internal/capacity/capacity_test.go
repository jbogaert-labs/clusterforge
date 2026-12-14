package capacity

import (
	"context"
	"io"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestTrend(t *testing.T) {
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	var pts []Point
	for i := 0; i < 10; i++ {
		pts = append(pts, Point{Day: day.AddDate(0, 0, i), Used: int64(100 + 10*i), Size: 300})
	}
	per, left, ok := Trend(pts)
	if !ok || math.Abs(per-10) > 1e-9 || left == nil || math.Abs(*left-11) > 1e-9 {
		t.Fatalf("groei %v, vol over %v, ok %v", per, left, ok)
	}
	// Krimpt: geen datum.
	shrink := []Point{}
	for i := 0; i < 6; i++ {
		shrink = append(shrink, Point{Day: day.AddDate(0, 0, i), Used: int64(200 - i), Size: 300})
	}
	if _, left, ok := Trend(shrink); !ok || left != nil {
		t.Fatalf("krimpen: %v %v", left, ok)
	}
	// Te weinig metingen of te kort.
	if _, _, ok := Trend(pts[:4]); ok {
		t.Fatal("4 metingen geven een trend")
	}
	short := []Point{}
	for i := 0; i < 6; i++ {
		short = append(short, Point{Day: day.Add(time.Duration(i) * time.Hour), Used: int64(i), Size: 10})
	}
	if _, _, ok := Trend(short); ok {
		t.Fatal("één dag geeft een trend")
	}
	if DaysText(0.2) != "binnen een dag" || DaysText(1) != "over 1 dag" || DaysText(9) != "over 9 dagen" || DaysText(30) != "over 4 weken" {
		t.Fatal("tekst")
	}
}

func TestCollectAndList(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	var nodeID string
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('db-01') RETURNING id::text`).Scan(&nodeID); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.Local)
	// Tien dagen: / groeit 1 GiB per dag op 20 GiB, nu 15 GiB.
	for i := 9; i >= 0; i-- {
		used := int64(15-i) << 30
		facts := `{"filesystems":[{"mount":"/","type":"ext4","size_bytes":21474836480,"used_bytes":` + itoa(used) + `},{"mount":"/run","type":"tmpfs","size_bytes":1073741824,"used_bytes":1}]}`
		if _, err := pool.Exec(ctx, `INSERT INTO node_facts (node_id, facts, hash, collected_at) VALUES ($1, $2::jsonb, 'x', now())
			ON CONFLICT (node_id) DO UPDATE SET facts = EXCLUDED.facts`, nodeID, facts); err != nil {
			t.Fatal(err)
		}
		s.Now = func() time.Time { return now.AddDate(0, 0, -i) }
		if err := s.Collect(ctx); err != nil {
			t.Fatal(err)
		}
	}
	s.Now = func() time.Time { return now }
	items, weeks, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if weeks != 4 || len(items) != 1 {
		t.Fatalf("items %+v weken %d", items, weeks)
	}
	it := items[0]
	if it.Label != "db-01 /" || it.DaysLeft == nil || math.Abs(*it.DaysLeft-5) > 0.01 || !it.Soon || len(it.Points) != 10 {
		t.Fatalf("item %+v", it)
	}
	if err := s.SetWeeks(ctx, 0); err != ErrWeeks {
		t.Fatalf("0 weken: %v", err)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// Backlog 23: geheugen per Proxmox-host, uit VictoriaMetrics (met de
// dagen van vroeger) en anders uit de Proxmox-sync (piek van de dag).
func TestMemoryCapacity(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	var hostID string
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('i9') RETURNING id::text`).Scan(&hostID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO node_facts (node_id, facts, hash, collected_at) VALUES ($1, '{"proxmox":{"version":"8.3"}}', 'x', now())`, hostID); err != nil {
		t.Fatal(err)
	}
	// Twee Proxmox-hosts in de sync: i9 (heeft een agent) en pve2 (niet).
	conn := "6a0f0a3e-0000-4000-8000-000000000001"
	if _, err := pool.Exec(ctx, `INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'thuis', 'https://x', 't', '\x00', 'k')`, conn); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"i9", "pve2"} {
		if _, err := pool.Exec(ctx, `INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, data, synced_at)
			VALUES ($1, 'node/'||$2, 'node', $2, '{"status":"online","mem":40,"maxmem":100}'::jsonb, now())`, conn, n); err != nil {
			t.Fatal(err)
		}
	}
	// VictoriaMetrics: i9 groeit 1 GiB per dag op 64 GiB, nu 50 GiB.
	gib := int64(1) << 30
	var asked []string
	s.Mem = func(_ context.Context, ids []string, days int, _ time.Time) (map[string][]MemDay, error) {
		asked = ids
		var out []MemDay
		for i := 9; i >= 0; i-- {
			out = append(out, MemDay{Day: now.Truncate(24*time.Hour).AddDate(0, 0, -i), Used: (50 - int64(i)) * gib, Total: 64 * gib})
		}
		return map[string][]MemDay{hostID: out}, nil
	}
	if err := s.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	// pve2 later op de dag met een lagere meting: de piek blijft.
	if _, err := pool.Exec(ctx, `UPDATE proxmox_resources SET data = '{"status":"online","mem":20,"maxmem":100}' WHERE pve_node = 'pve2'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0] != hostID {
		t.Fatalf("gevraagd aan VictoriaMetrics: %v", asked)
	}
	items, _, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var mem []Item
	for _, it := range items {
		if it.Kind == KindMemory {
			mem = append(mem, it)
		}
	}
	if len(mem) != 2 {
		t.Fatalf("geheugen: %+v", mem)
	}
	i9 := mem[0]
	// Vol bij 90 % van 64 GiB = 57,6 GiB; 7,6 GiB over bij 1 GiB per dag.
	if i9.Label != "i9" || len(i9.Points) != 10 || i9.DaysLeft == nil || math.Abs(*i9.DaysLeft-7.6) > 0.01 || !i9.Soon {
		t.Fatalf("i9: %+v", i9)
	}
	if pve2 := mem[1]; pve2.Label != "pve2" || pve2.Used != 40 || pve2.Location != "thuis · Proxmox-host" {
		t.Fatalf("pve2: %+v", pve2)
	}
}

func TestVMMemPeaks(t *testing.T) {
	d1 := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	d2 := d1.AddDate(0, 0, 1)
	var exprs []string
	f := VMMemPeaks(func(_ context.Context, expr, by string, _ int, _ time.Time) (map[string]map[time.Time]float64, error) {
		exprs = append(exprs, expr)
		if len(exprs) == 1 {
			return map[string]map[time.Time]float64{"a": {d2: 6, d1: 5}}, nil
		}
		return map[string]map[time.Time]float64{"a": {d1: 10, d2: 10}}, nil
	})
	got, err := f(context.Background(), []string{"a", "b"}, 60, d2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got["a"]) != 2 || got["a"][0].Day != d1 || got["a"][1].Used != 6 || got["a"][0].Total != 10 {
		t.Fatalf("pieken: %+v", got)
	}
	if !strings.Contains(exprs[0], `node_id=~"a|b"`) || !strings.Contains(exprs[0], "MemAvailable") {
		t.Fatalf("query: %v", exprs)
	}
}

func TestCPUCapacity(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	conn := "6a0f0a3e-0000-4000-8000-000000000001"
	if _, err := pool.Exec(ctx, `INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'thuis', 'https://x', 't', '\x00', 'k')`, conn); err != nil {
		t.Fatal(err)
	}
	// pve2: 8 cores, 30 % belast; gasten: 2 draaiend (4 + 8 vCPU), 1 uit, 1 template.
	if _, err := pool.Exec(ctx, `INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, data, synced_at) VALUES
		($1, 'node/pve2', 'node', 'pve2', '{"status":"online","mem":40,"maxmem":100,"cpu":0.3,"maxcpu":8}', now()),
		($1, 'qemu/100', 'qemu', 'pve2', '{"status":"running","maxcpu":4}', now()),
		($1, 'lxc/101', 'lxc', 'pve2', '{"status":"running","maxcpu":8}', now()),
		($1, 'qemu/102', 'qemu', 'pve2', '{"status":"stopped","maxcpu":16}', now()),
		($1, 'qemu/9000', 'qemu', 'pve2', '{"status":"running","template":1,"maxcpu":2}', now())`, conn); err != nil {
		t.Fatal(err)
	}
	if err := s.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	// Later op de dag minder belast: de piek blijft.
	if _, err := pool.Exec(ctx, `UPDATE proxmox_resources SET data = data || '{"cpu":0.1}' WHERE pve_id = 'node/pve2'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	items, _, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var cpu *Item
	for i := range items {
		if items[i].Kind == KindCPU {
			cpu = &items[i]
		}
	}
	if cpu == nil || cpu.Label != "pve2" || math.Abs(cpu.Percent-30) > 0.01 || cpu.VCPUs == nil || *cpu.VCPUs != 12 || *cpu.Cores != 8 {
		t.Fatalf("cpu: %+v", cpu)
	}
}

func TestVMCPUPeaks(t *testing.T) {
	d1 := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	var expr string
	f := VMCPUPeaks(func(_ context.Context, e, _ string, _ int, _ time.Time) (map[string]map[time.Time]float64, error) {
		expr = e
		return map[string]map[time.Time]float64{"a": {d1: 42.5, d1.AddDate(0, 0, 1): 120}}, nil
	})
	got, err := f(context.Background(), []string{"a"}, 60, d1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got["a"]) != 2 || got["a"][0].Used != 4250 || got["a"][1].Used != CPUScale || got["a"][0].Total != CPUScale {
		t.Fatalf("pieken: %+v", got)
	}
	if !strings.Contains(expr, `mode="idle"`) || !strings.Contains(expr, "[15m]") {
		t.Fatalf("query: %s", expr)
	}
}

func TestPBSCapacity(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	tib := int64(1) << 40
	today := now.Truncate(24 * time.Hour)
	// Tien dagen geschiedenis: elke dag 1 % meer, vandaag 60 %.
	days := map[time.Time]float64{}
	for i := 1; i <= 10; i++ {
		days[today.AddDate(0, 0, -i)] = 0.60 - float64(i)*0.01
	}
	days[today] = 0.10 // vandaag uit de geschiedenis telt niet: de meting wel
	s.PBS = func(context.Context) ([]ExtStore, error) {
		return []ExtStore{{Key: "n1:store1", Label: "store1", Location: "pbs1 · Backup Server", Href: "/pbs", Used: tib * 60 / 100, Size: tib, Days: days}}, nil
	}
	if err := s.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	items, _, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Kind != KindPBS || len(items[0].Points) != 11 || math.Abs(items[0].Percent-60) > 0.01 ||
		items[0].DaysLeft == nil || math.Abs(*items[0].DaysLeft-40) > 0.5 {
		t.Fatalf("%+v", items)
	}
}
