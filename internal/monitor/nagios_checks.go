package monitor

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Translating Nagios checks into ClusterForge items and triggers. Nagios
// runs a plugin per check and acts on its exit code; ClusterForge measures
// a value and lets a trigger decide. The common plugins map onto items the
// monitoring proxy or the agent already reads, with their -w/-c thresholds
// as triggers. Anything else is reported, not guessed.

// nagCheck is one check command, resolved: the plugin and its arguments.
type nagCheck struct {
	// Name is the name of the check command. Its arguments are not kept:
	// they may hold a community or password.
	Name   string
	Plugin string
	Args   []string
	// Remote is set when the plugin runs on the host itself through NRPE
	// or SSH, so an agent on the host can measure the same.
	Remote bool
}

// nagThreshold is what a translated check needs from its service.
type nagSvc struct {
	Name     string // service_description (or "Host" for the host check)
	Delay    string // check interval as an item delay
	Attempts int    // max_check_attempts
	Template string // template the items go into, for trigger references
}

// nagMapped is the result of translating one check.
type nagMapped struct {
	Items    []ItemInput
	Triggers []TriggerInput
	// Agent marks checks that need the ClusterForge agent on the host.
	Agent bool
	// Macros the check brings along for the host (the SNMP community and
	// credentials in a URL, both secret).
	Macros []Macro
}

var nagMacroRef = regexp.MustCompile(`\$[A-Za-z0-9_]+\$`)

// resolveCheck expands a check_command ("name!arg1!arg2") through its
// command definition into a plugin and arguments. Host addresses become
// {HOST.CONN}, custom host variables become user macros, and the plugin
// directory ($USER1$) is dropped.
func resolveCheck(raw string, commands map[string]string) nagCheck {
	parts := strings.Split(raw, "!")
	name := strings.TrimSpace(parts[0])
	args := parts[1:]
	line, ok := commands[name]
	if !ok {
		// No definition: the name is the plugin, the ! parts its options.
		line = name + " " + strings.Join(args, " ")
	}
	// The arguments first: they may hold macros themselves. The line may
	// not grow past maxNagLineBytes while they go in.
	if len(line) > maxNagLineBytes {
		line = line[:0]
	}
	grown := len(line)
	line = nagMacroRef.ReplaceAllStringFunc(line, func(m string) string {
		v := strings.Trim(m, "$")
		if !strings.HasPrefix(v, "ARG") {
			return m
		}
		if n, err := strconv.Atoi(v[3:]); err == nil && n >= 1 && n <= len(args) {
			if grown += len(args[n-1]); grown > maxNagLineBytes {
				return ""
			}
			return args[n-1]
		}
		return ""
	})
	if grown > maxNagLineBytes {
		line = ""
	}
	line = nagMacroRef.ReplaceAllStringFunc(line, func(m string) string {
		v := strings.Trim(m, "$")
		switch {
		case v == "HOSTADDRESS" || v == "HOSTNAME":
			return "{HOST.CONN}"
		case strings.HasPrefix(v, "_HOST"):
			return "{$" + macroSafe(v[5:]) + "}"
		case strings.HasPrefix(v, "USER"):
			return ""
		}
		return m
	})
	c := nagCheck{}
	if f := strings.Fields(name); len(f) > 0 {
		c.Name = f[0]
	}
	if len(line) > maxNagLineBytes {
		// $ARGn$ repeated in a command can make a huge line: not a check.
		return c
	}
	argv := shellSplit(line)
	if len(argv) == 0 {
		return c
	}
	c.Plugin, c.Args = path.Base(argv[0]), argv[1:]
	switch c.Plugin {
	case "check_nrpe":
		// -a takes the rest of the line as the arguments of the command.
		own, rest := c.Args, []string{}
		if i := slices.IndexFunc(c.Args, func(a string) bool { return a == "-a" || a == "--args" }); i >= 0 {
			own, rest = c.Args[:i], c.Args[i+1:]
		}
		cmd := nagFlags(own, nil).get("-c", "--command")
		if cmd == "" {
			return c
		}
		c.Plugin, c.Args, c.Remote = cmd, rest, true
	case "check_by_ssh":
		f := nagFlags(c.Args, nil)
		inner := shellSplit(f.get("-C", "--command"))
		if len(inner) == 0 {
			return c
		}
		c.Plugin, c.Args, c.Remote = path.Base(inner[0]), inner[1:], true
	}
	return c
}

// nagSecretWord matches names that stand for a credential.
const nagSecretWord = `(?:pass|pwd|secret|token|community|cred|auth|login|key)`

var (
	nagSecretName = regexp.MustCompile(`(?i)` + nagSecretWord)
	// nagSecretValue matches text that holds a credential: name=value, a
	// login in a URL or an option that takes one.
	nagSecretValue = regexp.MustCompile(`(?i)` + nagSecretWord + `[a-z0-9_-]*[=:]|://[^/\s@]+@|(?:^|\s)-[aAXC]\s*\S`)
	nagURLUser     = regexp.MustCompile(`^(https?://)([^/?#]+)@`)
	nagURLQuery    = regexp.MustCompile(`(?i)([?&][^=&#]*` + nagSecretWord + `[^=&#]*=)([^&#]+)`)
)

// nagSecretFlags are the options of plugins that take a credential.
var nagSecretFlags = []string{"-a", "--authorization", "-A", "--authpassword", "--authpasswd", "-X", "--privpasswd",
	"-C", "--community", "--password", "--passwd", "--pass"}

// secretRefs names the host macros a check uses as a credential.
func (c nagCheck) secretRefs() []string {
	var out []string
	f := nagFlags(c.Args, nil)
	for _, n := range nagSecretFlags {
		for _, v := range f[n] {
			out = append(out, userMacro.FindAllString(v, -1)...)
		}
	}
	return out
}

// nagSecretURL moves the credentials in a URL (a login, a token in the
// query) to secret macros of the host: the URL is part of the item key,
// which everybody who may see the host can read.
func nagSecretURL(url, service string) (string, []Macro) {
	var out []Macro
	hide := func(v string) string {
		name := "{$NAGIOS." + macroSafe(service) + ".SECRET"
		if len(out) > 0 {
			name += strconv.Itoa(len(out) + 1)
		}
		name += "}"
		out = append(out, Macro{Macro: name, Value: v, Secret: true, Description: "Uit Nagios (URL van " + service + ")"})
		return name
	}
	if p := nagURLUser.FindStringSubmatch(url); p != nil {
		url = p[1] + hide(p[2]) + "@" + url[len(p[0]):]
	}
	url = nagURLQuery.ReplaceAllStringFunc(url, func(q string) string {
		p := nagURLQuery.FindStringSubmatch(q)
		return p[1] + hide(p[2])
	})
	return url, out
}

func macroSafe(s string) string {
	s = strings.ToUpper(s)
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.' {
			return r
		}
		return '_'
	}, s)
}

// shellSplit splits a command line on spaces, honouring single and double
// quotes and backslashes, as the shell Nagios hands it to would.
func shellSplit(s string) []string {
	var out []string
	var cur strings.Builder
	in := false
	var quote rune
	esc := false
	for _, r := range s {
		switch {
		case esc:
			cur.WriteRune(r)
			esc = false
			in = true
		case r == '\\' && quote != '\'':
			esc = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if in {
		out = append(out, cur.String())
	}
	return out
}

// flagSet holds the options of a plugin call.
type flagSet map[string][]string

// nagFlags reads -x value, -xvalue, --long value and --long=value. Flags
// in bools take no value.
func nagFlags(args []string, bools map[string]bool) flagSet {
	f := flagSet{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			continue
		}
		if k, v, ok := strings.Cut(a, "="); ok && strings.HasPrefix(a, "--") {
			f[k] = append(f[k], v)
			continue
		}
		if !strings.HasPrefix(a, "--") && len(a) > 2 {
			f[a[:2]] = append(f[a[:2]], a[2:])
			continue
		}
		if bools[a] {
			f[a] = append(f[a], "")
			continue
		}
		if i+1 < len(args) && !isFlag(args[i+1]) {
			f[a] = append(f[a], args[i+1])
			i++
			continue
		}
		f[a] = append(f[a], "")
	}
	return f
}

// isFlag tells an option from a value; a negative number is a value.
func isFlag(s string) bool {
	if !strings.HasPrefix(s, "-") || len(s) < 2 {
		return false
	}
	_, err := strconv.ParseFloat(s, 64)
	return err != nil
}

func (f flagSet) get(names ...string) string {
	for _, n := range names {
		if v := f[n]; len(v) > 0 {
			return v[len(v)-1]
		}
	}
	return ""
}

func (f flagSet) has(names ...string) bool {
	for _, n := range names {
		if _, ok := f[n]; ok {
			return true
		}
	}
	return false
}

// nagRange turns a Nagios threshold range into the condition under which
// it alerts, on the value v: "10" alerts outside 0..10, "10:" below 10,
// "~:10" above 10, "a:b" outside a..b and "@a:b" inside it.
func nagRange(spec, v string) (string, bool) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", false
	}
	inside := strings.HasPrefix(spec, "@")
	spec = strings.TrimPrefix(spec, "@")
	lo, hi, hasColon := strings.Cut(spec, ":")
	if !hasColon {
		lo, hi = "0", spec
	}
	num := func(s string) (string, bool) {
		if s == "" || s == "~" {
			return "", true
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return "", false
		}
		return strconv.FormatFloat(f, 'f', -1, 64), true
	}
	l, ok1 := num(lo)
	h, ok2 := num(hi)
	if !ok1 || !ok2 || l == "" && h == "" {
		return "", false
	}
	if inside {
		switch {
		case l == "":
			return v + "<=" + h, true
		case h == "":
			return v + ">=" + l, true
		}
		return "(" + v + ">=" + l + " and " + v + "<=" + h + ")", true
	}
	switch {
	case l == "" || !hasColon && l == "0":
		return v + ">" + h, true
	case h == "":
		return v + "<" + l, true
	}
	return "(" + v + "<" + l + " or " + v + ">" + h + ")", true
}

func itemKey(name string, params ...string) string {
	q := make([]string, len(params))
	for i, p := range params {
		q[i] = keyParam(p)
	}
	return name + "[" + strings.Join(q, ",") + "]"
}

// hostParam leaves the host out of a key when it is the host's own
// address: the proxy then uses the host's address.
func hostParam(h string) string {
	if h == "{HOST.CONN}" {
		return ""
	}
	return h
}

// percent reads "20%" or "20" as a number.
func percent(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(s), "%"), 64)
	return f, err == nil
}

func fnum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// Nagios states map onto these severities.
const (
	nagWarning  = 2
	nagCritical = 4
)

// translateCheck turns one check into items and triggers, or says why it
// cannot.
func translateCheck(c nagCheck, s nagSvc) (nagMapped, error) {
	ref := func(key string) string { return "/" + s.Template + "/" + key }
	n := strconv.Itoa(s.Attempts)
	var m nagMapped
	item := func(key, name, typ, vt, units string) {
		for _, it := range m.Items {
			if it.Key == key {
				return
			}
		}
		m.Items = append(m.Items, ItemInput{Key: key, Name: s.Name + ": " + name, Type: typ, ValueType: vt, Units: units,
			Delay: s.Delay, Description: "Uit Nagios: " + c.Name})
	}
	trigger := func(what, expr string, severity int, depends ...string) {
		deps := make([]string, 0, len(depends))
		for _, d := range depends {
			deps = append(deps, s.Name+": "+d)
		}
		m.Triggers = append(m.Triggers, TriggerInput{Name: s.Name + ": " + what, Expression: expr, Severity: sev(severity),
			Scope: "host", Description: "Uit Nagios: " + c.Name, DependsOn: deps})
	}
	// thresholds adds a warning and a critical trigger for a range pair.
	thresholds := func(what, fn string, warn, crit string, depends ...string) {
		if cond, ok := nagRange(crit, fn); ok {
			trigger(what+" (kritiek)", cond, nagCritical, depends...)
		}
		if cond, ok := nagRange(warn, fn); ok {
			trigger(what, cond, nagWarning, depends...)
		}
	}
	p := strings.ToLower(c.Plugin)
	switch {
	case p == "check_ping" || p == "check_icmp" || p == "check_fping" || p == "check-host-alive" || p == "check_host" || p == "check_host_alive":
		f := nagFlags(c.Args, nil)
		item("icmpping", "antwoordt op ping", "simple", "unsigned", "")
		item("icmppingloss", "pakketverlies", "simple", "float", "%")
		item("icmppingsec", "antwoordtijd", "simple", "float", "s")
		trigger("niet bereikbaar met ping", "max("+ref("icmpping")+",#"+n+")=0", nagCritical)
		pair := func(v string) (rta, pl string) {
			a, b, _ := strings.Cut(v, ",")
			return a, strings.TrimSuffix(b, "%")
		}
		wr, wl := pair(f.get("-w", "--warning"))
		cr, cl := pair(f.get("-c", "--critical"))
		ms := func(v string) string {
			x, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return ""
			}
			return fnum(x / 1000)
		}
		rtt := "min(" + ref("icmppingsec") + ",#" + n + ")"
		loss := "min(" + ref("icmppingloss") + ",#" + n + ")"
		if v := ms(cr); v != "" {
			trigger("trage antwoordtijd (kritiek)", rtt+">"+v, nagCritical, "niet bereikbaar met ping")
		}
		if v := ms(wr); v != "" {
			trigger("trage antwoordtijd", rtt+">"+v, nagWarning, "niet bereikbaar met ping")
		}
		if _, err := strconv.ParseFloat(cl, 64); err == nil {
			trigger("pakketverlies (kritiek)", loss+">"+cl+" and "+loss+"<100", nagCritical, "niet bereikbaar met ping")
		}
		if _, err := strconv.ParseFloat(wl, 64); err == nil {
			trigger("pakketverlies", loss+">"+wl+" and "+loss+"<100", nagWarning, "niet bereikbaar met ping")
		}
		return m, nil

	case p == "check_http" || p == "check_https" || p == "check_curl":
		f := nagFlags(c.Args, map[string]bool{"-S": true, "--ssl": true, "--sni": true, "-4": true, "-6": true, "-v": true, "-L": true, "-E": true, "-N": true})
		host := f.get("-H", "--hostname")
		if host == "" {
			host = f.get("-I", "--IP-address")
		}
		if host == "" {
			host = "{HOST.CONN}"
		}
		tls := p == "check_https" || f.has("-S", "--ssl")
		port := f.get("-p", "--port")
		if cert := f.get("-C", "--certificate"); cert != "" {
			tport := port
			if tport == "" {
				tport = "443"
			}
			key := itemKey("tls.cert.days", host, tport)
			item(key, "certificaat geldig (dagen)", "simple", "float", "d")
			w, cr, _ := strings.Cut(cert, ",")
			if d, ok := percent(cr); ok {
				trigger("certificaat verloopt (kritiek)", "last("+ref(key)+")<"+fnum(d), nagCritical)
			}
			if d, ok := percent(w); ok {
				trigger("certificaat verloopt", "last("+ref(key)+")<"+fnum(d), nagWarning)
			}
			// -C alone only checks the certificate.
			if !f.has("-u", "--url", "-s", "--string", "-r", "--regex", "-e", "--expect") {
				return m, nil
			}
		}
		scheme := "http"
		if tls {
			scheme = "https"
		}
		hostport := host
		if port != "" && !(scheme == "http" && port == "80") && !(scheme == "https" && port == "443") {
			hostport += ":" + port
		}
		u := f.get("-u", "--url")
		if u == "" {
			u = "/"
		}
		if !strings.HasPrefix(u, "/") {
			if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
				hostport, scheme = "", ""
			} else {
				u = "/" + u
			}
		}
		url := u
		if scheme != "" {
			url = scheme + "://" + hostport + u
		}
		url, m.Macros = nagSecretURL(url, s.Name)
		status := itemKey("http.status", url)
		item(status, "HTTP-status", "http", "unsigned", "")
		item(itemKey("http.time", url), "antwoordtijd", "http", "float", "s")
		delay := 5
		if d, err := strconv.Atoi(strings.TrimSuffix(s.Delay, "m")); err == nil {
			delay = d
		}
		trigger("site onbereikbaar", "nodata("+ref(status)+","+strconv.Itoa(delay*s.Attempts)+"m)=1", nagCritical)
		trigger("site geeft een serverfout", "min("+ref(status)+",#"+n+")>=500", nagCritical, "site onbereikbaar")
		trigger("site geeft een fout", "min("+ref(status)+",#"+n+")>=400 and min("+ref(status)+",#"+n+")<500", nagWarning, "site onbereikbaar")
		thresholds("site traag", "min("+ref(itemKey("http.time", url))+",#"+n+")",
			"~:"+f.get("-w", "--warning"), "~:"+f.get("-c", "--critical"), "site onbereikbaar")
		pattern := ""
		if str := f.get("-s", "--string"); str != "" {
			pattern = regexp.QuoteMeta(str)
		} else if re := f.get("-r", "--regex", "--ereg", "-R", "--eregi"); re != "" {
			pattern = re
		}
		if pattern != "" {
			key := itemKey("http.find", url, pattern)
			item(key, "inhoud gevonden", "http", "unsigned", "")
			trigger("verwachte inhoud ontbreekt", "max("+ref(key)+",#"+n+")=0", nagCritical, "site onbereikbaar")
		}
		return m, nil

	case p == "check_tcp" || p == "check_ssh" || p == "check_smtp" || p == "check_ftp" || p == "check_imap" || p == "check_pop" ||
		p == "check_ldap" || p == "check_simap" || p == "check_spop" || p == "check_ssmtp":
		f := nagFlags(c.Args, map[string]bool{"-S": true, "--ssl": true, "-4": true, "-6": true, "-v": true})
		svc := strings.TrimPrefix(p, "check_")
		switch svc {
		case "simap":
			svc = "imap"
		case "spop":
			svc = "pop"
		case "ssmtp":
			svc = "smtp"
		}
		host := hostParam(f.get("-H", "--hostname"))
		port := f.get("-p", "--port")
		if svc == "ssh" && port == "" && len(c.Args) > 0 && !isFlag(c.Args[len(c.Args)-1]) {
			// check_ssh takes the host as last argument.
			host = hostParam(c.Args[len(c.Args)-1])
		}
		if svc == "tcp" && port == "" {
			return m, fmt.Errorf("check_tcp zonder poort")
		}
		key := itemKey("net.tcp.service", svc, host, port)
		item(key, svc+" antwoordt", "simple", "unsigned", "")
		trigger(svc+" antwoordt niet", "max("+ref(key)+",#"+n+")=0", nagCritical)
		return m, nil

	case p == "check_dns" || p == "check_dig":
		f := nagFlags(c.Args, nil)
		name := f.get("-H", "--hostname")
		server := f.get("-s", "--server")
		if p == "check_dig" {
			name, server = f.get("-l", "--query_address"), f.get("-H", "--hostname")
		}
		if name == "" {
			return m, fmt.Errorf("%s zonder op te zoeken naam", c.Plugin)
		}
		typ := strings.ToUpper(f.get("-q", "--querytype", "-T", "--record_type"))
		if typ == "" {
			typ = "A"
		}
		key := itemKey("net.dns", hostParam(server), name, typ)
		item(key, "DNS antwoordt", "simple", "unsigned", "")
		trigger("DNS-naam lost niet op", "max("+ref(key)+",#"+n+")=0", nagCritical)
		return m, nil

	case p == "check_ssl_cert" || p == "check_ssl_validity" || p == "check_cert_expiry":
		f := nagFlags(c.Args, nil)
		host := f.get("-H", "--host")
		if host == "" {
			host = "{HOST.CONN}"
		}
		port := f.get("-p", "--port")
		if port == "" {
			port = "443"
		}
		key := itemKey("tls.cert.days", host, port)
		item(key, "certificaat geldig (dagen)", "simple", "float", "d")
		if d, ok := percent(f.get("-c", "--critical")); ok {
			trigger("certificaat verloopt (kritiek)", "last("+ref(key)+")<"+fnum(d), nagCritical)
		}
		if d, ok := percent(f.get("-w", "--warning")); ok {
			trigger("certificaat verloopt", "last("+ref(key)+")<"+fnum(d), nagWarning)
		}
		return m, nil

	case p == "check_snmp":
		f := nagFlags(c.Args, nil)
		oids := strings.Split(f.get("-o", "--oid"), ",")
		if len(oids) != 1 || strings.TrimSpace(oids[0]) == "" {
			return m, fmt.Errorf("check_snmp met %d OID's: alleen één OID per check wordt omgezet", len(oids))
		}
		oid := strings.TrimPrefix(strings.TrimSpace(oids[0]), ".")
		if !regexp.MustCompile(`^[0-9]+(\.[0-9]+)+$`).MatchString(oid) {
			return m, fmt.Errorf("OID %q is geen numerieke OID; MIB-namen worden niet omgezet", oid)
		}
		key := "snmp.get[" + oid + "]"
		label := f.get("-l", "--label")
		if label == "" {
			label = "SNMP " + oid
		}
		warn, crit := f.get("-w", "--warning"), f.get("-c", "--critical")
		vt := "text"
		if warn != "" || crit != "" {
			vt = "float"
		}
		it := snmpItem(key, s.Name+": "+label, oid, vt, f.get("-u", "--units"), s.Delay)
		it.Description = "Uit Nagios: " + c.Name
		m.Items = append(m.Items, it)
		thresholds(label, "last("+ref(key)+")", warn, crit)
		if com := f.get("-C", "--community"); com != "" {
			m.Macros = append(m.Macros, Macro{Macro: "{$SNMP_COMMUNITY}", Value: com, Secret: true, Description: "Uit Nagios (check_snmp -C)"})
		}
		if v := f.get("-P", "--protocol"); v != "" {
			m.Macros = append(m.Macros, Macro{Macro: "{$CF.SNMP.VERSION}", Value: v, Description: "Uit Nagios (check_snmp -P)"})
		}
		if v := f.get("-p", "--port"); v != "" {
			m.Macros = append(m.Macros, Macro{Macro: "{$CF.SNMP.PORT}", Value: v, Description: "Uit Nagios (check_snmp -p)"})
		}
		return m, nil
	}

	// Checks that look inside the host: only through NRPE or SSH, read by
	// the ClusterForge agent instead.
	agentPlugin := strings.TrimPrefix(p, "check_")
	switch {
	case strings.HasPrefix(agentPlugin, "load"), strings.HasPrefix(agentPlugin, "disk"), strings.HasPrefix(agentPlugin, "swap"),
		strings.HasPrefix(agentPlugin, "procs"), agentPlugin == "hda1", agentPlugin == "root", agentPlugin == "total_procs", agentPlugin == "zombie_procs":
		if !c.Remote {
			return m, fmt.Errorf("%s draait op de Nagios-server zelf, niet op de host", c.Plugin)
		}
	}
	m.Agent = true
	f := nagFlags(c.Args, nil)
	switch {
	case strings.HasPrefix(agentPlugin, "load"):
		warn := strings.Split(orDef(f.get("-w", "--warning"), "15,10,5"), ",")
		crit := strings.Split(orDef(f.get("-c", "--critical"), "30,25,20"), ",")
		for i, avg := range []string{"avg1", "avg5", "avg15"} {
			key := "system.cpu.load[all," + avg + "]"
			m.Items = append(m.Items, ItemInput{Key: key, Name: s.Name + ": load " + avg, Type: "builtin", ValueType: "float",
				Delay: s.Delay, Description: "Uit Nagios: " + c.Name})
			fn := "min(" + ref(key) + ",#" + n + ")"
			if i < len(crit) {
				if v, ok := percent(crit[i]); ok {
					trigger("load "+avg+" hoog (kritiek)", fn+">"+fnum(v), nagCritical)
				}
			}
			if i < len(warn) {
				if v, ok := percent(warn[i]); ok {
					trigger("load "+avg+" hoog", fn+">"+fnum(v), nagWarning)
				}
			}
		}
		return m, nil
	case strings.HasPrefix(agentPlugin, "disk") || agentPlugin == "hda1" || agentPlugin == "root":
		mount := orDef(f.get("-p", "--path", "-x"), "/")
		key := itemKey("vfs.fs.size", mount, "pfree")
		m.Items = append(m.Items, ItemInput{Key: key, Name: s.Name + ": vrij op " + mount, Type: "builtin", ValueType: "float",
			Units: "%", Delay: s.Delay, Description: "Uit Nagios: " + c.Name})
		fn := "last(" + ref(key) + ")"
		w, c2 := orDef(f.get("-w", "--warning"), "20%"), orDef(f.get("-c", "--critical"), "10%")
		if !strings.HasSuffix(w, "%") || !strings.HasSuffix(c2, "%") {
			return m, fmt.Errorf("%s met drempels in bytes: alleen percentages worden omgezet", c.Plugin)
		}
		if v, ok := percent(c2); ok {
			trigger("weinig vrij op "+mount+" (kritiek)", fn+"<"+fnum(v), nagCritical)
		}
		if v, ok := percent(w); ok {
			trigger("weinig vrij op "+mount, fn+"<"+fnum(v), nagWarning)
		}
		return m, nil
	case strings.HasPrefix(agentPlugin, "swap"):
		key := "system.swap.size[,pfree]"
		m.Items = append(m.Items, ItemInput{Key: key, Name: s.Name + ": swap vrij", Type: "builtin", ValueType: "float",
			Units: "%", Delay: s.Delay, Description: "Uit Nagios: " + c.Name})
		fn := "last(" + ref(key) + ")"
		if v, ok := percent(orDef(f.get("-c", "--critical"), "10%")); ok {
			trigger("weinig swap vrij (kritiek)", fn+"<"+fnum(v), nagCritical)
		}
		if v, ok := percent(orDef(f.get("-w", "--warning"), "20%")); ok {
			trigger("weinig swap vrij", fn+"<"+fnum(v), nagWarning)
		}
		return m, nil
	case strings.HasPrefix(agentPlugin, "procs") || agentPlugin == "total_procs" || agentPlugin == "zombie_procs":
		name := f.get("-C", "--command")
		key := itemKey("proc.num", name)
		state := ""
		if agentPlugin == "zombie_procs" || f.get("-s", "--state") == "Z" {
			key, state = itemKey("proc.num", name, "", "zomb"), " (zombie)"
		}
		m.Items = append(m.Items, ItemInput{Key: key, Name: s.Name + ": processen" + state, Type: "agent", ValueType: "unsigned",
			Delay: s.Delay, Description: "Uit Nagios: " + c.Name})
		thresholds("aantal processen"+state, "last("+ref(key)+")", f.get("-w", "--warning"), f.get("-c", "--critical"))
		return m, nil
	}
	return m, fmt.Errorf("geen vertaling voor %s; maak er zelf een item voor", c.Plugin)
}

func orDef(v, d string) string {
	if v == "" {
		return d
	}
	return v
}
