package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Compatible API: a JSON-RPC 2.0 subset with the method names, parameters
// and field names of the Zabbix API, so existing dashboards, scripts and
// integrations (for example a Grafana data source) keep working when they
// point at ClusterForge. It reads hosts, groups, templates, items, history,
// triggers, problems, events and maintenance windows, and can acknowledge
// and close problems. It is not a full implementation: unknown methods
// answer "Method not found" and unsupported parameters are ignored.
//
// Identifiers are ClusterForge UUIDs as strings. Items and triggers exist
// per template in ClusterForge but per host in the compatible API, so their
// ids are derived from the host id and the item key or trigger id.

// CompatVersion is the API version the compatible API reports.
const CompatVersion = "7.0.0"

// Error codes of the compatible API.
const (
	CompatParseError     = -32700
	CompatInvalidRequest = -32600
	CompatMethodNotFound = -32601
	CompatInvalidParams  = -32602
	CompatAppError       = -32500
)

// CompatError is a JSON-RPC error.
type CompatError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data"`
}

func (e *CompatError) Error() string { return e.Message + " " + e.Data }

func compatParams(data string) *CompatError {
	return &CompatError{Code: CompatInvalidParams, Message: "Invalid params.", Data: data}
}

func compatApp(data string) *CompatError {
	return &CompatError{Code: CompatAppError, Message: "Application error.", Data: data}
}

// CompatCaller is who calls the compatible API: an API token.
type CompatCaller struct {
	Actor events.Actor
	// Name is shown as who acknowledged a problem.
	Name string
	// CanAck allows event.acknowledge.
	CanAck bool
	// Scope limits the hosts and problems the caller sees and may
	// acknowledge; nil is everything.
	Scope *Scope
}

// compatNS is the namespace for derived ids.
var compatNS = uuid.MustParse("5d0b5a52-8f1e-4c55-9a5e-7c1f0f2b6a10")

func compatItemID(host uuid.UUID, key string) string {
	return uuid.NewSHA1(host, []byte("item:"+key)).String()
}

func compatTriggerID(host, trigger uuid.UUID) string {
	return uuid.NewSHA1(host, append([]byte("trigger:"), trigger[:]...)).String()
}

var compatNoClusterGroup = uuid.NewSHA1(compatNS, []byte("group:none"))

// compatQuery holds the common get parameters.
type compatQuery struct {
	Output      json.RawMessage            `json:"output"`
	Filter      map[string]json.RawMessage `json:"filter"`
	Search      map[string]json.RawMessage `json:"search"`
	Limit       any                        `json:"limit"`
	CountOutput bool                       `json:"countOutput"`
	SortField   json.RawMessage            `json:"sortfield"`
	SortOrder   json.RawMessage            `json:"sortorder"`

	HostIDs     json.RawMessage `json:"hostids"`
	GroupIDs    json.RawMessage `json:"groupids"`
	ItemIDs     json.RawMessage `json:"itemids"`
	TriggerIDs  json.RawMessage `json:"triggerids"`
	TemplateIDs json.RawMessage `json:"templateids"`
	EventIDs    json.RawMessage `json:"eventids"`
	ObjectIDs   json.RawMessage `json:"objectids"`
	MaintIDs    json.RawMessage `json:"maintenanceids"`
	Severities  json.RawMessage `json:"severities"`

	SelectGroups     json.RawMessage `json:"selectGroups"`
	SelectHostGroups json.RawMessage `json:"selectHostGroups"`
	SelectHosts      json.RawMessage `json:"selectHosts"`
	SelectTags       json.RawMessage `json:"selectTags"`
	SelectInventory  json.RawMessage `json:"selectInventory"`
	SelectInterfaces json.RawMessage `json:"selectInterfaces"`
	SelectAcks       json.RawMessage `json:"selectAcknowledges"`
	SelectTemplates  json.RawMessage `json:"selectParentTemplates"`

	TimeFrom    any   `json:"time_from"`
	TimeTill    any   `json:"time_till"`
	Recent      bool  `json:"recent"`
	OnlyTrue    bool  `json:"only_true"`
	MinSeverity any   `json:"min_severity"`
	Ack         *bool `json:"acknowledged"`
	MonitoredOn bool  `json:"monitored"`

	// scope is that of the caller.
	scope *Scope
}

// strList reads a parameter that is a string, a number or a list of them.
func strList(raw json.RawMessage) ([]string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, false
	}
	var list []any
	if err := json.Unmarshal(raw, &list); err != nil {
		var one any
		if json.Unmarshal(raw, &one) != nil {
			return nil, false
		}
		list = []any{one}
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		out = append(out, anyString(v))
	}
	return out, true
}

func anyString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "1"
		}
		return "0"
	case nil:
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func anyInt(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		return int64(x), true
	case string:
		n, err := strconv.ParseInt(x, 10, 64)
		return n, err == nil
	}
	return 0, false
}

func set(list []string) map[string]bool {
	m := make(map[string]bool, len(list))
	for _, v := range list {
		m[v] = true
	}
	return m
}

// wanted says whether a select parameter asks for something.
func wanted(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null" && s != "false" && s != `""` && s != "[]"
}

// matches applies filter (exact, any of a list) and search (case-insensitive
// substring) to an object.
func (q *compatQuery) matches(obj map[string]any) bool {
	for field, raw := range q.Filter {
		want, ok := strList(raw)
		if !ok {
			continue
		}
		v, present := obj[field]
		if !present {
			continue
		}
		if !slices.Contains(want, anyString(v)) {
			return false
		}
	}
	for field, raw := range q.Search {
		want, ok := strList(raw)
		if !ok {
			continue
		}
		v, present := obj[field]
		if !present {
			continue
		}
		have := strings.ToLower(anyString(v))
		hit := false
		for _, w := range want {
			w = strings.ToLower(strings.Trim(w, "*"))
			if strings.Contains(have, w) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	return true
}

// finish applies sorting, limit, output and countOutput.
func (q *compatQuery) finish(list []map[string]any, keep ...string) any {
	if q.CountOutput {
		return strconv.Itoa(len(list))
	}
	if fields, ok := strList(q.SortField); ok && len(fields) > 0 {
		orders, _ := strList(q.SortOrder)
		sort.SliceStable(list, func(i, j int) bool {
			for n, f := range fields {
				a, b := anyString(list[i][f]), anyString(list[j][f])
				if a == b {
					continue
				}
				less := a < b
				if fa, errA := strconv.ParseFloat(a, 64); errA == nil {
					if fb, errB := strconv.ParseFloat(b, 64); errB == nil {
						less = fa < fb
					}
				}
				if n < len(orders) && strings.EqualFold(orders[n], "DESC") || n >= len(orders) && len(orders) == 1 && strings.EqualFold(orders[0], "DESC") {
					return !less
				}
				return less
			}
			return false
		})
	}
	if n, ok := anyInt(q.Limit); ok && n > 0 && int(n) < len(list) {
		list = list[:n]
	}
	out := strings.TrimSpace(string(q.Output))
	if out == "" || out == `"extend"` || out == "null" {
		return list
	}
	fields, ok := strList(q.Output)
	if !ok {
		return list
	}
	if len(fields) == 1 && fields[0] == "count" {
		return strconv.Itoa(len(list))
	}
	keepSet := set(append(fields, keep...))
	for _, obj := range list {
		for k := range obj {
			if !keepSet[k] {
				delete(obj, k)
			}
		}
	}
	return list
}

func unix(t time.Time) string {
	if t.IsZero() {
		return "0"
	}
	return strconv.FormatInt(t.Unix(), 10)
}

// compatTypes are the item type numbers of the compatible API.
var compatTypes = map[string]string{
	"agent": "0", "trap": "2", "simple": "3", "builtin": "5", "cluster": "5", "syslog": "2", "log": "7",
	"odbc": "11", "ipmi": "12", "ssh": "13", "telnet": "14", "calculated": "15", "jmx": "16",
	"dependent": "18", "http": "19", "snmp": "20", "script": "21",
}

// compatValueTypes are the value type numbers of the compatible API.
var compatValueTypes = map[string]string{"float": "0", "char": "1", "log": "2", "unsigned": "3", "text": "4"}

// CompatCall answers one call of the compatible API.
func (s *Service) CompatCall(ctx context.Context, caller CompatCaller, method string, params json.RawMessage) (any, error) {
	q := compatQuery{scope: caller.Scope}
	if m := strings.TrimSpace(string(params)); m != "" && m != "null" && m != "[]" {
		if err := json.Unmarshal(params, &q); err != nil && method != "event.acknowledge" {
			return nil, compatParams("params must be an object: " + err.Error())
		}
	}
	switch method {
	case "apiinfo.version":
		return CompatVersion, nil
	case "user.login":
		return nil, compatApp("sign-in with a password is not supported; send an API token as \"Authorization: Bearer <token>\"")
	case "user.logout":
		return true, nil
	case "user.checkAuthentication":
		return map[string]any{"userid": caller.Actor.ID, "username": caller.Name, "type": "1"}, nil
	case "hostgroup.get":
		return s.compatGroups(ctx, &q)
	case "host.get":
		return s.compatHosts(ctx, &q)
	case "template.get":
		return s.compatTemplates(ctx, &q)
	case "item.get":
		return s.compatItems(ctx, &q)
	case "history.get":
		return s.compatHistory(ctx, &q)
	case "trigger.get":
		return s.compatTriggers(ctx, &q)
	case "problem.get":
		return s.compatProblems(ctx, &q, false)
	case "event.get":
		return s.compatProblems(ctx, &q, true)
	case "maintenance.get":
		return s.compatMaintenances(ctx, &q)
	case "event.acknowledge":
		if !caller.CanAck {
			return nil, &CompatError{Code: CompatAppError, Message: "No permissions to referred object or it does not exist!", Data: "the API token lacks the scope monitor.ack"}
		}
		return s.compatAcknowledge(ctx, caller, params)
	}
	return nil, &CompatError{Code: CompatMethodNotFound, Message: "Method not found.", Data: "Incorrect method \"" + method + "\"."}
}

// --- groups and hosts ----------------------------------------------------------

func hostGroup(h Host) (string, string) {
	if h.ClusterID != nil {
		return h.ClusterID.String(), h.ClusterName
	}
	return compatNoClusterGroup.String(), "Hosts without cluster"
}

func (s *Service) compatGroups(ctx context.Context, q *compatQuery) (any, error) {
	hosts, err := s.HostsIn(ctx, q.scope)
	if err != nil {
		return nil, err
	}
	ids, byID := filterIDs(q.GroupIDs)
	hostIDs, byHost := filterIDs(q.HostIDs)
	groups := map[string]map[string]any{}
	order := []string{}
	for _, h := range hosts {
		if byHost && !hostIDs[h.ID.String()] {
			continue
		}
		id, name := hostGroup(h)
		g, ok := groups[id]
		if !ok {
			g = map[string]any{"groupid": id, "name": name, "flags": "0", "uuid": strings.ReplaceAll(id, "-", ""), "hosts": []map[string]any{}}
			groups[id] = g
			order = append(order, id)
		}
		g["hosts"] = append(g["hosts"].([]map[string]any), map[string]any{"hostid": h.ID.String(), "host": h.Name, "name": h.Name})
	}
	out := []map[string]any{}
	for _, id := range order {
		g := groups[id]
		if byID && !ids[id] {
			continue
		}
		if !wanted(q.SelectHosts) {
			delete(g, "hosts")
		}
		if q.matches(g) {
			out = append(out, g)
		}
	}
	return q.finish(out, "hosts"), nil
}

func filterIDs(raw json.RawMessage) (map[string]bool, bool) {
	list, ok := strList(raw)
	if !ok {
		return nil, false
	}
	return set(list), true
}

func (s *Service) compatHosts(ctx context.Context, q *compatQuery) (any, error) {
	hosts, err := s.HostsIn(ctx, q.scope)
	if err != nil {
		return nil, err
	}
	ids, byID := filterIDs(q.HostIDs)
	groups, byGroup := filterIDs(q.GroupIDs)
	tpls, byTpl := filterIDs(q.TemplateIDs)
	var inv map[uuid.UUID]HostInventory
	if wanted(q.SelectInventory) {
		list, err := s.Inventory(ctx, nil)
		if err != nil {
			return nil, err
		}
		inv = map[uuid.UUID]HostInventory{}
		for _, hi := range list {
			inv[hi.HostID] = hi
		}
	}
	var tplIDs map[string]string
	if byTpl || wanted(q.SelectTemplates) {
		list, err := s.ListTemplates(ctx)
		if err != nil {
			return nil, err
		}
		tplIDs = map[string]string{}
		for _, t := range list {
			tplIDs[t.Name] = t.ID.String()
		}
	}
	maint, err := s.activeMaintenance(ctx)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, h := range hosts {
		if byID && !ids[h.ID.String()] {
			continue
		}
		gid, gname := hostGroup(h)
		if byGroup && !groups[gid] {
			continue
		}
		if q.MonitoredOn && !h.Enabled {
			continue
		}
		if byTpl && !slices.ContainsFunc(h.Templates, func(n string) bool { return tpls[tplIDs[n]] }) {
			continue
		}
		status := "0"
		if !h.Enabled {
			status = "1"
		}
		obj := map[string]any{
			"hostid": h.ID.String(), "host": h.Name, "name": h.Name, "status": status, "description": "",
			"flags": "0", "inventory_mode": "1", "maintenance_status": "0", "maintenance_type": "0", "maintenanceid": "0",
			"proxyid": "0", "monitored_by": "0", "active_available": "0",
		}
		if m, ok := maint[h.ID]; ok {
			obj["maintenance_status"], obj["maintenanceid"] = "1", m.ID.String()
			if !m.Collect {
				obj["maintenance_type"] = "1"
			}
		}
		if !q.matches(obj) {
			continue
		}
		if wanted(q.SelectGroups) || wanted(q.SelectHostGroups) {
			g := []map[string]any{{"groupid": gid, "name": gname}}
			obj["groups"], obj["hostgroups"] = g, g
		}
		if wanted(q.SelectTags) {
			tags := []map[string]any{}
			for _, t := range h.Tags {
				tags = append(tags, map[string]any{"tag": t.Tag, "value": t.Value})
			}
			obj["tags"] = tags
		}
		if wanted(q.SelectInterfaces) {
			obj["interfaces"] = []map[string]any{{"interfaceid": h.ID.String(), "hostid": h.ID.String(), "main": "1", "type": "1",
				"useip": "1", "ip": h.Address, "dns": "", "port": "10050", "available": "0"}}
		}
		if wanted(q.SelectTemplates) {
			list := []map[string]any{}
			for _, n := range h.Templates {
				list = append(list, map[string]any{"templateid": tplIDs[n], "host": n, "name": n})
			}
			obj["parentTemplates"] = list
		}
		if inv != nil {
			fields := map[string]any{}
			if hi, ok := inv[h.ID]; ok {
				for k, v := range hi.Fields {
					fields[k] = v
				}
				obj["inventory_mode"] = map[string]string{"disabled": "-1", "manual": "0", "automatic": "1"}[hi.Mode]
			}
			obj["inventory"] = fields
		}
		out = append(out, obj)
	}
	return q.finish(out, "groups", "hostgroups", "tags", "interfaces", "parentTemplates", "inventory"), nil
}

// activeMaintenance gives, per host, a maintenance window that is on now.
func (s *Service) activeMaintenance(ctx context.Context) (map[uuid.UUID]Maintenance, error) {
	list, err := s.Maintenances(ctx)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]Maintenance{}
	var hosts []Host
	for _, m := range list {
		if !m.Active {
			continue
		}
		if hosts == nil && (len(m.ClusterIDs) > 0 || len(m.HostTags) > 0) {
			if hosts, err = s.ListHosts(ctx); err != nil {
				return nil, err
			}
		}
		for _, id := range m.HostIDs {
			out[id] = m
		}
		for _, h := range hosts {
			if h.ClusterID != nil && slices.Contains(m.ClusterIDs, *h.ClusterID) {
				out[h.ID] = m
			}
			for _, want := range m.HostTags {
				if slices.ContainsFunc(h.Tags, func(t Tag) bool {
					return strings.EqualFold(t.Tag, want.Tag) && (want.Value == "" || t.Value == want.Value)
				}) {
					out[h.ID] = m
				}
			}
		}
	}
	return out, nil
}

func (s *Service) compatTemplates(ctx context.Context, q *compatQuery) (any, error) {
	list, err := s.ListTemplates(ctx)
	if err != nil {
		return nil, err
	}
	ids, byID := filterIDs(q.TemplateIDs)
	var onHosts map[string]bool
	if hostIDs, byHost := filterIDs(q.HostIDs); byHost || q.scope.Restricted() {
		hosts, err := s.HostsIn(ctx, q.scope)
		if err != nil {
			return nil, err
		}
		onHosts = map[string]bool{}
		for _, h := range hosts {
			if !byHost || hostIDs[h.ID.String()] {
				for _, n := range h.Templates {
					onHosts[n] = true
				}
			}
		}
	}
	out := []map[string]any{}
	for _, t := range list {
		if byID && !ids[t.ID.String()] {
			continue
		}
		if onHosts != nil && !onHosts[t.Name] {
			continue
		}
		obj := map[string]any{"templateid": t.ID.String(), "host": t.Name, "name": t.Name, "description": t.Description,
			"uuid": strings.ReplaceAll(t.ID.String(), "-", ""), "vendor_name": "", "vendor_version": t.Version}
		if wanted(q.SelectTags) {
			tags := []map[string]any{}
			for _, tg := range t.Tags {
				tags = append(tags, map[string]any{"tag": tg.Tag, "value": tg.Value})
			}
			obj["tags"] = tags
		}
		if q.matches(obj) {
			out = append(out, obj)
		}
	}
	return q.finish(out, "tags"), nil
}

// --- items and history ------------------------------------------------------------

type compatItem struct {
	host *engHost
	item *engItem
	id   string
}

// compatItemList gives the items of the hosts in the query, sorted by host
// and key.
func (s *Service) compatItemList(ctx context.Context, sc *Scope, hostFilter map[string]bool) (*engConfig, []compatItem, error) {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return nil, nil, err
	}
	var out []compatItem
	for _, h := range cfg.hosts {
		if h.isCluster || !sc.allowsEngine(h) || (hostFilter != nil && !hostFilter[h.id.String()]) {
			continue
		}
		hi := cfg.hostItems(h)
		keys := make([]string, 0, len(hi.byKey))
		for k := range hi.byKey {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = append(out, compatItem{host: h, item: hi.byKey[k], id: compatItemID(h.id, k)})
		}
	}
	return cfg, out, nil
}

func (s *Service) compatItems(ctx context.Context, q *compatQuery) (any, error) {
	hostIDs, byHost := filterIDs(q.HostIDs)
	if !byHost {
		hostIDs = nil
	}
	_, items, err := s.compatItemList(ctx, q.scope, hostIDs)
	if err != nil {
		return nil, err
	}
	ids, byID := filterIDs(q.ItemIDs)
	type last struct {
		value, errText string
		clock          time.Time
	}
	values := map[itemRef]last{}
	rows, err := s.pool.Query(ctx, `SELECT host_id, key, value, error, clock FROM mon_item_values`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var ref itemRef
		var l last
		if err := rows.Scan(&ref.host, &ref.key, &l.value, &l.errText, &l.clock); err != nil {
			rows.Close()
			return nil, err
		}
		values[ref] = l
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, ci := range items {
		if byID && !ids[ci.id] {
			continue
		}
		it := ci.item
		l := values[itemRef{ci.host.id, it.key}]
		state := "0"
		if l.errText != "" {
			state = "1"
		}
		name := it.name
		if name == "" {
			name = it.key
		}
		typ := compatTypes[it.typ]
		if typ == "" {
			typ = "0"
		}
		vt := compatValueTypes[it.valueType]
		if vt == "" {
			vt = "0"
		}
		obj := map[string]any{
			"itemid": ci.id, "hostid": ci.host.id.String(), "name": name, "key_": it.key, "type": typ, "value_type": vt,
			"units": it.units, "delay": it.delay, "status": "0", "state": state, "error": l.errText, "flags": "0",
			"lastvalue": l.value, "lastclock": unix(l.clock), "lastns": "0", "prevvalue": "",
		}
		if it.templateID != nil {
			obj["templateid"] = it.id.String()
		} else {
			obj["templateid"] = "0"
		}
		if !q.matches(obj) {
			continue
		}
		if wanted(q.SelectHosts) {
			obj["hosts"] = []map[string]any{{"hostid": ci.host.id.String(), "host": ci.host.name, "name": ci.host.name}}
		}
		if wanted(q.SelectTags) {
			obj["tags"] = []map[string]any{}
		}
		out = append(out, obj)
	}
	return q.finish(out, "hosts", "tags"), nil
}

// maxCompatHistory bounds the values history.get returns.
const maxCompatHistory = 10000

func (s *Service) compatHistory(ctx context.Context, q *compatQuery) (any, error) {
	ids, byID := filterIDs(q.ItemIDs)
	if !byID {
		return nil, compatParams("itemids is required")
	}
	hostIDs, byHost := filterIDs(q.HostIDs)
	if !byHost {
		hostIDs = nil
	}
	_, items, err := s.compatItemList(ctx, q.scope, hostIDs)
	if err != nil {
		return nil, err
	}
	till := time.Now()
	if n, ok := anyInt(q.TimeTill); ok {
		till = time.Unix(n, 0)
	}
	from := till.Add(-time.Hour)
	if n, ok := anyInt(q.TimeFrom); ok {
		from = time.Unix(n, 0)
	}
	if !from.Before(till) {
		return nil, compatParams("time_from must be before time_till")
	}
	limit := int64(maxCompatHistory)
	if n, ok := anyInt(q.Limit); ok && n > 0 && n < limit {
		limit = n
	}
	// One point per minute at most; longer ranges are thinned so that
	// a query never asks for more than maxCompatHistory points.
	step := time.Minute
	if span := till.Sub(from); span/step > maxCompatHistory {
		step = span / maxCompatHistory
	}
	out := []map[string]any{}
	for _, ci := range items {
		if !ids[ci.id] {
			continue
		}
		pts, err := s.compatSeries(ctx, ci.host.id, ci.item.key, from, till, step)
		if err != nil {
			return nil, compatApp(err.Error())
		}
		for _, p := range pts {
			out = append(out, map[string]any{"itemid": ci.id, "clock": unix(p.at), "value": p.value, "ns": "0"})
		}
	}
	desc := false
	if orders, ok := strList(q.SortOrder); ok && len(orders) > 0 && strings.EqualFold(orders[0], "DESC") {
		desc = true
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := strconv.ParseInt(out[i]["clock"].(string), 10, 64)
		b, _ := strconv.ParseInt(out[j]["clock"].(string), 10, 64)
		if desc {
			return a > b
		}
		return a < b
	})
	if int64(len(out)) > limit {
		out = out[:limit]
	}
	q.Limit, q.SortField = nil, nil
	return q.finish(out), nil
}

type compatPoint struct {
	at    time.Time
	value string
}

// compatSeries gives the stored values of an item in a range: numbers from
// VictoriaMetrics, and for text items only the last value when it falls
// in the range.
func (s *Service) compatSeries(ctx context.Context, host uuid.UUID, key string, from, till time.Time, step time.Duration) ([]compatPoint, error) {
	var out []compatPoint
	if s.metrics != nil && s.metrics.Enabled() {
		sel := valueMetric + `{host_id="` + host.String() + `",key=` + strconv.Quote(key) + `}`
		expr := `last_over_time(` + sel + `[` + strconv.FormatInt(int64(step/time.Second), 10) + `s])`
		qctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		res, err := s.metrics.Range(qctx, expr, from, till, step)
		cancel()
		if err != nil {
			return nil, err
		}
		if len(res) > 0 {
			for _, p := range res[0].Points {
				out = append(out, compatPoint{at: time.Unix(p.T, 0), value: strconv.FormatFloat(p.V, 'f', -1, 64)})
			}
			return out, nil
		}
	}
	var v string
	var clock time.Time
	err := s.pool.QueryRow(ctx, `SELECT value, clock FROM mon_item_values WHERE host_id = $1 AND key = $2 AND error = ''`, host, key).Scan(&v, &clock)
	if err == nil && !clock.Before(from) && !clock.After(till) {
		out = append(out, compatPoint{at: clock, value: v})
	}
	return out, nil
}

// --- triggers, problems and events -----------------------------------------------

func (s *Service) compatTriggers(ctx context.Context, q *compatQuery) (any, error) {
	hostIDs, byHost := filterIDs(q.HostIDs)
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return nil, err
	}
	open, err := s.ListProblems(ctx, false, 1000)
	if err != nil {
		return nil, err
	}
	type openKey struct{ trigger, host uuid.UUID }
	opened := map[openKey]Problem{}
	for _, p := range open {
		if p.TriggerID != nil && p.HostID != nil {
			opened[openKey{*p.TriggerID, *p.HostID}] = p
		}
	}
	ids, byID := filterIDs(q.TriggerIDs)
	minSev, hasMin := anyInt(q.MinSeverity)
	out := []map[string]any{}
	for _, h := range cfg.hosts {
		if h.isCluster || !q.scope.allowsEngine(h) || (byHost && !hostIDs[h.id.String()]) {
			continue
		}
		for _, t := range cfg.triggers {
			if t.scope == "cluster" || !applies(h, t.templateID, t.hostID) {
				continue
			}
			id := compatTriggerID(h.id, t.id)
			if byID && !ids[id] {
				continue
			}
			if hasMin && int64(t.severity) < minSev {
				continue
			}
			p, isOpen := opened[openKey{t.id, h.id}]
			if q.OnlyTrue && !isOpen {
				continue
			}
			value, last := "0", time.Time{}
			if isOpen {
				value, last = "1", p.OpenedAt
			}
			expr, recovery := t.exprSrc, t.recoverySrc
			obj := map[string]any{
				"triggerid": id, "description": t.name, "expression": expr, "recovery_expression": recovery,
				"priority": strconv.Itoa(t.severity), "value": value, "status": "0", "state": "0", "lastchange": unix(last),
				"manual_close": boolString(t.manualClose), "comments": "", "flags": "0", "error": "",
			}
			if !q.matches(obj) {
				continue
			}
			if wanted(q.SelectHosts) {
				obj["hosts"] = []map[string]any{{"hostid": h.id.String(), "host": h.name, "name": h.name}}
			}
			out = append(out, obj)
		}
	}
	return q.finish(out, "hosts"), nil
}

// problemsOfClusters is the condition that limits problems p to the clusters
// in parameter n: those of their nodes and of the clusters themselves.
func problemsOfClusters(n int) string {
	ids := "ANY($" + strconv.Itoa(n) + "::uuid[])"
	return ` AND (p.host_id IN (SELECT sh.id FROM mon_hosts sh JOIN nodes sn ON sn.id = sh.node_id WHERE sn.cluster_id = ` + ids + `)
		OR (p.host_id IS NULL AND p.cluster_id = ` + ids + `))`
}

// within says whether a maintenance window covers one of the hosts, and
// gives it with only those of its hosts.
func (m Maintenance) within(hosts []Host) (Maintenance, bool) {
	covered := false
	ids := []uuid.UUID{}
	for _, h := range hosts {
		switch {
		case slices.Contains(m.HostIDs, h.ID):
			ids = append(ids, h.ID)
			covered = true
		case (&Scope{HostTags: m.HostTags, ClusterIDs: m.ClusterIDs, restricted: true}).AllowsHost(h):
			covered = true
		}
	}
	m.HostIDs = ids
	return m, covered
}

func boolString(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func (s *Service) compatProblems(ctx context.Context, q *compatQuery, events bool) (any, error) {
	where := `p.resolved_at IS NULL`
	var args []any
	if events || q.Recent {
		where = `(p.resolved_at IS NULL OR p.resolved_at > now() - interval '7 days')`
	}
	if n, ok := anyInt(q.TimeFrom); ok {
		args = append(args, time.Unix(n, 0))
		where += ` AND p.opened_at >= $` + strconv.Itoa(len(args))
		if events {
			where = `p.opened_at >= $1`
		}
	}
	if n, ok := anyInt(q.TimeTill); ok {
		args = append(args, time.Unix(n, 0))
		where += ` AND p.opened_at <= $` + strconv.Itoa(len(args))
	}
	if q.scope.Restricted() {
		args = append(args, q.scope.ClusterIDs)
		where += problemsOfClusters(len(args))
	}
	args = append(args, 1000)
	list, err := s.listProblems(ctx, where+` ORDER BY p.opened_at DESC LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	ids, byID := filterIDs(q.EventIDs)
	hostIDs, byHost := filterIDs(q.HostIDs)
	objIDs, byObj := filterIDs(q.ObjectIDs)
	if !byObj {
		objIDs, byObj = filterIDs(q.TriggerIDs)
	}
	sevs, bySev := filterIDs(q.Severities)
	out := []map[string]any{}
	for _, p := range list {
		if byID && !ids[p.ID.String()] {
			continue
		}
		if p.HostID == nil {
			// Cluster problems have no host in the compatible model.
			if byHost {
				continue
			}
		} else if byHost && !hostIDs[p.HostID.String()] {
			continue
		}
		objectID := "0"
		if p.TriggerID != nil && p.HostID != nil {
			objectID = compatTriggerID(*p.HostID, *p.TriggerID)
		}
		if byObj && !objIDs[objectID] {
			continue
		}
		if bySev && !sevs[strconv.Itoa(p.Severity)] {
			continue
		}
		acked := p.AcknowledgedAt != nil
		if q.Ack != nil && *q.Ack != acked {
			continue
		}
		rEvent, rClock := "0", "0"
		if p.ResolvedAt != nil {
			rEvent, rClock = p.ID.String(), unix(*p.ResolvedAt)
		}
		suppressed := "0"
		if p.Suppressed != "" {
			suppressed = "1"
		}
		obj := map[string]any{
			"eventid": p.ID.String(), "source": "0", "object": "0", "objectid": objectID, "clock": unix(p.OpenedAt), "ns": "0",
			"name": p.Name, "severity": strconv.Itoa(p.Severity), "acknowledged": boolString(acked), "suppressed": suppressed,
			"r_eventid": rEvent, "r_clock": rClock, "r_ns": "0", "opdata": p.LastValue, "cause_eventid": "0", "correlationid": "0", "userid": "0",
		}
		if events {
			obj["value"] = "1"
		}
		if !q.matches(obj) {
			continue
		}
		if wanted(q.SelectTags) {
			tags := []map[string]any{}
			for _, t := range p.Tags {
				tags = append(tags, map[string]any{"tag": t.Tag, "value": t.Value})
			}
			obj["tags"] = tags
		}
		if wanted(q.SelectAcks) {
			acks := []map[string]any{}
			for _, c := range p.Comments {
				action := 2
				if c.Message != "" {
					action |= 4
				}
				if c.Closed {
					action |= 1
				}
				acks = append(acks, map[string]any{"acknowledgeid": "0", "userid": "0", "username": c.User, "eventid": p.ID.String(),
					"clock": unix(c.At), "message": c.Message, "action": strconv.Itoa(action)})
			}
			obj["acknowledges"] = acks
		}
		if events && wanted(q.SelectHosts) {
			hosts := []map[string]any{}
			if p.HostID != nil {
				hosts = append(hosts, map[string]any{"hostid": p.HostID.String(), "host": p.HostName, "name": p.HostName})
			}
			obj["hosts"] = hosts
		}
		out = append(out, obj)
	}
	return q.finish(out, "tags", "acknowledges", "hosts"), nil
}

func (s *Service) compatMaintenances(ctx context.Context, q *compatQuery) (any, error) {
	list, err := s.Maintenances(ctx)
	if err != nil {
		return nil, err
	}
	var hosts []Host
	if q.scope.Restricted() {
		if hosts, err = s.HostsIn(ctx, q.scope); err != nil {
			return nil, err
		}
	}
	ids, byID := filterIDs(q.MaintIDs)
	out := []map[string]any{}
	for _, m := range list {
		if q.scope.Restricted() {
			var covered bool
			if m, covered = m.within(hosts); !covered {
				continue
			}
		}
		if byID && !ids[m.ID.String()] {
			continue
		}
		till := "0"
		if m.ActiveTill != nil {
			till = unix(*m.ActiveTill)
		}
		typ := "1"
		if m.Collect {
			typ = "0"
		}
		obj := map[string]any{"maintenanceid": m.ID.String(), "name": m.Name, "description": m.Description,
			"active_since": unix(m.ActiveSince), "active_till": till, "maintenance_type": typ, "tags_evaltype": "0"}
		if !q.matches(obj) {
			continue
		}
		if wanted(q.SelectHosts) {
			hosts := []map[string]any{}
			for _, id := range m.HostIDs {
				hosts = append(hosts, map[string]any{"hostid": id.String()})
			}
			obj["hosts"] = hosts
		}
		out = append(out, obj)
	}
	return q.finish(out, "hosts"), nil
}

// Acknowledge actions of the compatible API.
const (
	compatActClose   = 1
	compatActAck     = 2
	compatActMessage = 4
	compatActKnown   = compatActClose | compatActAck | compatActMessage
)

func (s *Service) compatAcknowledge(ctx context.Context, caller CompatCaller, params json.RawMessage) (any, error) {
	var in struct {
		EventIDs json.RawMessage `json:"eventids"`
		Action   any             `json:"action"`
		Message  string          `json:"message"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, compatParams("params must be an object")
	}
	ids, ok := strList(in.EventIDs)
	if !ok || len(ids) == 0 {
		return nil, compatParams("eventids is required")
	}
	action, ok := anyInt(in.Action)
	if !ok || action <= 0 {
		return nil, compatParams("action is required")
	}
	if action&^compatActKnown != 0 {
		return nil, compatParams("only the actions close (1), acknowledge (2) and message (4) are supported")
	}
	if action&compatActMessage != 0 && strings.TrimSpace(in.Message) == "" {
		return nil, compatParams("message is required for action 4")
	}
	message := ""
	if action&compatActMessage != 0 {
		message = in.Message
	}
	done := []string{}
	for _, raw := range ids {
		id, err := uuid.Parse(raw)
		if err != nil {
			return nil, compatParams("unknown event " + raw)
		}
		if caller.Scope.Restricted() {
			own, err := s.listProblems(ctx, `p.id = $1`+problemsOfClusters(2)+` LIMIT 1`, id, caller.Scope.ClusterIDs)
			if err != nil {
				return nil, err
			}
			if len(own) == 0 {
				return nil, compatParams("unknown event " + raw)
			}
		}
		if _, err := s.AckProblem(ctx, caller.Actor, nil, caller.Name, id, message, action&compatActClose != 0); err != nil {
			var ve *ValidationError
			switch {
			case errors.Is(err, ErrNotFound):
				return nil, compatParams("unknown event " + raw)
			case errors.As(err, &ve):
				return nil, compatApp(ve.Msg)
			}
			return nil, err
		}
		done = append(done, raw)
	}
	return map[string]any{"eventids": done}, nil
}
