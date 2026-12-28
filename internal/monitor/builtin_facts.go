package monitor

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Items from what the ClusterForge agent already reports about a node
// (its facts: updates, reboot, Docker, keepalived, services, listeners,
// app checks, certificates, hung processes) and from the database metrics
// it sends. Zabbix does not see most of this without extra scripts.

// facts gives the last facts of the host's node, read once per round.
func (r *builtinRun) facts(h *engHost) (*protocol.Facts, error) {
	if h.nodeID == nil {
		return nil, errNoAgent
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if f, ok := r.factsCache[*h.nodeID]; ok {
		if f == nil {
			return nil, errors.New("de agent heeft nog geen gegevens gestuurd")
		}
		return f, nil
	}
	if r.factsCache == nil {
		r.factsCache = map[uuid.UUID]*protocol.Facts{}
	}
	var raw []byte
	var at time.Time
	err := r.s.pool.QueryRow(r.ctx, `SELECT facts, collected_at FROM node_facts WHERE node_id = $1`, *h.nodeID).Scan(&raw, &at)
	var f *protocol.Facts
	if err == nil {
		var x protocol.Facts
		if json.Unmarshal(raw, &x) == nil {
			f = &x
			if r.factsAt == nil {
				r.factsAt = map[uuid.UUID]time.Time{}
			}
			r.factsAt[*h.nodeID] = at
		}
	}
	r.factsCache[*h.nodeID] = f
	if f == nil {
		return nil, errors.New("de agent heeft nog geen gegevens gestuurd")
	}
	return f, nil
}

// factsReceived is when the server received the facts of the node: the
// moment they describe. The agent sends them every quarter of an hour and
// when something in them changes that cannot wait.
func (r *builtinRun) factsReceived(h *engHost) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	if h.nodeID != nil {
		if at, ok := r.factsAt[*h.nodeID]; ok && !at.IsZero() {
			return at
		}
	}
	return r.now
}

func factField(f func(x *protocol.Facts, p []string, now time.Time) (string, error)) builtinFunc {
	return func(r *builtinRun, h *engHost, p []string) (string, error) {
		x, err := r.facts(h)
		if err != nil {
			return "", err
		}
		return f(x, p, r.now)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func hoursSince(t, now time.Time) string {
	if t.IsZero() {
		return "-1"
	}
	return formatFloat(math.Round(now.Sub(t).Hours()*10) / 10)
}

// composeDown says whether a Compose project is not fully running: its
// status names another state than running, or files are missing.
func composeDown(p protocol.ComposeProject) bool {
	if len(p.Missing) > 0 {
		return true
	}
	for _, part := range strings.Split(p.Status, ",") {
		part = strings.TrimSpace(part)
		if part != "" && !strings.HasPrefix(part, "running") {
			return true
		}
	}
	return p.Status == ""
}

// lld gives a discovery value: a JSON array of macro objects.
func lld(rows []map[string]string) (string, error) {
	if rows == nil {
		rows = []map[string]string{}
	}
	b, err := json.Marshal(rows)
	return string(b), err
}

// realFS leaves out pseudo and in-memory file systems.
func realFS(fs protocol.Filesystem) bool {
	switch fs.Type {
	case "tmpfs", "devtmpfs", "overlay", "squashfs", "proc", "sysfs", "cgroup", "cgroup2", "fuse.lxcfs", "nsfs", "ramfs", "efivarfs":
		return false
	}
	return fs.SizeBytes > 0
}

// guestPort are the ports of guests on a Proxmox host and of containers; the
// agent does not measure them (ignoredNetDevs in internal/agent).
var guestPort = regexp.MustCompile(`^(veth.*|tap\d+i\d+|fwbr\d+i\d+|fwpr\d+p\d+|fwln\d+i\d+)$`)

// realInterface leaves out loopback, the ports of guests and the bridges
// Docker makes, which come and go with containers. Inside a container its
// own interface is a veth too, and that one counts.
func realInterface(i protocol.Interface, container bool) bool {
	if i.Name == "lo" || (i.Kind == "veth" && !container) || i.Kind == "tun" || i.Kind == "dummy" || guestPort.MatchString(i.Name) {
		return false
	}
	return !strings.HasPrefix(i.Name, "veth") && !strings.HasPrefix(i.Name, "docker") && !strings.HasPrefix(i.Name, "br-")
}

// appStatus gives what an app reports about itself on the node. An app
// that reports nothing here does not apply: it was removed, or its status
// script never ran.
func appStatus(x *protocol.Facts, app string) (*protocol.AppStatus, error) {
	for i := range x.Apps {
		if x.Apps[i].App == app {
			return &x.Apps[i], nil
		}
	}
	return nil, notApplicable("deze app meldt op deze node geen stand")
}

// appCheck gives one check of an app. A check comes and goes: one that says
// the watchdog is restarting the app is only there while that is so, and
// what only the node with the VIP checks moves with the VIP. A check the
// app does not report now does not apply, which is no failure of the item.
func appCheck(x *protocol.Facts, app, id string) (protocol.AppCheck, error) {
	a, err := appStatus(x, app)
	if err != nil {
		return protocol.AppCheck{}, err
	}
	for _, c := range a.Checks {
		if c.ID == id {
			return c, nil
		}
	}
	return protocol.AppCheck{}, notApplicable("de app meldt deze controle nu niet op deze node")
}

// dbProm reads a database metric of the node; engine narrows it to
// postgresql or mariadb.
func dbProm(expr string) builtinFunc {
	return func(r *builtinRun, h *engHost, p []string) (string, error) {
		sel := ""
		if e := param(p, 0); e != "" {
			m, err := label("engine", e)
			if err != nil {
				return "", err
			}
			sel = m
		}
		return r.dbValue(h, strings.ReplaceAll(expr, "$sel", sel), sel)
	}
}

// dbValue is promValue for a measurement of the database. A database that
// answers but does not have this one (the lag of a primary, Galera on
// PostgreSQL) has no use for the item. A replica without a lag and a
// PostgreSQL without a timeline stay an error: those should be there.
func (r *builtinRun) dbValue(h *engHost, expr, sel string) (string, error) {
	is := func(q, want string) bool {
		v, err := r.promValue(h, `max by (node_id) (`+q+`)`)
		return err == nil && v == want
	}
	return r.promObject(h, expr, func() error {
		switch {
		case !is(`node_db_up{`+sel+`}`, "1"),
			strings.Contains(expr, "node_db_replication_lag") && !is(`node_db_primary{`+sel+`}`, "1"),
			strings.Contains(expr, "node_db_timeline") && is(`node_db_up{engine="postgresql"}`, "1"):
			return nil
		}
		return notApplicable("deze database kent deze waarde niet")
	})
}

// dbDown names the databases on the node that do not answer, for a node
// that runs more than one.
func dbDown(r *builtinRun, h *engHost, _ []string) (string, error) {
	var down []string
	measured := false
	for _, e := range [][2]string{{protocol.DBPostgreSQL, "PostgreSQL"}, {protocol.DBMariaDB, "MariaDB"}} {
		v, err := r.promValue(h, `max by (node_id) (node_db_up{engine="`+e[0]+`"})`)
		if err != nil {
			continue
		}
		measured = true
		if v == "0" {
			down = append(down, e[1])
		}
	}
	if !measured {
		// No database is measured here: the answer cf.db.up gives.
		return r.dbValue(h, `min by (node_id) (node_db_up{})`, "")
	}
	return strings.Join(down, ", "), nil
}

func dbOnly(expr string) builtinFunc {
	return func(r *builtinRun, h *engHost, _ []string) (string, error) { return r.dbValue(h, expr, "") }
}

func init() {
	const g = "agent-data"
	addBuiltin("cf.reboot.required", "cf.reboot.required", g, "1 als de node een herstart nodig heeft (bijvoorbeeld na een kernelupdate)", "", "unsigned",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			return boolStr(x.RebootRequired), nil
		}))
	addBuiltin("cf.kernel.pending", "cf.kernel.pending", g, "1 als er een nieuwere kernel geïnstalleerd is dan de draaiende", "", "unsigned",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			return boolStr(x.KernelInstalled != "" && x.KernelInstalled != x.Kernel), nil
		}))
	addBuiltin("cf.upgrades", "cf.upgrades[<total|security>]", g, "Aantal pakketupdates dat klaarstaat; security alleen beveiligingsupdates", "", "unsigned",
		factField(func(x *protocol.Facts, p []string, _ time.Time) (string, error) {
			if x.Upgrades == nil {
				return "", notApplicable("de agent meldt geen pakketupdates (geen apt)")
			}
			switch param(p, 0) {
			case "", "total":
				return itoa(x.Upgrades.Total), nil
			case "security":
				return itoa(x.Upgrades.Security), nil
			}
			return "", fmt.Errorf("onbekende modus %q (total, security)", param(p, 0))
		}))
	addBuiltin("cf.apt.age", "cf.apt.age", g, "Uren sinds de pakketlijst voor het laatst ververst werd; -1 onbekend", "h", "float",
		factField(func(x *protocol.Facts, _ []string, now time.Time) (string, error) {
			return hoursSince(x.AptUpdatedAt, now), nil
		}))
	addBuiltin("system.sw.os", "system.sw.os", g, "Naam en versie van het besturingssysteem van de node, zoals in /etc/os-release", "", "char",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			switch {
			case x.OS.PrettyName != "":
				return x.OS.PrettyName, nil
			case x.OS.ID != "":
				return strings.TrimSpace(x.OS.ID + " " + x.OS.VersionID), nil
			}
			return "", notApplicable("de agent meldt geen besturingssysteem voor deze node")
		}))
	addBuiltin("cf.aiverslag.version", "cf.aiverslag.version", g, "Versie van AI-verslag op de machine; leeg zolang de webdienst niet antwoordt", "", "char",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			if x.AIVerslag == nil {
				return "", notApplicable("geen AI-verslag op deze machine")
			}
			return x.AIVerslag.Version, nil
		}))
	addBuiltin("cf.docker.containers", "cf.docker.containers", g, "Aantal Docker-containers op de node", "", "unsigned",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			if x.Docker == nil {
				return "", notApplicable("geen Docker op deze node")
			}
			return itoa(x.Docker.Containers), nil
		}))
	addBuiltin("cf.docker.version", "cf.docker.version", g, "Versie van Docker op de node", "", "char",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			if x.Docker == nil {
				return "", notApplicable("geen Docker op deze node, of Docker antwoordt niet")
			}
			return x.Docker.Version, nil
		}))
	addBuiltin("cf.docker.discovery", "cf.docker.discovery", g, "Ontdekking van de Compose-projecten: {#PROJECT}", "", "text",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			var rows []map[string]string
			if x.Docker != nil {
				for _, p := range x.Docker.Projects {
					rows = append(rows, map[string]string{"{#PROJECT}": p.Name})
				}
			}
			return lld(rows)
		}))
	addBuiltin("cf.docker.project.up", "cf.docker.project.up[<project>]", g, "1 als dit Compose-project helemaal draait", "", "unsigned",
		factField(func(x *protocol.Facts, p []string, _ time.Time) (string, error) {
			if x.Docker != nil {
				for _, pr := range x.Docker.Projects {
					if pr.Name == param(p, 0) {
						return boolStr(!composeDown(pr)), nil
					}
				}
			}
			return "0", nil
		}))
	addBuiltin("cf.vrrp.discovery", "cf.vrrp.discovery", g, "Ontdekking van de keepalived-instanties: {#INSTANCE}, {#IFNAME}, {#VRID}", "", "text",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			var rows []map[string]string
			if x.Keepalived != nil {
				for _, in := range x.Keepalived.Instances {
					rows = append(rows, map[string]string{"{#INSTANCE}": in.Name, "{#IFNAME}": in.Interface, "{#VRID}": itoa(in.VRID)})
				}
			}
			return lld(rows)
		}))
	addBuiltin("cf.vrrp.state", "cf.vrrp.state[<instance>]", g, "Toestand van een keepalived-instantie: 1 deze node draagt haar VIP (MASTER), 2 hij draagt hem niet, 0 keepalived draait niet. FAULT staat in cf.keepalived.state", "", "unsigned",
		factField(func(x *protocol.Facts, p []string, _ time.Time) (string, error) {
			if x.Keepalived == nil {
				return "", notApplicable("geen keepalived op deze node")
			}
			// The state in the configuration is only the one it starts in.
			for _, in := range x.Keepalived.Instances {
				if in.Name != param(p, 0) {
					continue
				}
				if x.Keepalived.Active != "active" {
					return "0", nil
				}
				have := carried(x)
				for _, v := range in.VIPs {
					if slices.Contains(have, vipAddr(v)) {
						return "1", nil
					}
				}
				return "2", nil
			}
			return "", fmt.Errorf("keepalived-instantie %s niet gevonden", param(p, 0))
		}))
	addBuiltin("cf.vrrp.vips", "cf.vrrp.vips", g, "Aantal virtuele IP's dat deze node nu draagt", "", "unsigned",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			return itoa(len(carried(x))), nil
		}))
	addBuiltin("cf.vrrp.active", "cf.vrrp.active", g, "1 als keepalived draait", "", "unsigned",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			return boolStr(x.Keepalived != nil && x.Keepalived.Active == "active"), nil
		}))
	addBuiltin("cf.service.active", "cf.service.active[<unit>]", g, "1 als deze systemd-dienst actief is", "", "unsigned",
		factField(func(x *protocol.Facts, p []string, _ time.Time) (string, error) {
			u := param(p, 0)
			if u == "" {
				return "", errors.New("geef een dienst: cf.service.active[nginx]")
			}
			for _, s := range x.Services {
				if s.Name == u || s.Name == u+".service" {
					return boolStr(s.Active == "active"), nil
				}
			}
			return "0", nil
		}))
	addBuiltin("cf.listen", "cf.listen[<port>,<tcp|udp>]", g, "1 als er een proces luistert op deze poort", "", "unsigned",
		factField(func(x *protocol.Facts, p []string, _ time.Time) (string, error) {
			port, err := strconv.Atoi(param(p, 0))
			if err != nil {
				return "", errors.New("geef een poort: cf.listen[443]")
			}
			proto := param(p, 1)
			for _, l := range x.Listeners {
				if l.Port == port && (proto == "" || strings.HasPrefix(l.Proto, proto)) {
					return "1", nil
				}
			}
			return "0", nil
		}))
	addBuiltin("cf.faults", "cf.faults", g, "Aantal fouten dat de agent zelf op de node vindt", "", "unsigned",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) { return itoa(len(x.Faults)), nil }))
	addBuiltin("cf.faults.list", "cf.faults.list", g, "De fouten die de agent zelf op de node vindt", "", "text",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			return strings.Join(x.Faults, "; "), nil
		}))
	addBuiltin("cf.stuck", "cf.stuck[<processes|mounts>]", g, "Processen die vastzitten in de kernel (D-toestand) of koppelpunten die niet antwoorden", "", "unsigned",
		factField(func(x *protocol.Facts, p []string, _ time.Time) (string, error) {
			if x.Stuck == nil {
				return "0", nil
			}
			switch param(p, 0) {
			case "", "processes":
				return itoa(len(x.Stuck.Processes) + x.Stuck.More), nil
			case "mounts":
				return itoa(len(x.Stuck.Mounts)), nil
			}
			return "", fmt.Errorf("onbekende modus %q (processes, mounts)", param(p, 0))
		}))
	addBuiltin("cf.certs.local.days", "cf.certs.local.days", g, "Dagen tot het eerste certificaat op de node verloopt; -1 als er geen is", "d", "float",
		factField(func(x *protocol.Facts, _ []string, now time.Time) (string, error) {
			best := -1.0
			for _, c := range x.Certificates {
				d := math.Floor(c.NotAfter.Sub(now).Hours()/24*10) / 10
				if best < 0 || d < best {
					best = d
				}
			}
			return formatFloat(best), nil
		}))
	addBuiltin("cf.fs.pused.max", "cf.fs.pused.max", g, "Bezetting van het volste echte bestandssysteem in procent", "%", "float",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			best := 0.0
			for _, fs := range x.Filesystems {
				if realFS(fs) {
					best = max(best, 100*float64(fs.UsedBytes)/float64(fs.SizeBytes))
				}
			}
			return formatFloat(math.Round(best*100) / 100), nil
		}))
	addBuiltin("cf.fs.pused.max.name", "cf.fs.pused.max.name", g, "Koppelpunt van het volste echte bestandssysteem", "", "char",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			best, name := -1.0, ""
			for _, fs := range x.Filesystems {
				if realFS(fs) {
					if v := float64(fs.UsedBytes) / float64(fs.SizeBytes); v > best {
						best, name = v, fs.Mount
					}
				}
			}
			return name, nil
		}))
	addBuiltin("vfs.fs.discovery", "vfs.fs.discovery", g, "Ontdekking van de echte bestandssystemen van de node: {#FSNAME}, {#FSTYPE}, {#FSDEVICE}, en {#FSPOOL}: de opslagpool van een ZFS-dataset op de node die de pool heeft, anders leeg", "", "text",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			var rows []map[string]string
			seen := map[string]bool{}
			for _, fs := range x.Filesystems {
				if realFS(fs) && !seen[fs.Mount] {
					seen[fs.Mount] = true
					row := map[string]string{"{#FSNAME}": fs.Mount, "{#FSTYPE}": fs.Type, "{#FSDEVICE}": fs.Device, "{#FSPOOL}": ""}
					if poolSpace(fs.Type, inContainer(x)) {
						row["{#FSPOOL}"], _, _ = strings.Cut(fs.Device, "/")
					}
					rows = append(rows, row)
				}
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i]["{#FSNAME}"] < rows[j]["{#FSNAME}"] })
			return lld(rows)
		}))
	addBuiltin("net.if.discovery", "net.if.discovery", g, "Ontdekking van de netwerkinterfaces van de node (zonder loopback, veth en Docker-bruggen): {#IFNAME}, {#IFKIND}", "", "text",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			var rows []map[string]string
			for _, i := range x.Interfaces {
				if !realInterface(i, inContainer(x)) {
					continue
				}
				rows = append(rows, map[string]string{"{#IFNAME}": i.Name, "{#IFKIND}": i.Kind})
			}
			sort.Slice(rows, func(a, b int) bool { return rows[a]["{#IFNAME}"] < rows[b]["{#IFNAME}"] })
			return lld(rows)
		}))
	addBuiltin("cf.app.discovery", "cf.app.discovery[<apps>]", g, "Ontdekking van de controles van de apps op de node: {#APP}, {#CHECK}, {#LABEL}; met apps de apps zelf: {#APP}, {#TITLE}", "", "text",
		factField(func(x *protocol.Facts, p []string, _ time.Time) (string, error) {
			var rows []map[string]string
			switch param(p, 0) {
			case "":
			case "apps":
				for _, a := range x.Apps {
					title := a.Title
					if title == "" {
						title = a.App
					}
					rows = append(rows, map[string]string{"{#APP}": a.App, "{#TITLE}": title})
				}
				sort.Slice(rows, func(i, j int) bool { return rows[i]["{#APP}"] < rows[j]["{#APP}"] })
				return lld(rows)
			default:
				return "", errors.New("de parameter is apps of leeg")
			}
			for _, a := range x.Apps {
				for _, c := range a.Checks {
					rows = append(rows, map[string]string{"{#APP}": a.App, "{#CHECK}": c.ID, "{#LABEL}": c.Label, "{#SEVERITY}": c.Severity})
				}
			}
			sort.Slice(rows, func(i, j int) bool {
				return rows[i]["{#APP}"]+rows[i]["{#CHECK}"] < rows[j]["{#APP}"]+rows[j]["{#CHECK}"]
			})
			return lld(rows)
		}))
	addBuiltin("cf.app.check", "cf.app.check[<app>,<check>]", g, "1 als deze controle van de app in orde is", "", "unsigned",
		factField(func(x *protocol.Facts, p []string, _ time.Time) (string, error) {
			c, err := appCheck(x, param(p, 0), param(p, 1))
			if err != nil {
				return "", err
			}
			return boolStr(c.OK), nil
		}))
	addBuiltin("cf.app.check.detail", "cf.app.check.detail[<app>,<check>]", g, "Toelichting bij een controle van de app", "", "text",
		factField(func(x *protocol.Facts, p []string, _ time.Time) (string, error) {
			c, err := appCheck(x, param(p, 0), param(p, 1))
			if err != nil {
				return "", err
			}
			return c.Detail, nil
		}))
	// The age at the moment the agent sent the status, not the age now:
	// between two sends the status on the server does not change, and
	// counting on would call every status old after a few minutes. An
	// agent that sends nothing at all has its own rule.
	addBuiltin("cf.app.age", "cf.app.age[<app>]", g, "Hoe oud de stand van de app was toen de agent ze het laatst doorstuurde", "s", "unsigned",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			x, err := r.facts(h)
			if err != nil {
				return "", err
			}
			a, err := appStatus(x, param(p, 0))
			if err != nil {
				return "", err
			}
			if a.UpdatedAt.IsZero() {
				return "", notApplicable("de app meldt niet wanneer ze haar stand schreef")
			}
			return itoa(max(int(r.factsReceived(h).Sub(a.UpdatedAt).Round(time.Second).Seconds()), 0)), nil
		})
	addBuiltin("cf.app.checks.failed", "cf.app.checks.failed", g, "Aantal controles van apps op de node dat niet in orde is", "", "unsigned",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			n := 0
			for _, a := range x.Apps {
				for _, c := range a.Checks {
					if !c.OK {
						n++
					}
				}
			}
			return itoa(n), nil
		}))
	addBuiltin("cf.app.value", "cf.app.value[<app>,<id>]", g, "Een waarde die de app zelf meldt (bijvoorbeeld een versie of een teller)", "", "text",
		factField(func(x *protocol.Facts, p []string, _ time.Time) (string, error) {
			a, err := appStatus(x, param(p, 0))
			if err != nil {
				return "", err
			}
			for _, v := range a.Values {
				if v.ID == param(p, 1) {
					if v.Bytes != nil {
						return strconv.FormatUint(*v.Bytes, 10), nil
					}
					return v.Value, nil
				}
			}
			// As with a check: a value is only there while it means something.
			return "", notApplicable("de app meldt deze waarde nu niet op deze node")
		}))
	addBuiltin("cf.app.version", "cf.app.version[<app>]", g, "Versie van een app die ClusterForge op de node uitrolde", "", "char",
		factField(func(x *protocol.Facts, p []string, _ time.Time) (string, error) {
			a, err := appStatus(x, param(p, 0))
			if err != nil {
				return "", err
			}
			return a.Version, nil
		}))

	const d = "database"
	addBuiltin("cf.db.up", "cf.db.up[<postgresql|mariadb>]", d, "1 als de database op de node antwoordt; zonder parameter 1 als elke database op de node antwoordt", "", "unsigned",
		dbProm(`min by (node_id) (node_db_up{$sel})`))
	addBuiltin("cf.db.down", "cf.db.down", d, "De databases op de node die niet antwoorden: PostgreSQL, MariaDB of beide; leeg als elke database antwoordt", "", "text", dbDown)
	addBuiltin("cf.db.primary", "cf.db.primary[<engine>]", d, "1 als deze node de primaire database is", "", "unsigned",
		dbProm(`max by (node_id) (node_db_primary{$sel})`))
	addBuiltin("cf.db.connections", "cf.db.connections[<engine>]", d, "Open verbindingen met de database", "", "unsigned",
		dbProm(`max by (node_id) (node_db_connections{$sel})`))
	addBuiltin("cf.db.connections.pused", "cf.db.connections.pused[<engine>]", d, "Open verbindingen in procent van het maximum", "%", "float",
		dbProm(`100 * max by (node_id) (node_db_connections{$sel}) / max by (node_id) (node_db_max_connections{$sel})`))
	addBuiltin("cf.db.replication.lag", "cf.db.replication.lag[<engine>]", d, "Hoeveel seconden een replica achterloopt", "s", "float",
		dbProm(`max by (node_id) (node_db_replication_lag_seconds{$sel})`))
	addBuiltin("cf.db.timeline", "cf.db.timeline[<engine>]", d, "Timeline van PostgreSQL volgens Patroni; stijgt bij elke failover", "", "unsigned",
		dbProm(`max by (node_id) (node_db_timeline{$sel})`))
	addBuiltin("cf.db.cache.hit", "cf.db.cache.hit[<engine>]", d, "Aandeel van de leesopdrachten dat uit de cache komt, in procent", "%", "float",
		dbProm(`100 * sum by (node_id) (rate(node_db_cache_hits_total{$sel}`+rateWindow+`)) / clamp_min(sum by (node_id) (rate(node_db_cache_hits_total{$sel}`+rateWindow+`)) + sum by (node_id) (rate(node_db_cache_reads_total{$sel}`+rateWindow+`)), 1e-9)`))
	addBuiltin("cf.db.tps", "cf.db.tps[<engine>]", d, "Transacties per seconde", "", "float",
		dbProm(`sum by (node_id) (rate(node_db_transactions_total{$sel}`+rateWindow+`))`))
	addBuiltin("cf.db.galera.synced", "cf.db.galera.synced", d, "1 als deze Galera-node gesynchroniseerd is", "", "unsigned",
		dbOnly(`max by (node_id) (node_db_galera_synced)`))
	addBuiltin("cf.db.galera.size", "cf.db.galera.size", d, "Aantal nodes in het Galera-cluster volgens deze node", "", "unsigned",
		dbOnly(`max by (node_id) (node_db_galera_cluster_size)`))
	addBuiltin("cf.db.galera.recv_queue", "cf.db.galera.recv_queue", d, "Wachtrij van ontvangen Galera-schrijfopdrachten", "", "float",
		dbOnly(`max by (node_id) (node_db_galera_recv_queue)`))
	addBuiltin("cf.db.galera.flow_control", "cf.db.galera.flow_control", d, "Aandeel van de tijd dat Galera schrijven pauzeert (flow control), in procent", "%", "float",
		dbOnly(`100 * max by (node_id) (rate(node_db_galera_flow_control_paused_seconds_total`+rateWindow+`))`))
}
