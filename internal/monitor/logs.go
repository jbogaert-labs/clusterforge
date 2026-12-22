package monitor

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
)

// Logs (step 10, plugin firewall-logs): every proxy keeps the syslog it
// receives in the VictoriaLogs next to it. The server asks all live proxies
// the same LogsQL question over NATS and merges the answers, so it does not
// matter which proxy a firewall sends to, nor that it moved after a
// failover. VictoriaLogs itself is never reachable from outside its node.

// PluginFirewallLogs is the key of the plugin in the catalog.
const PluginFirewallLogs = "firewall-logs"

// QueryLogs runs q on every live proxy and returns the rows of all of them,
// with the errors of the proxies that failed. The rows are not merged.
func (s *Service) QueryLogs(ctx context.Context, q LogQuery) ([]map[string]string, []string, error) {
	nc := s.conn()
	if nc == nil {
		return nil, nil, ErrNoLogStore
	}
	ps, err := s.ListProxies(ctx)
	if err != nil {
		return nil, nil, err
	}
	data, _ := json.Marshal(q)
	var (
		mu   sync.Mutex
		rows []map[string]string
		errs []string
		wg   sync.WaitGroup
		live int
	)
	for _, p := range ps {
		if !p.Alive {
			continue
		}
		live++
		wg.Go(func() {
			c, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			var res LogResult
			msg, err := nc.RequestWithContext(c, SubjectLogs(p.Name), data)
			if err == nil {
				err = json.Unmarshal(msg.Data, &res)
			}
			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, nats.ErrNoResponders):
				errs = append(errs, proxySilent(p.Name).Error())
			case err != nil:
				errs = append(errs, p.Name+": "+err.Error())
			case res.Error != "":
				errs = append(errs, p.Name+": "+res.Error)
			default:
				rows = append(rows, res.Rows...)
			}
		})
	}
	wg.Wait()
	if live == 0 {
		return nil, nil, ErrNoLogStore
	}
	sort.Strings(errs)
	return rows, errs, nil
}

// ErrNoLogStore: no monitoring proxy with log storage is reachable. The
// log pages show an empty list with an explanation, not an error.
var ErrNoLogStore = invalid("geen proxy bereikbaar")

// logsDown is the error of a log item when no proxy could answer.
type logsDown string

func (e logsDown) Error() string { return string(e) }

// FirewallQuery filters the firewall log lines.
type FirewallQuery struct {
	// Window is how far back: 15m, 1h, 6h, 24h, 7d or 30d (default 1h).
	Window    string
	Action    string
	Src       string
	Dst       string
	Port      string
	Interface string
	// Host is the firewall: its syslog host name or the address it sends from.
	Host  string
	Limit int
}

// FirewallView is the firewall log page: the latest lines and what stands out.
type FirewallView struct {
	// NoStore: no proxy with log storage is reachable; the view is empty.
	NoStore  bool                `json:"no_store,omitempty"`
	From     time.Time           `json:"from"`
	To       time.Time           `json:"to"`
	Lines    []map[string]string `json:"lines"`
	Totals   map[string]int64    `json:"totals"`
	Sources  []LogCount          `json:"sources"`
	Dests    []LogCount          `json:"dests"`
	Ports    []LogCount          `json:"ports"`
	Hosts    []LogCount          `json:"hosts"`
	Errors   []string            `json:"errors"`
	Approx   bool                `json:"approx"`
	Receives []SyslogReceiver    `json:"receivers"`
}

// LogCount is one value and how often it was seen.
type LogCount struct {
	Value string `json:"value"`
	Count int64  `json:"count"`
}

// SyslogReceiver is where devices can send their syslog: a live proxy with
// its address and port.
type SyslogReceiver struct {
	Proxy    string `json:"proxy"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Received int64  `json:"received"`
	Dropped  int64  `json:"dropped"`
}

var windows = map[string]time.Duration{"15m": 15 * time.Minute, "1h": time.Hour, "6h": 6 * time.Hour,
	"24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}

// fieldValue is what a filter value may hold: addresses, names, ports.
var fieldValue = regexp.MustCompile(`^[A-Za-z0-9_.:/\-]{1,128}$`)

// exact is a LogsQL exact match on field; the value is checked first.
func exact(field, v string) (string, error) {
	if !fieldValue.MatchString(v) {
		return "", invalid("ongeldige waarde voor %s", field)
	}
	return field + ":=" + strconv.Quote(v), nil
}

// subnet is a LogsQL ipv4_range filter for a CIDR, or an exact match.
func addrFilter(field, v string) (string, error) {
	if p, err := netip.ParsePrefix(v); err == nil && p.Addr().Is4() {
		return field + ":ipv4_range(" + strconv.Quote(p.Masked().String()) + ")", nil
	}
	return exact(field, v)
}

// firewallFilter is the LogsQL filter of q.
func firewallFilter(q FirewallQuery) (string, error) {
	parts := []string{"kind:=firewall"}
	add := func(f string, err error) error {
		if err == nil {
			parts = append(parts, f)
		}
		return err
	}
	if q.Action != "" {
		switch q.Action {
		case "block", "pass", "reject":
		default:
			return "", invalid("onbekende actie: %s", q.Action)
		}
		parts = append(parts, "action:="+q.Action)
	}
	if q.Src != "" {
		if err := add(addrFilter("src", q.Src)); err != nil {
			return "", err
		}
	}
	if q.Dst != "" {
		if err := add(addrFilter("dst", q.Dst)); err != nil {
			return "", err
		}
	}
	if q.Port != "" {
		if n, err := strconv.Atoi(q.Port); err != nil || n < 1 || n > 65535 {
			return "", invalid("ongeldige poort: %s", q.Port)
		}
		parts = append(parts, "dst_port:="+q.Port)
	}
	if q.Interface != "" {
		if err := add(exact("interface", q.Interface)); err != nil {
			return "", err
		}
	}
	if q.Host != "" {
		h, err := exact("host", q.Host)
		if err != nil {
			return "", err
		}
		sd, _ := exact("sender", q.Host)
		parts = append(parts, "("+h+" OR "+sd+")")
	}
	return strings.Join(parts, " "), nil
}

// FirewallLogs reads the firewall page: the latest lines, the totals per
// action and the top sources, destinations, ports and firewalls.
func (s *Service) FirewallLogs(ctx context.Context, q FirewallQuery) (FirewallView, error) {
	win, ok := windows[cmp.Or(q.Window, "1h")]
	if !ok {
		return FirewallView{}, invalid("onbekend venster: %s", q.Window)
	}
	filter, err := firewallFilter(q)
	if err != nil {
		return FirewallView{}, err
	}
	limit := q.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	now := time.Now().UTC()
	v := FirewallView{From: now.Add(-win), To: now, Lines: []map[string]string{}, Totals: map[string]int64{},
		Sources: []LogCount{}, Dests: []LogCount{}, Ports: []LogCount{}, Hosts: []LogCount{}, Errors: []string{},
		Receives: []SyslogReceiver{}}
	ps, err := s.ListProxies(ctx)
	if err != nil {
		return v, err
	}
	for _, p := range ps {
		if p.Alive && p.Stats.SyslogPort > 0 {
			v.Receives = append(v.Receives, SyslogReceiver{Proxy: p.Name, Address: p.Address, Port: p.Stats.SyslogPort,
				Received: p.Stats.SyslogReceived, Dropped: p.Stats.SyslogDropped})
		}
	}
	type part struct {
		query string
		limit int
		into  func(rows []map[string]string)
	}
	top := func(field string, dst *[]LogCount) part {
		return part{
			query: fmt.Sprintf("%s | stats by (%s) count() hits | sort by (hits desc) | limit 25", filter, field),
			limit: 25,
			into:  func(rows []map[string]string) { *dst = sumCounts(rows, field, 10) },
		}
	}
	parts := []part{
		{query: filter + " | sort by (_time desc) | limit " + strconv.Itoa(limit), limit: limit, into: func(rows []map[string]string) {
			sort.SliceStable(rows, func(i, j int) bool { return rows[i]["_time"] > rows[j]["_time"] })
			if len(rows) > limit {
				rows = rows[:limit]
			}
			v.Lines = rows
		}},
		{query: filter + " | stats by (action) count() hits", limit: 10, into: func(rows []map[string]string) {
			for _, c := range sumCounts(rows, "action", 10) {
				v.Totals[c.Value] = c.Count
			}
		}},
		top("src", &v.Sources), top("dst", &v.Dests), top("dst_port", &v.Ports), top("host", &v.Hosts),
	}
	errSeen := map[string]bool{}
	for _, p := range parts {
		rows, errs, err := s.QueryLogs(ctx, LogQuery{Query: p.query, Start: v.From, End: v.To, Limit: p.limit})
		if errors.Is(err, ErrNoLogStore) {
			v.NoStore = true
			return v, nil
		}
		if err != nil {
			return v, err
		}
		for _, e := range errs {
			if !errSeen[e] {
				errSeen[e] = true
				v.Errors = append(v.Errors, e)
			}
		}
		p.into(rows)
	}
	// Each proxy gives its own top 25; summed they are exact only when a
	// single proxy got the lines.
	v.Approx = len(v.Receives) > 1
	return v, nil
}

// sumCounts adds the hits of rows with the same field value (one row per
// proxy) and keeps the n largest.
func sumCounts(rows []map[string]string, field string, n int) []LogCount {
	sum := map[string]int64{}
	for _, r := range rows {
		h, _ := strconv.ParseInt(r["hits"], 10, 64)
		sum[r[field]] += h
	}
	out := make([]LogCount, 0, len(sum))
	for k, c := range sum {
		if k == "" {
			continue
		}
		out = append(out, LogCount{Value: k, Count: c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Value < out[j].Value
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// errNoLogs is the answer of the log items when the server has no NATS.
var errNoLogs = errors.New("geen proxy bereikbaar voor de logs")

// logsCount is one cached log question of a tick.
type logsCount struct {
	rows []map[string]string
	err  error
}

// logRows runs query over the last d on all proxies, once per tick.
func (r *builtinRun) logRows(query string, d time.Duration) ([]map[string]string, error) {
	key := d.String() + "|" + query
	r.mu.Lock()
	if c, ok := r.logs[key]; ok {
		r.mu.Unlock()
		return c.rows, c.err
	}
	r.mu.Unlock()
	if r.s.conn() == nil {
		return nil, errNoLogs
	}
	rows, errs, err := r.s.QueryLogs(r.ctx, LogQuery{Query: query, Start: r.now.Add(-d), End: r.now, Limit: 1000})
	if err == nil && len(rows) == 0 && len(errs) > 0 {
		// Every proxy failed: no value rather than a false 0.
		err = logsDown(errs[0])
	}
	r.mu.Lock()
	if r.logs == nil {
		r.logs = map[string]logsCount{}
	}
	r.logs[key] = logsCount{rows, err}
	r.mu.Unlock()
	return rows, err
}

// hostLogFilter matches the lines a host sent: by the address it sends
// from, or by its syslog name (the node name, with or without domain).
func hostLogFilter(h *engHost) (string, error) {
	var or []string
	if h.address != "" && fieldValue.MatchString(h.address) {
		or = append(or, "sender:="+strconv.Quote(h.address))
	}
	if h.name != "" && fieldValue.MatchString(h.name) {
		or = append(or, "host:~"+strconv.Quote("(?i)^"+regexp.QuoteMeta(h.name)+`(\.|$)`))
	}
	if len(or) == 0 {
		return "", errors.New("host heeft geen naam of adres voor de logs")
	}
	return "(" + strings.Join(or, " OR ") + ")", nil
}

// fwParams reads [<action>,<seconds>]: default block and 300 seconds.
func fwParams(params []string) (string, time.Duration, error) {
	action := "block"
	if len(params) > 0 && params[0] != "" {
		action = params[0]
	}
	switch action {
	case "block", "pass", "reject", "all":
	default:
		return "", 0, fmt.Errorf("onbekende actie: %s", action)
	}
	d := 300 * time.Second
	if len(params) > 1 && params[1] != "" {
		n, err := strconv.Atoi(params[1])
		if err != nil || n < 60 || n > 86400 {
			return "", 0, errors.New("venster moet tussen 60 en 86400 seconden liggen")
		}
		d = time.Duration(n) * time.Second
	}
	return action, d, nil
}

func fwBase(h *engHost, action string) (string, error) {
	hf, err := hostLogFilter(h)
	if err != nil {
		return "", err
	}
	q := "kind:=firewall " + hf
	if action != "all" {
		q += " action:=" + action
	}
	return q, nil
}

// fwCount: firewall log lines of this host with the action in the window.
func fwCount(r *builtinRun, h *engHost, params []string) (string, error) {
	action, d, err := fwParams(params)
	if err != nil {
		return "", err
	}
	q, err := fwBase(h, action)
	if err != nil {
		return "", err
	}
	rows, err := r.logRows(q+" | stats count() hits", d)
	if err != nil {
		return "", err
	}
	var n int64
	for _, row := range rows {
		c, _ := strconv.ParseInt(row["hits"], 10, 64)
		n += c
	}
	return strconv.FormatInt(n, 10), nil
}

// fwSrcMax: the most lines from one source address in the window, to see
// a scan or a client that keeps knocking.
func fwSrcMax(r *builtinRun, h *engHost, params []string) (string, error) {
	action, d, err := fwParams(params)
	if err != nil {
		return "", err
	}
	q, err := fwBase(h, action)
	if err != nil {
		return "", err
	}
	rows, err := r.logRows(q+" | stats by (src) count() hits | sort by (hits desc) | limit 50", d)
	if err != nil {
		return "", err
	}
	top := sumCounts(rows, "src", 1)
	if len(top) == 0 {
		return "0", nil
	}
	return strconv.FormatInt(top[0].Count, 10), nil
}

// fwDstPorts: the most different destination ports one source tried in
// the window (a port scan).
func fwDstPorts(r *builtinRun, h *engHost, params []string) (string, error) {
	action, d, err := fwParams(params)
	if err != nil {
		return "", err
	}
	q, err := fwBase(h, action)
	if err != nil {
		return "", err
	}
	rows, err := r.logRows(q+" | stats by (src) count_uniq(dst_port) hits | sort by (hits desc) | limit 50", d)
	if err != nil {
		return "", err
	}
	var best int64
	for _, row := range rows {
		if c, _ := strconv.ParseInt(row["hits"], 10, 64); c > best {
			best = c
		}
	}
	return strconv.FormatInt(best, 10), nil
}

func init() {
	const g = "firewall-logs"
	addBuiltin("fw.count", "fw.count[<actie>,<seconden>]", g, "Regels in het firewall-log van deze host met die actie (block, pass, reject of all; standaard block) in het venster (standaard 300 s)", "", "unsigned", fwCount)
	addBuiltin("fw.src.max", "fw.src.max[<actie>,<seconden>]", g, "Meeste regels van één bronadres in het venster", "", "unsigned", fwSrcMax)
	addBuiltin("fw.dst.ports", "fw.dst.ports[<actie>,<seconden>]", g, "Meeste verschillende doelpoorten die één bronadres probeerde in het venster (poortscan)", "", "unsigned", fwDstPorts)
}
