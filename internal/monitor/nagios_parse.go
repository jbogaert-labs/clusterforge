package monitor

import (
	"bufio"
	"maps"
	"slices"
	"sort"
	"strings"
)

// Reading a Nagios object configuration (the define blocks of nagios.cfg's
// cfg_file and cfg_dir files, pasted or uploaded together). Only the object
// types the import uses are kept: host, hostgroup, service, command,
// contact and contactgroup. Templates (register 0, used through "use") are
// resolved here, so the import sees every object with all its fields.

// nagObject is one define block: its type and fields. Custom variables
// (_NAME) are fields like the others.
type nagObject struct {
	Type   string
	Fields map[string]string
	Line   int
}

func (o *nagObject) get(k string) string { return o.Fields[k] }

// list gives a comma-separated field without empty parts or a leading +.
func (o *nagObject) list(k string) []string {
	return splitList(o.Fields[k])
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(strings.TrimPrefix(v, "+"), ",") {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// nagConfig is the parsed configuration with templates resolved.
type nagConfig struct {
	Hosts         []*nagObject
	HostGroups    map[string]*nagObject
	Services      []*nagObject
	Commands      map[string]string // command_name → command_line
	Contacts      map[string]*nagObject
	ContactGroups map[string]*nagObject
	// Unsupported counts define blocks of other types, by type.
	Unsupported map[string]int
}

var nagKept = []string{"host", "hostgroup", "service", "command", "contact", "contactgroup"}

// Bounds of one import, so a crafted configuration cannot keep the server
// busy: objects, input size, templates per object, inheritance depth and
// the length of a field after inheritance.
const (
	maxNagObjects    = 20000
	maxNagBytes      = 16 << 20
	maxNagUses       = 32
	maxNagDepth      = 20
	maxNagFieldBytes = 64 << 10
	maxNagLineBytes  = 8 << 10
)

// parseNagios reads the define blocks of a Nagios object configuration.
func parseNagios(content string) (*nagConfig, error) {
	if len(content) > maxNagBytes {
		return nil, invalid("de configuratie is groter dan %d MiB: importeer in delen", maxNagBytes>>20)
	}
	var objs []*nagObject
	var cur *nagObject
	sc := bufio.NewScanner(strings.NewReader(content))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		// An inline comment starts with an unescaped ;.
		if i := strings.Index(line, ";"); i >= 0 && (i == 0 || line[i-1] != '\\') {
			line = strings.TrimSpace(line[:i])
		}
		line = strings.ReplaceAll(line, `\;`, ";")
		if cur == nil {
			rest, ok := strings.CutPrefix(line, "define")
			if !ok {
				continue // nagios.cfg main settings and the like
			}
			rest = strings.TrimSpace(rest)
			typ, after, _ := strings.Cut(rest, "{")
			typ = strings.ToLower(strings.TrimSpace(typ))
			if typ == "" {
				return nil, invalid("regel %d: define zonder type", n)
			}
			cur = &nagObject{Type: typ, Fields: map[string]string{}, Line: n}
			if strings.TrimSpace(after) == "}" {
				objs = append(objs, cur)
				cur = nil
			}
			continue
		}
		if line == "}" || strings.HasSuffix(line, "}") && !strings.Contains(line, " ") {
			objs = append(objs, cur)
			cur = nil
			if len(objs) > maxNagObjects {
				return nil, invalid("meer dan %d objecten: importeer in delen", maxNagObjects)
			}
			continue
		}
		key, val, _ := strings.Cut(strings.ReplaceAll(line, "\t", " "), " ")
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if !strings.HasPrefix(key, "_") {
			key = strings.ToLower(key)
		} else {
			key = strings.ToUpper(key)
		}
		cur.Fields[key] = strings.TrimSpace(val)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if cur != nil {
		return nil, invalid("regel %d: define %s zonder sluitende }", cur.Line, cur.Type)
	}
	if len(objs) == 0 {
		return nil, invalid("geen define-blokken gevonden: plak de objectconfiguratie van Nagios (hosts.cfg, services.cfg, commands.cfg, contacts.cfg, ...)")
	}
	return resolveNagios(objs)
}

// resolveNagios applies the templates ("use", "name", "register 0") and
// sorts the objects by type. Every template is resolved once; a loop in
// "use" is ignored, and too many templates or a field that grows too long
// through additive inheritance stop the import.
func resolveNagios(objs []*nagObject) (*nagConfig, error) {
	tpl := map[string]map[string]*nagObject{} // type → name → template
	for _, o := range objs {
		if name := o.get("name"); name != "" {
			if tpl[o.Type] == nil {
				tpl[o.Type] = map[string]*nagObject{}
			}
			tpl[o.Type][name] = o
		}
	}
	done := map[*nagObject]map[string]string{}
	busy := map[*nagObject]bool{}
	var resolve func(o *nagObject, depth int) (map[string]string, error)
	resolve = func(o *nagObject, depth int) (map[string]string, error) {
		if r, ok := done[o]; ok {
			return r, nil
		}
		busy[o] = true
		defer delete(busy, o)
		out := map[string]string{}
		uses := o.list("use")
		if len(uses) > maxNagUses {
			return nil, invalid("regel %d: meer dan %d templates in use", o.Line, maxNagUses)
		}
		if depth < maxNagDepth {
			// The templates listed first win: apply them last.
			for i := len(uses) - 1; i >= 0; i-- {
				t, ok := tpl[o.Type][uses[i]]
				if !ok || busy[t] {
					continue
				}
				fields, err := resolve(t, depth+1)
				if err != nil {
					return nil, err
				}
				for k, v := range fields {
					out[k] = v
				}
			}
		}
		for k, v := range o.Fields {
			if strings.HasPrefix(v, "+") && out[k] != "" {
				// Additive inheritance: the template's list and this one.
				v = out[k] + "," + strings.TrimPrefix(v, "+")
			}
			if len(v) > maxNagFieldBytes {
				return nil, invalid("regel %d: %s wordt na overerving langer dan %d KiB", o.Line, k, maxNagFieldBytes>>10)
			}
			out[k] = v
		}
		delete(out, "name")
		delete(out, "register")
		delete(out, "use")
		if depth == 0 || len(uses) == 0 || depth < maxNagDepth {
			done[o] = out
		}
		return out, nil
	}
	cfg := &nagConfig{HostGroups: map[string]*nagObject{}, Commands: map[string]string{},
		Contacts: map[string]*nagObject{}, ContactGroups: map[string]*nagObject{}, Unsupported: map[string]int{}}
	for _, o := range objs {
		if !slices.Contains(nagKept, o.Type) {
			cfg.Unsupported[o.Type]++
			continue
		}
		if o.get("register") == "0" {
			continue // a template only
		}
		fields, err := resolve(o, 0)
		if err != nil {
			return nil, err
		}
		r := &nagObject{Type: o.Type, Fields: maps.Clone(fields), Line: o.Line}
		switch o.Type {
		case "host":
			if r.get("host_name") != "" {
				cfg.Hosts = append(cfg.Hosts, r)
			}
		case "hostgroup":
			if n := r.get("hostgroup_name"); n != "" {
				cfg.HostGroups[n] = r
			}
		case "service":
			if r.get("service_description") != "" {
				cfg.Services = append(cfg.Services, r)
			}
		case "command":
			if n := r.get("command_name"); n != "" {
				cfg.Commands[n] = r.get("command_line")
			}
		case "contact":
			if n := r.get("contact_name"); n != "" {
				cfg.Contacts[n] = r
			}
		case "contactgroup":
			if n := r.get("contactgroup_name"); n != "" {
				cfg.ContactGroups[n] = r
			}
		}
	}
	sort.SliceStable(cfg.Hosts, func(i, j int) bool { return cfg.Hosts[i].get("host_name") < cfg.Hosts[j].get("host_name") })
	return cfg, nil
}

// groupsOf gives the host groups of a host: its own hostgroups field, the
// groups that list it as a member, and the groups that contain those
// (hostgroup_members), to a fixed point.
func (c *nagConfig) groupsOf(host *nagObject) []string {
	name := host.get("host_name")
	var out []string
	add := func(g string) bool {
		if g == "" || slices.Contains(out, g) {
			return false
		}
		out = append(out, g)
		return true
	}
	for _, g := range host.list("hostgroups") {
		add(g)
	}
	for gname, g := range c.HostGroups {
		members := g.list("members")
		if slices.Contains(members, name) || slices.Contains(members, "*") {
			add(gname)
		}
	}
	for changed := true; changed; {
		changed = false
		for gname, g := range c.HostGroups {
			for _, sub := range g.list("hostgroup_members") {
				if slices.Contains(out, sub) && add(gname) {
					changed = true
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// servicesOf gives the services that apply to a host: by host_name
// (with * and !exclusions) or by hostgroup_name.
func (c *nagConfig) servicesOf(host *nagObject, groups []string) []*nagObject {
	name := host.get("host_name")
	var out []*nagObject
	for _, s := range c.Services {
		hit := false
		for _, h := range s.list("host_name") {
			if h == "*" || h == name {
				hit = true
			}
		}
		excluded := slices.Contains(s.list("host_name"), "!"+name)
		for _, g := range s.list("hostgroup_name") {
			switch {
			case g == "*" || slices.Contains(groups, g):
				hit = true
			case strings.HasPrefix(g, "!") && slices.Contains(groups, g[1:]):
				excluded = true
			}
		}
		if hit && !excluded {
			out = append(out, s)
		}
	}
	return out
}
