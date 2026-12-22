// Package capacity is de capaciteitsplanning (backlog 4, idee van Jonas):
// elke dag de bezetting van de bestandssystemen van de nodes en van de
// Proxmox-opslag, en per schijf de trend: hoeveel groeit hij per week en
// wanneer zit hij vol. Wat binnen het gekozen aantal weken vol zit, komt
// op het overzicht.
package capacity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const (
	// Every is hoe vaak de bezetting gelezen wordt; per dag telt de laatste.
	Every = time.Hour
	// Window is hoeveel dagen de trend gebruikt.
	Window = 60
	// MinPoints en MinSpanDays: zonder genoeg metingen geen voorspelling.
	MinPoints   = 5
	MinSpanDays = 4
	// keepDays: oudere metingen vallen weg (alleen metingen van de trend).
	keepDays = 400
	// minSize: kleinere bestandssystemen (boot, efi) tellen niet.
	minSize = 512 << 20
)

// Kinds.
const (
	KindNode    = "node"
	KindStorage = "storage"
	// KindMemory is het geheugen van een Proxmox-host (backlog 23): de
	// piek van elke dag, want een host loopt vol op zijn drukste moment.
	KindMemory = "memory"
	// KindCPU is de processorbelasting van een Proxmox-host (backlog 34):
	// de piek van elke dag in procent, bewaard als honderdsten van een
	// procent tegenover CPUScale.
	KindCPU = "cpu"
	// KindPBS is een datastore van een Proxmox Backup Server (backlog 43).
	KindPBS = "pbs"
)

// ExtStore is opslag die ClusterForge niet zelf uit de database leest,
// zoals een PBS-datastore (backlog 43). Days is per dag (00:00 UTC) de
// hoogste bezetting als fractie, voor de dagen vóór de eerste meting.
type ExtStore struct {
	Key, Label, Location, Href string
	Used, Size                 int64
	Days                       map[time.Time]float64
}

// CPUScale is de "grootte" van een CPU-meting: 100 % in honderdsten.
const CPUScale = 10000

// CPUFull is de belasting die als vol telt: daarboven wachten de gasten
// op een vrije core (CPU-steal) en wordt alles traag.
const CPUFull = 0.9

// MemFull is het deel van het geheugen dat als vol telt: daarboven begint
// de host te swappen of grijpt de OOM-killer in.
const MemFull = 0.9

// MemDay is de geheugenpiek van een node op één dag.
type MemDay struct {
	Day   time.Time
	Used  int64
	Total int64
}

// MemPeaks leest uit VictoriaMetrics per node (id als tekst) de
// geheugenpiek per dag over de laatste days dagen.
type MemPeaks func(ctx context.Context, nodeIDs []string, days int, now time.Time) (map[string][]MemDay, error)

// skipTypes zijn bestandssystemen zonder echte schijf eronder.
var skipTypes = []string{"tmpfs", "devtmpfs", "overlay", "squashfs", "ramfs", "nsfs", "fuse.lxcfs"}

type Service struct {
	pool *pgxpool.Pool
	log  *slog.Logger
	Now  func() time.Time
	// Mem leest de geheugentrend uit VictoriaMetrics; nil (of een fout):
	// dan de bezetting van de laatste Proxmox-sync, als piek van de dag.
	Mem MemPeaks
	// CPU leest de piekbelasting per dag uit VictoriaMetrics (MemDay met
	// Used in honderdsten van een procent en Total CPUScale); nil: de
	// Proxmox-sync.
	CPU MemPeaks
	// PBS leest de datastores van de Proxmox Backup Servers; nil: geen.
	PBS func(ctx context.Context) ([]ExtStore, error)
}

func NewService(pool *pgxpool.Pool, log *slog.Logger) *Service {
	return &Service{pool: pool, log: log, Now: time.Now}
}

// Loop leest de bezetting elk uur, de eerste keer na een minuut.
func (s *Service) Loop(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Minute):
	}
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		if err := s.Collect(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("measuring capacity failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type sample struct {
	kind, key, label, location, href string
	used, size                       int64
}

// Collect bewaart de bezetting van vandaag.
func (s *Service) Collect(ctx context.Context) error {
	var all []sample
	rows, err := s.pool.Query(ctx, `SELECT n.id::text, n.hostname, coalesce(c.name, ''), f.facts
		FROM node_facts f JOIN nodes n ON n.id = f.node_id LEFT JOIN clusters c ON c.id = n.cluster_id`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, host, cluster string
		var raw []byte
		if err := rows.Scan(&id, &host, &cluster, &raw); err != nil {
			rows.Close()
			return err
		}
		var f struct {
			Filesystems []protocol.Filesystem `json:"filesystems"`
		}
		if json.Unmarshal(raw, &f) != nil {
			continue
		}
		for _, fs := range f.Filesystems {
			if fs.SizeBytes < minSize || slices.Contains(skipTypes, fs.Type) {
				continue
			}
			all = append(all, sample{KindNode, id + ":" + fs.Mount, host + " " + fs.Mount, cluster, "/nodes/detail?id=" + id,
				int64(fs.UsedBytes), int64(fs.SizeBytes)})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// Proxmox-opslag uit de laatste sync. Gedeelde opslag staat bij elke
	// host; die telt één keer.
	rows, err = s.pool.Query(ctx, `SELECT r.connection_id::text, pc.name, r.pve_node, r.name, coalesce(r.data->>'shared', '0'),
		(r.data->>'disk')::float8, (r.data->>'maxdisk')::float8
		FROM proxmox_resources r JOIN proxmox_connections pc ON pc.id = r.connection_id
		WHERE r.type = 'storage' AND coalesce(r.data->>'maxdisk', '0')::float8 > 0 AND coalesce(r.data->>'status', 'available') = 'available'
		ORDER BY r.connection_id, r.name, r.pve_node`)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for rows.Next() {
		var conn, connName, node, name, shared string
		var used, size float64
		if err := rows.Scan(&conn, &connName, &node, &name, &shared, &used, &size); err != nil {
			rows.Close()
			return err
		}
		key, loc := conn+":"+node+":"+name, connName+" · "+node
		if shared == "1" {
			key, loc = conn+":"+name, connName+" · gedeeld"
		}
		if seen[key] || size < minSize {
			continue
		}
		seen[key] = true
		all = append(all, sample{KindStorage, key, name, loc, "/proxmox/opslag", int64(used), int64(size)})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	day := s.Now().Format("2006-01-02")
	if s.PBS != nil {
		if err := s.collectExt(ctx, KindPBS, s.PBS); err != nil {
			s.log.Warn("measuring PBS datastores failed", "err", err)
		}
	}
	if err := s.collectHosts(ctx); err != nil {
		s.log.Warn("measuring memory and CPU of the Proxmox hosts failed", "err", err)
	}
	for _, x := range all {
		if _, err := s.pool.Exec(ctx, `INSERT INTO capacity_history (kind, key, day, label, location, href, used_bytes, size_bytes)
			VALUES ($1, $2, $3::date, $4, $5, $6, $7, $8)
			ON CONFLICT (kind, key, day) DO UPDATE SET label = EXCLUDED.label, location = EXCLUDED.location, href = EXCLUDED.href,
			used_bytes = EXCLUDED.used_bytes, size_bytes = EXCLUDED.size_bytes`,
			x.kind, x.key, day, x.label, x.location, x.href, x.used, x.size); err != nil {
			return err
		}
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM capacity_history WHERE day < $1::date - $2::int`, day, keepDays)
	return err
}

// collectExt bewaart opslag van buiten (backlog 43): de geschiedenis per dag
// voor de dagen die nog ontbreken, en vandaag de huidige bezetting (de
// hoogste van de dag blijft staan).
func (s *Service) collectExt(ctx context.Context, kind string, read func(ctx context.Context) ([]ExtStore, error)) error {
	list, err := read(ctx)
	if err != nil {
		return err
	}
	now := s.Now()
	today := now.Format("2006-01-02")
	for _, x := range list {
		if x.Size < minSize {
			continue
		}
		for d, f := range x.Days {
			if day := d.Format("2006-01-02"); day == today || d.Before(now.AddDate(0, 0, -Window)) {
				continue
			}
			if _, err := s.pool.Exec(ctx, `INSERT INTO capacity_history (kind, key, day, label, location, href, used_bytes, size_bytes)
				VALUES ($1, $2, $3::date, $4, $5, $6, $7, $8) ON CONFLICT (kind, key, day) DO NOTHING`,
				kind, x.Key, d.Format("2006-01-02"), x.Label, x.Location, x.Href, int64(f*float64(x.Size)), x.Size); err != nil {
				return err
			}
		}
		if _, err := s.pool.Exec(ctx, `INSERT INTO capacity_history (kind, key, day, label, location, href, used_bytes, size_bytes)
			VALUES ($1, $2, $3::date, $4, $5, $6, $7, $8)
			ON CONFLICT (kind, key, day) DO UPDATE SET label = EXCLUDED.label, location = EXCLUDED.location, href = EXCLUDED.href,
			used_bytes = greatest(capacity_history.used_bytes, EXCLUDED.used_bytes), size_bytes = EXCLUDED.size_bytes`,
			kind, x.Key, today, x.Label, x.Location, x.Href, x.Used, x.Size); err != nil {
			return err
		}
	}
	return nil
}

// hostKind beschrijft een meting per Proxmox-host: geheugen of CPU.
type hostKind struct {
	kind, what string
	vm         MemPeaks
	// used en size zijn SQL-uitdrukkingen op proxmox_resources r.
	used, size string
}

// collectHosts bewaart geheugen (backlog 23) en CPU (backlog 34) van elke
// Proxmox-host.
func (s *Service) collectHosts(ctx context.Context) error {
	for _, k := range []hostKind{
		{KindMemory, "geheugentrend", s.Mem, "(r.data->>'mem')::float8", "(r.data->>'maxmem')::float8"},
		{KindCPU, "CPU-trend", s.CPU, "coalesce((r.data->>'cpu')::float8, 0) * " + strconv.Itoa(CPUScale), strconv.Itoa(CPUScale) + "::float8"},
	} {
		if err := s.collectHost(ctx, k); err != nil {
			return err
		}
	}
	return nil
}

// collectHost: met een agent op de host komt de piek per dag uit
// VictoriaMetrics, ook voor de dagen vóór deze functie bestond; anders de
// bezetting uit de Proxmox-sync, waarvan per dag de hoogste blijft.
func (s *Service) collectHost(ctx context.Context, k hostKind) error {
	type host struct{ id, name, cluster string }
	var hosts []host
	rows, err := s.pool.Query(ctx, `SELECT n.id::text, n.hostname, coalesce(c.name, '')
		FROM node_facts f JOIN nodes n ON n.id = f.node_id LEFT JOIN clusters c ON c.id = n.cluster_id
		WHERE jsonb_typeof(f.facts -> 'proxmox') = 'object'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var h host
		if err := rows.Scan(&h.id, &h.name, &h.cluster); err != nil {
			rows.Close()
			return err
		}
		hosts = append(hosts, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	now := s.Now()
	viaVM := map[string]bool{} // hostnamen met een trend uit VictoriaMetrics
	if k.vm != nil && len(hosts) > 0 {
		ids := make([]string, len(hosts))
		for i, h := range hosts {
			ids[i] = h.id
		}
		peaks, err := k.vm(ctx, ids, Window, now)
		if err != nil {
			s.log.Warn(k.what+" uit VictoriaMetrics lezen mislukt; de Proxmox-sync wordt gebruikt", "err", err)
		}
		for _, h := range hosts {
			days := peaks[h.id]
			if len(days) == 0 {
				continue
			}
			viaVM[strings.ToLower(h.name)] = true
			for _, d := range days {
				if d.Total <= 0 {
					continue
				}
				if _, err := s.pool.Exec(ctx, `INSERT INTO capacity_history (kind, key, day, label, location, href, used_bytes, size_bytes)
					VALUES ($1, $2, $3::date, $4, $5, $6, $7, $8)
					ON CONFLICT (kind, key, day) DO UPDATE SET label = EXCLUDED.label, location = EXCLUDED.location, href = EXCLUDED.href,
					used_bytes = EXCLUDED.used_bytes, size_bytes = EXCLUDED.size_bytes`,
					k.kind, h.id, d.Day.Format("2006-01-02"), h.name, memLocation(h.cluster), "/nodes/detail?id="+h.id, d.Used, d.Total); err != nil {
					return err
				}
			}
		}
	}
	// Zonder trend uit VictoriaMetrics: wat Proxmox nu meldt, de hoogste
	// meting van de dag blijft staan.
	rows, err = s.pool.Query(ctx, `SELECT r.connection_id::text, pc.name, r.pve_node, `+k.used+`, `+k.size+`
		FROM proxmox_resources r JOIN proxmox_connections pc ON pc.id = r.connection_id
		WHERE r.type = 'node' AND coalesce(r.data->>'status', 'online') = 'online' AND coalesce(r.data->>'maxmem', '0')::float8 > 0`)
	if err != nil {
		return err
	}
	type pve struct {
		conn, connName, node string
		used, size           float64
	}
	var list []pve
	for rows.Next() {
		var p pve
		if err := rows.Scan(&p.conn, &p.connName, &p.node, &p.used, &p.size); err != nil {
			rows.Close()
			return err
		}
		list = append(list, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	day := now.Format("2006-01-02")
	for _, p := range list {
		if viaVM[strings.ToLower(p.node)] {
			continue
		}
		if _, err := s.pool.Exec(ctx, `INSERT INTO capacity_history (kind, key, day, label, location, href, used_bytes, size_bytes)
			VALUES ($1, $2, $3::date, $4, $5, $6, $7, $8)
			ON CONFLICT (kind, key, day) DO UPDATE SET label = EXCLUDED.label, location = EXCLUDED.location, href = EXCLUDED.href,
			used_bytes = greatest(capacity_history.used_bytes, EXCLUDED.used_bytes), size_bytes = EXCLUDED.size_bytes`,
			k.kind, "pve:"+p.conn+":"+p.node, day, p.node, p.connName+" · Proxmox-host", "/proxmox/datacenter", int64(p.used), int64(p.size)); err != nil {
			return err
		}
	}
	return nil
}

func memLocation(cluster string) string {
	if cluster == "" {
		return "Proxmox-host"
	}
	return cluster + " · Proxmox-host"
}

// Point is één dag.
type Point struct {
	Day  time.Time `json:"day"`
	Used int64     `json:"used_bytes"`
	Size int64     `json:"size_bytes"`
}

// Item is één schijf met zijn trend.
type Item struct {
	Kind     string  `json:"kind"`
	Key      string  `json:"key"`
	Label    string  `json:"label"`
	Location string  `json:"location"`
	Href     string  `json:"href"`
	Used     int64   `json:"used_bytes"`
	Size     int64   `json:"size_bytes"`
	Percent  float64 `json:"percent"`
	// PerWeek is de groei per week in bytes volgens de trend; nil zonder
	// genoeg metingen.
	PerWeek *float64 `json:"per_week_bytes"`
	// DaysLeft is over hoeveel dagen hij vol zit; nil als hij niet groeit of
	// er te weinig metingen zijn.
	DaysLeft *float64 `json:"days_left"`
	// Soon: vol binnen het gekozen aantal weken.
	Soon   bool    `json:"soon"`
	Points []Point `json:"points"`
	// VCPUs en Cores (enkel bij KindCPU, backlog 34): de vCPU's van de
	// draaiende gasten op de host tegenover zijn cores, uit de Proxmox-sync.
	VCPUs *int `json:"vcpus,omitempty"`
	Cores *int `json:"cores,omitempty"`
}

// Trend is de kleinste-kwadratenlijn door de metingen: groei per dag en
// dagen tot vol vanaf de laatste meting. ok is false met te weinig
// metingen.
func Trend(pts []Point) (perDay float64, daysLeft *float64, ok bool) {
	return TrendTo(pts, 1)
}

// TrendTo is Trend met "vol" bij een deel van de grootte (geheugen: 90 %).
func TrendTo(pts []Point, full float64) (perDay float64, daysLeft *float64, ok bool) {
	if len(pts) < MinPoints {
		return 0, nil, false
	}
	first, last := pts[0], pts[len(pts)-1]
	if last.Day.Sub(first.Day) < MinSpanDays*24*time.Hour {
		return 0, nil, false
	}
	var sx, sy, sxx, sxy float64
	n := float64(len(pts))
	for _, p := range pts {
		x := p.Day.Sub(first.Day).Hours() / 24
		y := float64(p.Used)
		sx, sy, sxx, sxy = sx+x, sy+y, sxx+x*x, sxy+x*y
	}
	den := n*sxx - sx*sx
	if den == 0 {
		return 0, nil, false
	}
	perDay = (n*sxy - sx*sy) / den
	if perDay > 0 {
		free := float64(last.Size)*full - float64(last.Used)
		d := math.Max(0, free/perDay)
		daysLeft = &d
	}
	return perDay, daysLeft, true
}

// Weeks geeft de drempel in weken.
func (s *Service) Weeks(ctx context.Context) (int, error) {
	var w int
	err := s.pool.QueryRow(ctx, `SELECT full_weeks FROM capacity_settings`).Scan(&w)
	return w, err
}

// ErrWeeks: de drempel ligt buiten 1 tot 52 weken.
var ErrWeeks = errors.New("kies tussen 1 en 52 weken")

// SetWeeks bewaart de drempel.
func (s *Service) SetWeeks(ctx context.Context, w int) error {
	if w < 1 || w > 52 {
		return ErrWeeks
	}
	_, err := s.pool.Exec(ctx, `UPDATE capacity_settings SET full_weeks = $1, updated_at = now()`, w)
	return err
}

// List geeft elke schijf met een meting in de laatste twee dagen, wat het
// eerst vol zit bovenaan.
func (s *Service) List(ctx context.Context) ([]Item, int, error) {
	weeks, err := s.Weeks(ctx)
	if err != nil {
		return nil, 0, err
	}
	now := s.Now()
	rows, err := s.pool.Query(ctx, `SELECT h.kind, h.key, h.day, h.label, h.location, h.href, h.used_bytes, h.size_bytes
		FROM capacity_history h
		WHERE h.day >= $1::date - $2::int
		AND EXISTS (SELECT 1 FROM capacity_history r WHERE r.kind = h.kind AND r.key = h.key AND r.day >= $1::date - 2)
		ORDER BY h.kind, h.key, h.day`, now.Format("2006-01-02"), Window)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Item
	var cur *Item
	for rows.Next() {
		var it Item
		var p Point
		if err := rows.Scan(&it.Kind, &it.Key, &p.Day, &it.Label, &it.Location, &it.Href, &p.Used, &p.Size); err != nil {
			return nil, 0, err
		}
		if cur == nil || cur.Kind != it.Kind || cur.Key != it.Key {
			out = append(out, it)
			cur = &out[len(out)-1]
		}
		cur.Label, cur.Location, cur.Href = it.Label, it.Location, it.Href
		cur.Points = append(cur.Points, p)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	for i := range out {
		it := &out[i]
		last := it.Points[len(it.Points)-1]
		it.Used, it.Size = last.Used, last.Size
		if last.Size > 0 {
			it.Percent = 100 * float64(last.Used) / float64(last.Size)
		}
		full := 1.0
		switch it.Kind {
		case KindMemory:
			full = MemFull
		case KindCPU:
			full = CPUFull
		}
		if perDay, left, ok := TrendTo(it.Points, full); ok {
			w := perDay * 7
			it.PerWeek, it.DaysLeft = &w, left
			it.Soon = left != nil && *left <= float64(weeks*7)
		}
	}
	if err := s.addVCPUs(ctx, out); err != nil {
		return nil, 0, err
	}
	slices.SortStableFunc(out, func(a, b Item) int {
		da, db := math.Inf(1), math.Inf(1)
		if a.DaysLeft != nil {
			da = *a.DaysLeft
		}
		if b.DaysLeft != nil {
			db = *b.DaysLeft
		}
		switch {
		case da < db:
			return -1
		case da > db:
			return 1
		case a.Percent > b.Percent:
			return -1
		case a.Percent < b.Percent:
			return 1
		}
		return strings.Compare(a.Label, b.Label)
	})
	return out, weeks, nil
}

// DaysText zegt "over 3 dagen" of "over 5 weken".
func DaysText(d float64) string {
	switch {
	case d < 1:
		return "binnen een dag"
	case d < 14:
		n := int(math.Round(d))
		if n == 1 {
			return "over 1 dag"
		}
		return fmt.Sprintf("over %d dagen", n)
	}
	return fmt.Sprintf("over %d weken", int(math.Round(d/7)))
}

// DailyPeakFunc is metrics.Client.DailyPeak.
type DailyPeakFunc func(ctx context.Context, expr, by string, days int, now time.Time) (map[string]map[time.Time]float64, error)

// VMMemPeaks maakt MemPeaks uit VictoriaMetrics: gebruikt geheugen is
// MemTotal - MemAvailable, zoals de agent het meet.
func VMMemPeaks(peak DailyPeakFunc) MemPeaks {
	return func(ctx context.Context, nodeIDs []string, days int, now time.Time) (map[string][]MemDay, error) {
		sel := `node_id=~"` + strings.Join(nodeIDs, "|") + `"`
		used, err := peak(ctx, "node_memory_MemTotal_bytes{"+sel+"} - node_memory_MemAvailable_bytes{"+sel+"}", "node_id", days, now)
		if err != nil {
			return nil, err
		}
		total, err := peak(ctx, "node_memory_MemTotal_bytes{"+sel+"}", "node_id", days, now)
		if err != nil {
			return nil, err
		}
		out := map[string][]MemDay{}
		for id, byDay := range used {
			for d, u := range byDay {
				if t := total[id][d]; t > 0 {
					out[id] = append(out[id], MemDay{Day: d, Used: int64(u), Total: int64(t)})
				}
			}
			slices.SortFunc(out[id], func(a, b MemDay) int { return a.Day.Compare(b.Day) })
		}
		return out, nil
	}
}

// VMCPUPeaks maakt de CPU-trend uit VictoriaMetrics: de belasting over een
// kwartier (zodat één korte uitschieter de trend niet maakt), de hoogste
// van elke dag.
func VMCPUPeaks(peak DailyPeakFunc) MemPeaks {
	return func(ctx context.Context, nodeIDs []string, days int, now time.Time) (map[string][]MemDay, error) {
		sel := `node_id=~"` + strings.Join(nodeIDs, "|") + `",mode="idle"`
		load, err := peak(ctx, "100 * (1 - avg by (node_id) (rate(node_cpu_seconds_total{"+sel+"}[15m])))", "node_id", days, now)
		if err != nil {
			return nil, err
		}
		out := map[string][]MemDay{}
		for id, byDay := range load {
			for d, v := range byDay {
				out[id] = append(out[id], MemDay{Day: d, Used: int64(math.Round(min(max(v, 0), 100) * CPUScale / 100)), Total: CPUScale})
			}
			slices.SortFunc(out[id], func(a, b MemDay) int { return a.Day.Compare(b.Day) })
		}
		return out, nil
	}
}

// addVCPUs zet bij elke CPU-meting hoeveel vCPU's de draaiende gasten op
// die host hebben en hoeveel cores hij heeft (backlog 34).
func (s *Service) addVCPUs(ctx context.Context, items []Item) error {
	if !slices.ContainsFunc(items, func(it Item) bool { return it.Kind == KindCPU }) {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT lower(n.pve_node), max((n.data->>'maxcpu')::float8::int),
		coalesce((SELECT sum((g.data->>'maxcpu')::float8::int) FROM proxmox_resources g
			WHERE g.connection_id = n.connection_id AND g.pve_node = n.pve_node AND g.type IN ('qemu', 'lxc')
			AND g.data->>'status' = 'running' AND coalesce(g.data->>'template', '0') <> '1'), 0)
		FROM proxmox_resources n WHERE n.type = 'node' AND coalesce(n.data->>'maxcpu', '0')::float8 > 0
		GROUP BY n.connection_id, n.pve_node`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type cpu struct{ cores, vcpus int }
	by := map[string]cpu{}
	for rows.Next() {
		var node string
		var c cpu
		if err := rows.Scan(&node, &c.cores, &c.vcpus); err != nil {
			return err
		}
		by[node] = c
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range items {
		if items[i].Kind != KindCPU {
			continue
		}
		if c, ok := by[strings.ToLower(items[i].Label)]; ok {
			items[i].VCPUs, items[i].Cores = &c.vcpus, &c.cores
		}
	}
	return nil
}
