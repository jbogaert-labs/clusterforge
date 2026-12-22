package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Discovery per subnet. A rule names an IPv4 network (up to /22), the TCP
// ports to try and optionally SNMP. On its interval a monitoring proxy in
// or near that network pings every address, tries the ports and asks SNMP
// for the system group; whatever answers is kept with first and last seen.
// With add_hosts on, a new address becomes a host in mode cf, linked to the
// ping template (answers ping) and the SNMP template (answers SNMP), with
// the tags of the rule. Hosts the rule added and that stay away longer than
// disable_after_days are disabled, never deleted.

const (
	// SubnetKeyName is the proxy check that scans a subnet.
	SubnetKeyName = "net.discover"
	// SubnetMinBits is the largest subnet a rule may scan (/22).
	SubnetMinBits = 22
	// SubnetMaxPorts bounds the TCP ports per rule.
	SubnetMaxPorts = 32

	EventSubnetRuleSaved   = "monitor.subnet_rule_saved"
	EventSubnetRuleDeleted = "monitor.subnet_rule_deleted"
	EventSubnetHostAdded   = "monitor.subnet_host_added"
	// EventSubnetHostSwitched records a rule switching one of its own hosts
	// off (gone too long) or on again (answers again).
	EventSubnetHostSwitched = "monitor.subnet_host_switched"
)

// SubnetHit is one address that answered a scan.
type SubnetHit struct {
	IP        string `json:"ip"`
	DNS       string `json:"dns,omitempty"`
	ICMP      bool   `json:"icmp"`
	Ports     []int  `json:"ports"`
	SNMPName  string `json:"snmp_name,omitempty"`
	SNMPDescr string `json:"snmp_descr,omitempty"`
	SNMPOID   string `json:"snmp_oid,omitempty"`
}

// SubnetSNMP is how a rule asks SNMP; secrets stay on the server side.
type SubnetSNMP struct {
	Version   string `json:"version"`
	Community string `json:"community,omitempty"`
	SecName   string `json:"secname,omitempty"`
	SecLevel  string `json:"seclevel,omitempty"`
	AuthProto string `json:"authproto,omitempty"`
	AuthPass  string `json:"authpass,omitempty"`
	PrivProto string `json:"privproto,omitempty"`
	PrivPass  string `json:"privpass,omitempty"`
}

// SubnetRule scans one subnet.
type SubnetRule struct {
	ID               uuid.UUID   `json:"id"`
	Name             string      `json:"name"`
	CIDR             string      `json:"cidr"`
	Exclude          []string    `json:"exclude"`
	Proxy            string      `json:"proxy"`
	IntervalMinutes  int         `json:"interval_minutes"`
	Ports            []int       `json:"ports"`
	SNMP             *SubnetSNMP `json:"snmp"`
	AddHosts         bool        `json:"add_hosts"`
	Tags             []Tag       `json:"tags"`
	DisableAfterDays int         `json:"disable_after_days"`
	Enabled          bool        `json:"enabled"`
	LastRunAt        *time.Time  `json:"last_run_at"`
	LastProxy        string      `json:"last_proxy"`
	LastError        string      `json:"last_error"`
	LastTookMS       float64     `json:"last_took_ms"`
	Found            int         `json:"found"`
	Up               int         `json:"up"`
	CreatedAt        time.Time   `json:"created_at"`
}

// SubnetRuleInput is a new or changed rule.
type SubnetRuleInput struct {
	Name             string      `json:"name"`
	CIDR             string      `json:"cidr"`
	Exclude          []string    `json:"exclude"`
	Proxy            string      `json:"proxy"`
	IntervalMinutes  int         `json:"interval_minutes"`
	Ports            []int       `json:"ports"`
	SNMP             *SubnetSNMP `json:"snmp"`
	AddHosts         bool        `json:"add_hosts"`
	Tags             []Tag       `json:"tags"`
	DisableAfterDays int         `json:"disable_after_days"`
	Enabled          *bool       `json:"enabled"`
}

// SubnetDevice is an address a rule found.
type SubnetDevice struct {
	ID        uuid.UUID  `json:"id"`
	RuleID    uuid.UUID  `json:"rule_id"`
	IP        string     `json:"ip"`
	DNS       string     `json:"dns"`
	ICMP      bool       `json:"icmp"`
	Ports     []int      `json:"ports"`
	SNMPName  string     `json:"snmp_name"`
	SNMPDescr string     `json:"snmp_descr"`
	SNMPOID   string     `json:"snmp_oid"`
	FirstSeen time.Time  `json:"first_seen"`
	LastSeen  time.Time  `json:"last_seen"`
	Up        bool       `json:"up"`
	HostID    *uuid.UUID `json:"host_id"`
	HostName  string     `json:"host_name"`
}

// SubnetRun is the result of one scan.
type SubnetRun struct {
	Proxy  string  `json:"proxy"`
	Found  int     `json:"found"`
	New    int     `json:"new"`
	Gone   int     `json:"gone"`
	Added  int     `json:"added"`
	TookMS float64 `json:"took_ms"`
	Error  string  `json:"error,omitempty"`
}

// ParseAddrOrPrefix reads 192.0.2.10 or 192.0.2.0/28.
func ParseAddrOrPrefix(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		return p.Masked(), err
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

func (in *SubnetRuleInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 128 {
		return invalid("geef een naam (hoogstens 128 tekens)")
	}
	p, err := netip.ParsePrefix(strings.TrimSpace(in.CIDR))
	if err != nil || !p.Addr().Is4() {
		return invalid("subnet: een IPv4-netwerk zoals 192.0.2.0/24")
	}
	if p.Bits() < SubnetMinBits {
		return invalid("subnet: hoogstens /%d (1024 adressen); maak er meer regels van", SubnetMinBits)
	}
	in.CIDR = p.Masked().String()
	var ex []string
	for _, e := range in.Exclude {
		if e = strings.TrimSpace(e); e == "" {
			continue
		}
		pf, err := ParseAddrOrPrefix(e)
		if err != nil || !pf.Addr().Is4() {
			return invalid("uitsluiten: %q is geen IPv4-adres of -netwerk", e)
		}
		ex = append(ex, e)
	}
	in.Exclude = ex
	if in.Exclude == nil {
		in.Exclude = []string{}
	}
	if in.IntervalMinutes == 0 {
		in.IntervalMinutes = 60
	}
	if in.IntervalMinutes < 5 || in.IntervalMinutes > 10080 {
		return invalid("interval tussen 5 minuten en 7 dagen")
	}
	slices.Sort(in.Ports)
	in.Ports = slices.Compact(in.Ports)
	if len(in.Ports) > SubnetMaxPorts {
		return invalid("hoogstens %d poorten", SubnetMaxPorts)
	}
	for _, port := range in.Ports {
		if port < 1 || port > 65535 {
			return invalid("poort %d bestaat niet", port)
		}
	}
	if in.Ports == nil {
		in.Ports = []int{}
	}
	if sn := in.SNMP; sn != nil {
		check := SNMPCheck{Version: sn.Version, Community: sn.Community, SecName: sn.SecName, SecLevel: sn.SecLevel,
			AuthProto: sn.AuthProto, AuthPass: sn.AuthPass, PrivProto: sn.PrivProto, PrivPass: sn.PrivPass}
		if _, err := check.macros(); err != nil {
			return err
		}
		if sn.Version == "" {
			sn.Version = "2c"
		}
	}
	if in.DisableAfterDays < 0 || in.DisableAfterDays > 365 {
		return invalid("uitschakelen na 0 tot 365 dagen")
	}
	if in.Tags == nil {
		in.Tags = []Tag{}
	}
	return nil
}

const subnetCols = `r.id, r.name, r.cidr, r.exclude, r.proxy, r.interval_minutes, r.ports, r.snmp, r.add_hosts, r.tags,
	r.disable_after_days, r.enabled, r.last_run_at, r.last_proxy, r.last_error, r.last_took_ms, r.created_at,
	(SELECT count(*) FROM mon_subnet_found f WHERE f.rule_id = r.id),
	(SELECT count(*) FROM mon_subnet_found f WHERE f.rule_id = r.id AND f.up)`

func scanSubnetRule(row pgx.Row) (SubnetRule, error) {
	var r SubnetRule
	var snmp, tags []byte
	err := row.Scan(&r.ID, &r.Name, &r.CIDR, &r.Exclude, &r.Proxy, &r.IntervalMinutes, &r.Ports, &snmp, &r.AddHosts, &tags,
		&r.DisableAfterDays, &r.Enabled, &r.LastRunAt, &r.LastProxy, &r.LastError, &r.LastTookMS, &r.CreatedAt, &r.Found, &r.Up)
	if len(snmp) > 0 && string(snmp) != "null" {
		r.SNMP = &SubnetSNMP{}
		unjs(snmp, r.SNMP)
		openSubnetSNMP(r.ID, r.SNMP)
	}
	unjs(tags, &r.Tags)
	if r.Tags == nil {
		r.Tags = []Tag{}
	}
	return r, err
}

// Masked hides the SNMP secrets of a rule.
func (r SubnetRule) Masked() SubnetRule {
	if r.SNMP != nil {
		sn := *r.SNMP
		for _, p := range []*string{&sn.Community, &sn.AuthPass, &sn.PrivPass} {
			if *p != "" {
				*p = SecretMask
			}
		}
		r.SNMP = &sn
	}
	return r
}

// SubnetRules lists the rules by name.
func (s *Service) SubnetRules(ctx context.Context) ([]SubnetRule, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+subnetCols+` FROM mon_subnet_rules r ORDER BY r.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SubnetRule{}
	for rows.Next() {
		r, err := scanSubnetRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) subnetRule(ctx context.Context, id uuid.UUID) (SubnetRule, error) {
	r, err := scanSubnetRule(s.pool.QueryRow(ctx, `SELECT `+subnetCols+` FROM mon_subnet_rules r WHERE r.id = $1`, id))
	return r, dbErr(err)
}

// SaveSubnetRule adds a rule (id nil) or changes one. A masked SNMP secret
// keeps the stored one.
func (s *Service) SaveSubnetRule(ctx context.Context, actor events.Actor, id *uuid.UUID, in SubnetRuleInput) (SubnetRule, error) {
	if err := in.normalize(); err != nil {
		return SubnetRule{}, err
	}
	enabled := in.Enabled == nil || *in.Enabled
	if id != nil && in.SNMP != nil {
		old, err := s.subnetRule(ctx, *id)
		if err != nil {
			return SubnetRule{}, err
		}
		if old.SNMP != nil {
			for _, f := range []struct{ in, old *string }{
				{&in.SNMP.Community, &old.SNMP.Community}, {&in.SNMP.AuthPass, &old.SNMP.AuthPass}, {&in.SNMP.PrivPass, &old.SNMP.PrivPass},
			} {
				if *f.in == SecretMask {
					*f.in = *f.old
				}
			}
		}
	}
	newID := uuid.New()
	if id != nil {
		newID = *id
	}
	snmp := jsSubnetSNMP(newID, in.SNMP)
	var err error
	if id == nil {
		_, err = s.pool.Exec(ctx, `INSERT INTO mon_subnet_rules (id, name, cidr, exclude, proxy, interval_minutes, ports, snmp, add_hosts, tags, disable_after_days, enabled)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			newID, in.Name, in.CIDR, in.Exclude, strings.TrimSpace(in.Proxy), in.IntervalMinutes, in.Ports, snmp, in.AddHosts, js(in.Tags), in.DisableAfterDays, enabled)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = s.pool.Exec(ctx, `UPDATE mon_subnet_rules SET name = $2, cidr = $3, exclude = $4, proxy = $5, interval_minutes = $6, ports = $7,
			snmp = $8, add_hosts = $9, tags = $10, disable_after_days = $11, enabled = $12, updated_at = now() WHERE id = $1`,
			newID, in.Name, in.CIDR, in.Exclude, strings.TrimSpace(in.Proxy), in.IntervalMinutes, in.Ports, snmp, in.AddHosts, js(in.Tags), in.DisableAfterDays, enabled)
		if err == nil && tag.RowsAffected() == 0 {
			err = ErrNotFound
		}
	}
	if err != nil {
		return SubnetRule{}, dbErr(err)
	}
	s.audit(ctx, actor, "mon_subnet_rule", newID, EventSubnetRuleSaved, map[string]any{"name": in.Name, "cidr": in.CIDR, "add_hosts": in.AddHosts})
	return s.subnetRule(ctx, newID)
}

// DeleteSubnetRule removes a rule and what it found; hosts it added stay.
func (s *Service) DeleteSubnetRule(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	var name string
	if err := s.pool.QueryRow(ctx, `DELETE FROM mon_subnet_rules WHERE id = $1 RETURNING name`, id).Scan(&name); err != nil {
		return dbErr(err)
	}
	s.audit(ctx, actor, "mon_subnet_rule", id, EventSubnetRuleDeleted, map[string]any{"name": name})
	return nil
}

// SubnetDevices lists what a rule found, by address.
func (s *Service) SubnetDevices(ctx context.Context, ruleID uuid.UUID) ([]SubnetDevice, error) {
	rows, err := s.pool.Query(ctx, `SELECT f.id, f.rule_id, f.ip, f.dns, f.icmp, f.ports, f.snmp_name, f.snmp_descr, f.snmp_oid,
		f.first_seen, f.last_seen, f.up, f.host_id, coalesce(h.name, '')
		FROM mon_subnet_found f LEFT JOIN mon_hosts h ON h.id = f.host_id WHERE f.rule_id = $1 ORDER BY f.ip::inet`, ruleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SubnetDevice{}
	for rows.Next() {
		var d SubnetDevice
		if err := rows.Scan(&d.ID, &d.RuleID, &d.IP, &d.DNS, &d.ICMP, &d.Ports, &d.SNMPName, &d.SNMPDescr, &d.SNMPOID,
			&d.FirstSeen, &d.LastSeen, &d.Up, &d.HostID, &d.HostName); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// RunSubnetRulesLoop runs the rules that are due, every minute, while it
// holds the lock (one server of a cluster).
func (s *Service) RunSubnetRulesLoop(ctx context.Context) {
	for ctx.Err() == nil {
		conn, err := s.pool.Acquire(ctx)
		if err != nil {
			sleepCtx(ctx, 30*time.Second)
			continue
		}
		var locked bool
		err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext('cf-monitor-subnets'))`).Scan(&locked)
		if err != nil || !locked {
			conn.Release()
			sleepCtx(ctx, time.Minute)
			continue
		}
		for ctx.Err() == nil {
			if s.enabled == nil || s.enabled() {
				s.runDueSubnets(ctx)
			}
			sleepCtx(ctx, time.Minute)
		}
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtext('cf-monitor-subnets'))`)
		conn.Release()
	}
}

func (s *Service) runDueSubnets(ctx context.Context) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM mon_subnet_rules WHERE enabled
		AND (last_run_at IS NULL OR last_run_at + make_interval(mins => interval_minutes) <= now()) ORDER BY last_run_at NULLS FIRST LIMIT 4`)
	if err != nil {
		return
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() {
			if _, err := s.RunSubnetRule(ctx, id); err != nil && ctx.Err() == nil {
				s.log.Warn("subnetontdekking mislukt", "rule", id, "err", err)
			}
		})
	}
	wg.Wait()
}

// RunSubnetRule scans the subnet of a rule now and keeps the result.
func (s *Service) RunSubnetRule(ctx context.Context, id uuid.UUID) (SubnetRun, error) {
	r, err := s.subnetRule(ctx, id)
	if err != nil {
		return SubnetRun{}, err
	}
	start := time.Now()
	hits, proxy, scanErr := s.scanSubnet(ctx, r)
	run := SubnetRun{Proxy: proxy, TookMS: float64(time.Since(start).Microseconds()) / 1000}
	if scanErr != nil {
		run.Error = scanErr.Error()
		_, _ = s.pool.Exec(ctx, `UPDATE mon_subnet_rules SET last_run_at = now(), last_proxy = $2, last_error = $3, last_took_ms = $4 WHERE id = $1`,
			id, proxy, run.Error, run.TookMS)
		return run, nil
	}
	if err := s.storeSubnetHits(ctx, r, hits, &run); err != nil {
		return run, err
	}
	_, err = s.pool.Exec(ctx, `UPDATE mon_subnet_rules SET last_run_at = now(), last_proxy = $2, last_error = '', last_took_ms = $3 WHERE id = $1`,
		id, proxy, run.TookMS)
	return run, err
}

// scanSubnet asks a proxy to scan: the one of the rule, else one with a
// network that holds the subnet, else any.
func (s *Service) scanSubnet(ctx context.Context, r SubnetRule) ([]SubnetHit, string, error) {
	nc := s.conn()
	if nc == nil {
		return nil, "", errors.New("geen proxy bereikbaar")
	}
	proxy := r.Proxy
	if proxy == "" {
		live, err := s.liveProxies(ctx)
		if err != nil {
			return nil, "", err
		}
		p, _ := netip.ParsePrefix(r.CIDR)
		proxy, _ = chooseProxy(r.ID, p.Addr().Next().String(), live)
	}
	if proxy == "" {
		return nil, "", errors.New("geen proxy bereikbaar")
	}
	params := map[string]any{"ports": r.Ports, "exclude": r.Exclude}
	if sn := r.SNMP; sn != nil {
		params["snmp"] = map[string]any{"version": sn.Version, "community": sn.Community, "secname": sn.SecName, "seclevel": sn.SecLevel,
			"authproto": sn.AuthProto, "authpass": sn.AuthPass, "privproto": sn.PrivProto, "privpass": sn.PrivPass}
	}
	// Through JSON, as the proxy receives it.
	raw, _ := json.Marshal(params)
	params = map[string]any{}
	_ = json.Unmarshal(raw, &params)
	res, err := s.checkWith(ctx, nc, proxy, CheckRequest{Key: SubnetKeyName + "[" + r.CIDR + "]", Timeout: subnetScanTimeout, Params: params})
	if err != nil {
		return nil, proxy, err
	}
	if res.Error != "" {
		return nil, proxy, errors.New(res.Error)
	}
	var hits []SubnetHit
	if err := json.Unmarshal([]byte(res.Value), &hits); err != nil {
		return nil, proxy, fmt.Errorf("antwoord van de proxy: %w", err)
	}
	return hits, proxy, nil
}

// subnetScanTimeout is how long the server waits for a scan.
const subnetScanTimeout = 125

// liveProxies are the proxies that are alive, with their networks.
func (s *Service) liveProxies(ctx context.Context) ([]liveProxy, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, networks FROM mon_proxies WHERE last_seen > now() - $1::interval ORDER BY name`, ProxyDeadAfter.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var live []liveProxy
	for rows.Next() {
		var p liveProxy
		var nets []string
		if err := rows.Scan(&p.name, &nets); err != nil {
			return nil, err
		}
		for _, n := range nets {
			if pfx, err := netip.ParsePrefix(n); err == nil {
				p.nets = append(p.nets, pfx)
			}
		}
		live = append(live, p)
	}
	return live, rows.Err()
}

// storeSubnetHits keeps a scan: new and returning addresses, those that
// are gone, and the hosts to add or disable.
func (s *Service) storeSubnetHits(ctx context.Context, r SubnetRule, hits []SubnetHit, run *SubnetRun) error {
	p, err := netip.ParsePrefix(r.CIDR)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, h := range hits {
		a, err := netip.ParseAddr(h.IP)
		if err != nil || !p.Contains(a) || seen[h.IP] {
			continue
		}
		seen[h.IP] = true
		if h.Ports == nil {
			h.Ports = []int{}
		}
		var isNew bool
		var foundID uuid.UUID
		var hostID *uuid.UUID
		err = s.pool.QueryRow(ctx, `INSERT INTO mon_subnet_found (rule_id, ip, dns, icmp, ports, snmp_name, snmp_descr, snmp_oid)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (rule_id, ip) DO UPDATE SET dns = CASE WHEN EXCLUDED.dns <> '' THEN EXCLUDED.dns ELSE mon_subnet_found.dns END,
				icmp = EXCLUDED.icmp, ports = EXCLUDED.ports,
				snmp_name = EXCLUDED.snmp_name, snmp_descr = EXCLUDED.snmp_descr, snmp_oid = EXCLUDED.snmp_oid, last_seen = now(), up = true
			RETURNING id, (xmax = 0), host_id`,
			r.ID, h.IP, clipText(h.DNS, 255), h.ICMP, h.Ports, clipText(h.SNMPName, 128), clipText(h.SNMPDescr, 256), clipText(h.SNMPOID, 128)).
			Scan(&foundID, &isNew, &hostID)
		if err != nil {
			return err
		}
		run.Found++
		if isNew {
			run.New++
		}
		if r.AddHosts && hostID == nil {
			added, err := s.addSubnetHost(ctx, r, foundID, h)
			if err != nil {
				s.log.Info("subnetontdekking: host toevoegen mislukt", "rule", r.Name, "ip", h.IP, "err", err)
			} else if added {
				run.Added++
			}
		} else if hostID != nil {
			// A host this rule created and switched off comes back on. Hosts
			// it only linked, or that an admin switched off, stay as they are.
			var name string
			err := s.pool.QueryRow(ctx, `UPDATE mon_hosts h SET enabled = true FROM mon_subnet_found f
				WHERE f.id = $1 AND f.host_id = h.id AND f.host_created AND f.disabled_by_rule AND NOT h.enabled
				RETURNING h.name`, foundID).Scan(&name)
			if err == nil {
				_, _ = s.pool.Exec(ctx, `UPDATE mon_subnet_found SET disabled_by_rule = false WHERE id = $1`, foundID)
				s.audit(ctx, subnetActor, "mon_host", *hostID, EventSubnetHostSwitched,
					map[string]any{"rule": r.Name, "ip": h.IP, "name": name, "enabled": true})
			} else if !errors.Is(err, pgx.ErrNoRows) {
				s.log.Info("subnet discovery: switching a host back on failed", "rule", r.Name, "ip", h.IP, "err", err)
			}
		}
	}
	gone := make([]string, 0)
	rows, err := s.pool.Query(ctx, `SELECT ip FROM mon_subnet_found WHERE rule_id = $1 AND up`, r.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var ip string
		if rows.Scan(&ip) == nil && !seen[ip] {
			gone = append(gone, ip)
		}
	}
	rows.Close()
	if len(gone) > 0 {
		if _, err := s.pool.Exec(ctx, `UPDATE mon_subnet_found SET up = false WHERE rule_id = $1 AND ip = ANY($2)`, r.ID, gone); err != nil {
			return err
		}
	}
	run.Gone = len(gone)
	if r.DisableAfterDays > 0 {
		err = s.disableGoneHosts(ctx, r)
	}
	return err
}

// subnetActor is who a rule acts as in the audit log.
var subnetActor = events.Actor{Type: "system", ID: "subnet-discovery"}

// disableGoneHosts switches off the hosts this rule created whose address
// has not answered for DisableAfterDays. Hosts the rule only linked to are
// never touched, and every switch is recorded as an event.
func (s *Service) disableGoneHosts(ctx context.Context, r SubnetRule) error {
	rows, err := s.pool.Query(ctx, `WITH gone AS (
			UPDATE mon_hosts h SET enabled = false FROM mon_subnet_found f
			WHERE f.rule_id = $1 AND f.host_id = h.id AND f.host_created AND NOT f.up
			  AND f.last_seen < now() - make_interval(days => $2) AND h.enabled
			RETURNING h.id, h.name, f.id AS found_id, f.ip)
		UPDATE mon_subnet_found f SET disabled_by_rule = true FROM gone WHERE f.id = gone.found_id
		RETURNING gone.id, gone.name, gone.ip`, r.ID, r.DisableAfterDays)
	if err != nil {
		return err
	}
	type off struct {
		id       uuid.UUID
		name, ip string
	}
	var done []off
	for rows.Next() {
		var o off
		if err := rows.Scan(&o.id, &o.name, &o.ip); err != nil {
			rows.Close()
			return err
		}
		done = append(done, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, o := range done {
		s.audit(ctx, subnetActor, "mon_host", o.id, EventSubnetHostSwitched,
			map[string]any{"rule": r.Name, "ip": o.ip, "name": o.name, "enabled": false, "days": r.DisableAfterDays})
	}
	return nil
}

// addSubnetHost adds a found address as a host, unless a host with that
// address exists already (then it is only linked).
func (s *Service) addSubnetHost(ctx context.Context, r SubnetRule, foundID uuid.UUID, h SubnetHit) (bool, error) {
	var existing uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT h.id FROM mon_hosts h LEFT JOIN nodes n ON n.id = h.node_id
		WHERE h.address = $1 OR host(n.primary_ip) = $1 LIMIT 1`, h.IP).Scan(&existing)
	if err == nil {
		_, err = s.pool.Exec(ctx, `UPDATE mon_subnet_found SET host_id = $2 WHERE id = $1`, foundID, existing)
		return false, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	in := DeviceInput{Name: subnetHostName(h), Address: h.IP, Proxy: "", Ping: h.ICMP,
		Tags: append(slices.Clone(r.Tags), Tag{Tag: "discovered", Value: r.Name})}
	if r.SNMP != nil && (h.SNMPOID != "" || h.SNMPDescr != "") {
		sn := r.SNMP
		in.SNMP = &SNMPCheck{Version: sn.Version, Community: sn.Community, SecName: sn.SecName, SecLevel: sn.SecLevel,
			AuthProto: sn.AuthProto, AuthPass: sn.AuthPass, PrivProto: sn.PrivProto, PrivPass: sn.PrivPass}
	}
	if !in.Ping && in.SNMP == nil {
		// Only open ports: watch it with ping anyway, the template shows
		// when that does not work.
		in.Ping = true
	}
	actor := subnetActor
	for i := 0; ; i++ {
		d, err := s.AddDevice(ctx, actor, in)
		if err != nil {
			if i < 3 && errors.Is(err, ErrConflict) {
				// The name is taken: add the address.
				in.Name = subnetHostName(h) + "-" + strings.ReplaceAll(h.IP, ".", "-")
				if i > 0 {
					in.Name += "-" + strconv.Itoa(i)
				}
				continue
			}
			return false, err
		}
		if _, err := s.pool.Exec(ctx, `UPDATE mon_subnet_found SET host_id = $2, host_created = true WHERE id = $1`, foundID, d.Host.ID); err != nil {
			return false, err
		}
		s.audit(ctx, actor, "mon_host", d.Host.ID, EventSubnetHostAdded, map[string]any{"rule": r.Name, "ip": h.IP, "name": d.Host.Name})
		return true, nil
	}
}

// subnetHostName names a found device: SNMP name, DNS name, else address.
func subnetHostName(h SubnetHit) string {
	for _, n := range []string{h.SNMPName, h.DNS} {
		n = strings.TrimSpace(n)
		if n != "" && len(n) <= 120 {
			return n
		}
	}
	return h.IP
}

func clipText(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "")
	}
	return s
}

// AddSubnetDevice adds one found address as a host by hand.
func (s *Service) AddSubnetDevice(ctx context.Context, actor events.Actor, foundID uuid.UUID) (SubnetDevice, error) {
	var ruleID uuid.UUID
	var d SubnetHit
	var hostID *uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT rule_id, ip, dns, icmp, ports, snmp_name, snmp_descr, snmp_oid, host_id FROM mon_subnet_found WHERE id = $1`, foundID).
		Scan(&ruleID, &d.IP, &d.DNS, &d.ICMP, &d.Ports, &d.SNMPName, &d.SNMPDescr, &d.SNMPOID, &hostID)
	if err != nil {
		return SubnetDevice{}, dbErr(err)
	}
	if hostID != nil {
		return SubnetDevice{}, invalid("dit adres is al een host")
	}
	r, err := s.subnetRule(ctx, ruleID)
	if err != nil {
		return SubnetDevice{}, err
	}
	if _, err := s.addSubnetHost(ctx, r, foundID, d); err != nil {
		return SubnetDevice{}, err
	}
	s.audit(ctx, actor, "mon_subnet_found", foundID, EventSubnetHostAdded, map[string]any{"rule": r.Name, "ip": d.IP})
	list, err := s.SubnetDevices(ctx, ruleID)
	if err != nil {
		return SubnetDevice{}, err
	}
	for _, x := range list {
		if x.ID == foundID {
			return x, nil
		}
	}
	return SubnetDevice{}, ErrNotFound
}

func init() {
	const c = "clusterforge"
	count := func(where string) builtinFunc {
		return func(r *builtinRun, _ *engHost, params []string) (string, error) {
			name := ""
			if len(params) > 0 {
				name = strings.TrimSpace(params[0])
			}
			hours, err := hoursParam(params[min(1, len(params)):], 24)
			if err != nil {
				return "", err
			}
			var n int
			err = r.s.pool.QueryRow(r.ctx, `SELECT count(*) FROM mon_subnet_found f JOIN mon_subnet_rules r ON r.id = f.rule_id
				WHERE ($1 = '' OR r.name = $1) AND `+where, name, hours.Seconds()).Scan(&n)
			return strconv.Itoa(n), err
		}
	}
	addBuiltin("cf.subnet.new", "cf.subnet.new[<regel>,<uren>]", c, "Adressen die een subnetregel de laatste uren voor het eerst vond (zonder regel: alle regels)", "", "unsigned",
		count(`f.first_seen > now() - make_interval(secs => $2)`))
	addBuiltin("cf.subnet.up", "cf.subnet.up[<regel>]", c, "Adressen die bij de laatste scan van een subnetregel antwoordden", "", "unsigned",
		count(`f.up AND $2 >= 0`))
}
