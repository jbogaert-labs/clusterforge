package monitor

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Switchover from Zabbix: compare what Zabbix and ClusterForge see per
// host (open problems and fresh values), and move hosts from one mode to
// another per selection (hosts, a cluster or a tag such as a host group)
// with a way back: the previous mode is kept until it is undone.

// EventHostsSwitched is written after hosts changed mode in bulk.
const EventHostsSwitched = "monitor.hosts_switched"

// freshWindow is how recent a value must be to count as fresh.
const freshWindow = 15 * time.Minute

// HostSelection picks hosts: by id, by cluster or by tag ("name" or
// "name=value"). The parts narrow each other; all empty = every host.
type HostSelection struct {
	HostIDs   []uuid.UUID `json:"host_ids"`
	ClusterID *uuid.UUID  `json:"cluster_id"`
	Tag       string      `json:"tag"`
}

// CompareReport compares Zabbix and ClusterForge per host.
type CompareReport struct {
	ZabbixVersion string        `json:"zabbix_version"`
	Hosts         []CompareHost `json:"hosts"`
	// Ready counts the hosts that can move to mode cf.
	Ready int `json:"ready"`
}

// CompareHost is one host in the comparison.
type CompareHost struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Mode       string    `json:"mode"`
	ModeBefore string    `json:"mode_before"`
	// InZabbix says a Zabbix host with this name exists.
	InZabbix bool `json:"in_zabbix"`
	// ZabbixItems and CFItems count the items with a value in the last 15
	// minutes.
	ZabbixItems int `json:"zabbix_items"`
	CFItems     int `json:"cf_items"`
	// Problems are the open problems of both, matched by name.
	Problems []CompareProblem `json:"problems"`
	// OnlyZabbix and OnlyCF count the problems the other does not see.
	OnlyZabbix int `json:"only_zabbix"`
	OnlyCF     int `json:"only_cf"`
	// Ready says the host can move to mode cf; Reasons say why not (codes,
	// see readyReasons).
	Ready   bool     `json:"ready"`
	Reasons []string `json:"reasons"`
}

// CompareProblem is an open problem and who sees it.
type CompareProblem struct {
	Name     string     `json:"name"`
	Severity int        `json:"severity"`
	Since    *time.Time `json:"since"`
	Zabbix   bool       `json:"zabbix"`
	CF       bool       `json:"cf"`
	// CFName is the ClusterForge problem a rule matched to this Zabbix
	// problem, when its name differs.
	CFName string `json:"cf_name,omitempty"`
	// MapID is the rule that matched or ignored it.
	MapID *uuid.UUID `json:"map_id,omitempty"`
	// Ignored: a Zabbix problem that does not hold the host back, because
	// a rule says so or it is only information.
	Ignored bool `json:"ignored"`
	// Suggest is a rule pattern for a Zabbix-only problem, to map it.
	Suggest string `json:"suggest,omitempty"`
}

type zbxAPIOpenTrigger struct {
	Description string `json:"description"`
	Priority    string `json:"priority"`
	LastChange  string `json:"lastchange"`
	Hosts       []struct {
		HostID string `json:"hostid"`
	} `json:"hosts"`
}

type zbxItemClock struct {
	HostID    string `json:"hostid"`
	LastClock string `json:"lastclock"`
}

// comparableName makes problem names of both sides comparable: imported
// trigger names were renamed (ownnames.go), Zabbix's are not.
func comparableName(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(ownNames(s)), " "))
}

// SelectHosts gives the hosts of a selection.
func (s *Service) SelectHosts(ctx context.Context, sel HostSelection) ([]Host, error) {
	all, err := s.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	tag, value, hasValue := strings.Cut(strings.TrimSpace(sel.Tag), "=")
	out := []Host{}
	for _, h := range all {
		if len(sel.HostIDs) > 0 && !slices.Contains(sel.HostIDs, h.ID) {
			continue
		}
		if sel.ClusterID != nil && (h.ClusterID == nil || *h.ClusterID != *sel.ClusterID) {
			continue
		}
		if tag != "" && !slices.ContainsFunc(h.Tags, func(t Tag) bool {
			return strings.EqualFold(t.Tag, tag) && (!hasValue || t.Value == value)
		}) {
			continue
		}
		out = append(out, h)
	}
	return out, nil
}

// CompareWithZabbix compares the open problems and fresh values of
// Zabbix and ClusterForge for the selected hosts. Nothing is written.
// compareBatch hosts go in one Zabbix call; compareDeadline bounds the
// whole comparison below the write timeout of the web server.
const compareBatch = 50

// compareDeadline is a variable only so a test can shorten it.
var compareDeadline = 45 * time.Second

func (s *Service) CompareWithZabbix(ctx context.Context, sel HostSelection) (CompareReport, error) {
	rep := CompareReport{Hosts: []CompareHost{}}
	if s.zbxAPI == nil {
		return rep, invalid("de Zabbix API is niet beschikbaar")
	}
	api, err := s.zbxAPI(ctx)
	if err != nil {
		return rep, invalid("de Zabbix API is niet beschikbaar: %v", err)
	}
	if rep.ZabbixVersion, err = api.Version(ctx); err != nil {
		return rep, err
	}
	hosts, err := s.SelectHosts(ctx, sel)
	if err != nil {
		return rep, err
	}
	befores, err := s.modesBefore(ctx)
	if err != nil {
		return rep, err
	}
	var zhosts []zbxAPIHost
	if err := api.Call(ctx, "host.get", map[string]any{"output": []string{"hostid", "host", "name"}}, &zhosts); err != nil {
		return rep, err
	}
	zbxID := map[string]string{} // lower name -> hostid
	for _, z := range zhosts {
		zbxID[strings.ToLower(z.Host)] = z.HostID
		if _, ok := zbxID[strings.ToLower(z.Name)]; !ok {
			zbxID[strings.ToLower(z.Name)] = z.HostID
		}
	}
	ids := []string{}
	for _, h := range hosts {
		if id, ok := zbxID[strings.ToLower(h.Name)]; ok && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	zProblems := map[string][]CompareProblem{}
	zItems := map[string]int{}
	// All clusters means every host: ask Zabbix in batches, a few at a
	// time, within a deadline, instead of one call for every item of every
	// host that could outlast the request (the page then showed nothing).
	c, cancel := context.WithTimeout(ctx, compareDeadline)
	defer cancel()
	var mu sync.Mutex
	g, gctx := errgroup.WithContext(c)
	g.SetLimit(4)
	since := time.Now().Add(-freshWindow).Unix()
	for start := 0; start < len(ids); start += compareBatch {
		batch := ids[start:min(start+compareBatch, len(ids))]
		g.Go(func() error {
			var trig []zbxAPIOpenTrigger
			if err := api.Call(gctx, "trigger.get", map[string]any{
				"hostids": batch, "output": []string{"description", "priority", "lastchange"},
				"filter": map[string]any{"value": 1}, "monitored": true, "skipDependent": true,
				"expandDescription": true, "selectHosts": []string{"hostid"},
			}, &trig); err != nil {
				return err
			}
			var items []zbxItemClock
			if err := api.Call(gctx, "item.get", map[string]any{
				"hostids": batch, "output": []string{"hostid", "lastclock"}, "monitored": true,
			}, &items); err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			for _, t := range trig {
				prio, _ := strconv.Atoi(t.Priority)
				p := CompareProblem{Name: t.Description, Severity: prio, Zabbix: true}
				if sec, err := strconv.ParseInt(t.LastChange, 10, 64); err == nil && sec > 0 {
					at := time.Unix(sec, 0).UTC()
					p.Since = &at
				}
				for _, h := range t.Hosts {
					zProblems[h.HostID] = append(zProblems[h.HostID], p)
				}
			}
			for _, it := range items {
				if c, err := strconv.ParseInt(it.LastClock, 10, 64); err == nil && c >= since {
					zItems[it.HostID]++
				}
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		if errors.Is(c.Err(), context.DeadlineExceeded) {
			return rep, invalid("Zabbix antwoordde niet binnen %d seconden; kies een cluster of hostgroep", int(compareDeadline.Seconds()))
		}
		return rep, err
	}
	rules, err := s.ProblemMaps(ctx)
	if err != nil {
		return rep, err
	}
	mapper := newProblemMapper(rules)
	cfItems, err := s.freshItems(ctx)
	if err != nil {
		return rep, err
	}
	open, err := s.listProblems(ctx, `p.resolved_at IS NULL AND p.host_id IS NOT NULL`)
	if err != nil {
		return rep, err
	}
	cfProblems := map[uuid.UUID][]Problem{}
	for _, p := range open {
		cfProblems[*p.HostID] = append(cfProblems[*p.HostID], p)
	}
	for _, h := range hosts {
		c := CompareHost{ID: h.ID, Name: h.Name, Mode: h.Mode, ModeBefore: befores[h.ID], CFItems: cfItems[h.ID],
			Problems: []CompareProblem{}, Reasons: []string{}}
		zid, found := zbxID[strings.ToLower(h.Name)]
		c.InZabbix = found
		if found {
			c.ZabbixItems = zItems[zid]
			c.Problems = append(c.Problems, zProblems[zid]...)
		}
		matchProblems(&c, cfProblems[h.ID], mapper, h.Name)
		slices.SortFunc(c.Problems, func(a, b CompareProblem) int {
			if a.Severity != b.Severity {
				return b.Severity - a.Severity
			}
			return strings.Compare(a.Name, b.Name)
		})
		c.Reasons = readyReasons(c)
		c.Ready = len(c.Reasons) == 0
		if c.Ready {
			rep.Ready++
		}
		rep.Hosts = append(rep.Hosts, c)
	}
	return rep, nil
}

// matchProblems puts the open ClusterForge problems of a host next to its
// Zabbix problems: first by name, then by the mapping rules. A Zabbix
// problem that a rule ignores, or of severity information or lower, does
// not count as only seen by Zabbix.
func matchProblems(c *CompareHost, cf []Problem, mapper *problemMapper, host string) {
	used := make([]bool, len(cf))
	for i := range c.Problems {
		z := &c.Problems[i]
		if !z.Zabbix {
			continue
		}
		for j, p := range cf {
			if !used[j] && comparableName(z.Name) == comparableName(p.Name) {
				used[j], z.CF = true, true
				break
			}
		}
		if z.CF {
			continue
		}
		for _, r := range mapper.forZabbix(z.Name) {
			id := r.ID
			if r.Ignore {
				z.Ignored, z.MapID = true, &id
				break
			}
			for j, p := range cf {
				if !used[j] && r.cf.MatchString(comparableName(p.Name)) {
					used[j], z.CF, z.CFName, z.MapID = true, true, p.Name, &id
					break
				}
			}
			if z.CF {
				break
			}
		}
		if !z.CF && !z.Ignored && z.Severity <= infoSeverity {
			z.Ignored = true
		}
		if !z.CF && !z.Ignored {
			z.Suggest = SuggestZabbixPattern(z.Name, host)
		}
	}
	for j, p := range cf {
		if used[j] {
			continue
		}
		at := p.OpenedAt
		c.Problems = append(c.Problems, CompareProblem{Name: p.Name, Severity: p.Severity, Since: &at, CF: true})
	}
	for _, p := range c.Problems {
		switch {
		case p.Zabbix && !p.CF && !p.Ignored:
			c.OnlyZabbix++
		case p.CF && !p.Zabbix:
			c.OnlyCF++
		}
	}
}

// readyReasons says what keeps a host from moving to mode cf, as codes
// the screens translate: mode_zabbix, no_values, only_zabbix.
func readyReasons(c CompareHost) []string {
	r := []string{}
	if c.Mode == "zabbix" {
		r = append(r, "mode_zabbix")
	}
	if c.CFItems == 0 {
		r = append(r, "no_values")
	}
	if c.OnlyZabbix > 0 {
		r = append(r, "only_zabbix")
	}
	return r
}

// freshItems counts per host the items with a value without error in the
// last 15 minutes.
func (s *Service) freshItems(ctx context.Context) (map[uuid.UUID]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT host_id, count(*) FROM mon_item_values
WHERE checked_at >= $1 AND error = '' AND not_applicable = '' GROUP BY host_id`, time.Now().Add(-freshWindow))
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]int{}
	for rows.Next() {
		var id uuid.UUID
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

func (s *Service) modesBefore(ctx context.Context) (map[uuid.UUID]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, mode_before FROM mon_hosts WHERE mode_before IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var m string
		if err := rows.Scan(&id, &m); err != nil {
			rows.Close()
			return nil, err
		}
		out[id] = m
	}
	return out, rows.Err()
}

// SwitchInput moves the selected hosts to a mode, or back.
type SwitchInput struct {
	HostSelection
	// Mode is the new mode; ignored with Undo.
	Mode string `json:"mode"`
	// Undo puts every selected host back in the mode it had before the
	// last switch.
	Undo bool `json:"undo"`
	// OnlyReady skips hosts the comparison does not call ready (only for
	// mode cf; needs the Zabbix API).
	OnlyReady bool `json:"only_ready"`
	DryRun    bool `json:"dry_run"`
}

// SwitchReport says what a switch did, or would do.
type SwitchReport struct {
	DryRun  bool         `json:"dry_run"`
	Hosts   []SwitchHost `json:"hosts"`
	Changed int          `json:"changed"`
}

// SwitchHost is one host in a switch.
type SwitchHost struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	From string    `json:"from"`
	To   string    `json:"to"`
	// Skipped is why the host did not change: no_previous, same_mode or
	// a ready reason.
	Skipped string `json:"skipped,omitempty"`
}

// SwitchHosts moves the selected hosts to another mode in one go. The
// previous mode is kept, so Undo can bring them back.
func (s *Service) SwitchHosts(ctx context.Context, actor events.Actor, in SwitchInput) (SwitchReport, error) {
	rep := SwitchReport{DryRun: in.DryRun, Hosts: []SwitchHost{}}
	if !in.Undo {
		if err := oneOf("mode", in.Mode, HostModes); err != nil {
			return rep, err
		}
	}
	if len(in.HostIDs) == 0 && in.ClusterID == nil && strings.TrimSpace(in.Tag) == "" {
		return rep, invalid("kies hosts, een cluster of een tag")
	}
	hosts, err := s.SelectHosts(ctx, in.HostSelection)
	if err != nil {
		return rep, err
	}
	befores, err := s.modesBefore(ctx)
	if err != nil {
		return rep, err
	}
	ready := map[uuid.UUID][]string{}
	if in.OnlyReady && !in.Undo && in.Mode == "cf" {
		cmp, err := s.CompareWithZabbix(ctx, in.HostSelection)
		if err != nil {
			return rep, err
		}
		for _, c := range cmp.Hosts {
			ready[c.ID] = c.Reasons
		}
	}
	changed := []string{}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, h := range hosts {
			sh := SwitchHost{ID: h.ID, Name: h.Name, From: h.Mode, To: in.Mode}
			if in.Undo {
				sh.To = befores[h.ID]
			}
			switch {
			case in.Undo && sh.To == "":
				sh.Skipped = "no_previous"
			case sh.To == sh.From:
				sh.Skipped = "same_mode"
			case in.OnlyReady && !in.Undo && in.Mode == "cf" && len(ready[h.ID]) > 0:
				sh.Skipped = ready[h.ID][0]
			}
			if sh.Skipped == "" {
				rep.Changed++
				changed = append(changed, h.Name)
				if !in.DryRun {
					q := `UPDATE mon_hosts SET mode = $2, mode_before = $3, mode_changed_at = now() WHERE id = $1`
					var before any = sh.From
					if in.Undo {
						before = nil
					}
					if _, err := tx.Exec(ctx, q, h.ID, sh.To, before); err != nil {
						return err
					}
				}
			}
			rep.Hosts = append(rep.Hosts, sh)
		}
		return nil
	})
	if err != nil {
		return rep, dbErr(err)
	}
	if !in.DryRun && rep.Changed > 0 {
		to := in.Mode
		if in.Undo {
			to = "undo"
		}
		s.audit(ctx, actor, "mon_host", uuid.Nil, EventHostsSwitched, map[string]any{"mode": to, "count": rep.Changed, "hosts": changed})
	}
	return rep, nil
}
