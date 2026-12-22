package commands

import (
	"regexp"
	"strings"
)

// Testlijst 2.2 en 2.3: een leescommando (pvesm status, df, systemctl
// status, ...) verandert niets. Zo'n commando loopt op alle nodes door, ook
// als het op een node faalt, en heeft een korte tijdslimiet per node, zodat
// één hangende host (een offline opslag achter pvesm status) de rest niet
// ophoudt.

// ReadTimeoutSeconds is de tijdslimiet per node voor een leescommando.
const ReadTimeoutSeconds = 120

// A command counts as read-only only when its program, its subcommand and
// every option are on the allowlist below (security review CF-05). Anything
// not listed means "may change something", and the command then gets the
// normal confirmation and stop-on-error behaviour.
//
// rule describes the arguments a program may get:
//   - any: the program has no option that changes the system, so all
//     arguments are fine (text tools such as cat, grep and ps).
//   - subs: the first operand must be one of these subcommands; with
//     subOptional the program may also run without one. afterSubAny accepts
//     any argument after a listed subcommand (read subcommands of Proxmox
//     and Docker tools have no option that writes).
//   - short: short options without a value; shortVal: short options whose
//     value follows (in the same word or the next); shortOpt: short options
//     with an optional value in the same word only.
//   - long / longVal: long options, alone or as --name=value; a longVal
//     option takes the next word as its value when it has no "=".
//   - operands: how many non-option arguments are allowed (-1 = any).
//   - numeric: a bare number such as -20 is allowed (head -20, journalctl -b -1).
//   - operand / value: extra checks on an operand or an option's value.
//   - custom: decides by itself.
type rule struct {
	any             bool
	subs            []string
	subOptional     bool
	afterSubAny     bool
	short, shortVal string
	shortOpt        string
	long, longVal   []string
	operands        int
	numeric         bool
	operand         func(string) bool
	value           func(opt, val string) bool
	custom          func(args []string) bool
}

var anyArgs = &rule{any: true}

// readSubs is a Proxmox, Docker or package tool limited to read subcommands.
func readSubs(subs ...string) *rule {
	return &rule{subs: subs, afterSubAny: true, operands: -1}
}

var readCmds = map[string]*rule{
	// Programs without an option that changes anything.
	"cat": anyArgs, "ls": anyArgs, "df": anyArgs, "du": anyArgs, "free": anyArgs, "uptime": anyArgs,
	"ps": anyArgs, "uname": anyArgs, "whoami": anyArgs, "id": anyArgs, "lsblk": anyArgs, "findmnt": anyArgs,
	"lscpu": anyArgs, "lsmod": anyArgs, "lspci": anyArgs, "lsusb": anyArgs, "netstat": anyArgs,
	"dig": anyArgs, "host": anyArgs, "nslookup": anyArgs, "grep": anyArgs, "egrep": anyArgs,
	"head": anyArgs, "tail": anyArgs, "wc": anyArgs, "cut": anyArgs, "tr": anyArgs, "echo": anyArgs,
	"printf": anyArgs, "stat": anyArgs, "which": anyArgs, "test": anyArgs, "true": anyArgs,
	"last": anyArgs, "who": anyArgs, "w": anyArgs, "getent": anyArgs,

	// file -C compiles a magic file; blkid -c/-g/-w write its cache.
	"file":  {short: "bLhikz0NprsS", shortVal: "mfFeP", long: []string{"--brief", "--mime", "--mime-type", "--mime-encoding", "--dereference", "--no-dereference", "--keep-going", "--special-files", "--uncompress", "--raw", "--separator", "--magic-file", "--files-from"}, operands: -1},
	"blkid": {short: "lpiV", shortVal: "osLUtn", long: []string{"--list-one", "--probe", "--info", "--output", "--match-tag", "--label", "--uuid", "--match-token", "--match-types"}, operands: -1},
	// top only in batch mode; its interactive keys can kill and renice.
	"top":  {short: "bcHiSsE", shortVal: "ndpoOuUwE", operands: 0},
	"ping": {short: "nqvD46aAU", shortVal: "cWiwsItlMQ", operands: 1},
	// sort -o and --compress-program write or run something.
	"sort": {short: "bdfgiMhnRrVcCsuz", shortVal: "kt", long: []string{"--ignore-leading-blanks", "--dictionary-order", "--ignore-case", "--general-numeric-sort", "--ignore-nonprinting", "--month-sort", "--human-numeric-sort", "--numeric-sort", "--reverse", "--version-sort", "--check", "--stable", "--unique", "--zero-terminated", "--random-sort"}, longVal: []string{"--key", "--field-separator"}, operands: -1},
	// uniq IN OUT writes OUT: at most one file.
	"uniq": {short: "cdDiuz", shortVal: "fsw", long: []string{"--count", "--repeated", "--all-repeated", "--ignore-case", "--unique", "--zero-terminated"}, longVal: []string{"--skip-fields", "--skip-chars", "--check-chars"}, operands: 1, numeric: true},
	// date only shows with a format (+...), never with a new time.
	"date": {short: "uR", shortVal: "dfr", shortOpt: "I", long: []string{"--utc", "--universal", "--rfc-email", "--iso-8601", "--rfc-3339", "--debug"}, longVal: []string{"--date", "--file", "--reference"}, operands: 1,
		operand: func(o string) bool { return strings.HasPrefix(o, "+") }},
	// hostname with an operand, -F or -b sets the name.
	"hostname":    {short: "IiAfsdyaVh", long: []string{"--ip-address", "--all-ip-addresses", "--fqdn", "--short", "--domain", "--alias", "--long", "--all-fqdns", "--yp", "--nis"}, operands: 0},
	"hostnamectl": {subs: []string{"status"}, subOptional: true, long: []string{"--static", "--transient", "--pretty", "--no-pager"}, longVal: []string{"--json"}, operands: 1},
	"timedatectl": {subs: []string{"status", "show", "list-timezones", "timesync-status", "show-timesync"}, subOptional: true, short: "a", shortVal: "p", long: []string{"--all", "--value", "--no-pager", "--monitor"}, longVal: []string{"--property"}, operands: 1},
	"journalctl": {short: "aefklmqrxN", shortVal: "uptoDMSUgF", shortOpt: "nb", numeric: true, operands: -1,
		long:    []string{"--all", "--follow", "--no-pager", "--pager-end", "--reverse", "--utc", "--dmesg", "--system", "--user", "--list-boots", "--disk-usage", "--catalog", "--no-hostname", "--full", "--no-full", "--merge", "--quiet", "--header", "--verify", "--lines", "--boot", "--case-sensitive", "--no-tail", "--show-cursor", "--fields"},
		longVal: []string{"--unit", "--user-unit", "--since", "--until", "--priority", "--output", "--identifier", "--grep", "--cursor", "--after-cursor", "--output-fields", "--field", "--directory", "--file", "--machine", "--facility"}},
	// dmesg -C/-c clear the buffer, -D/-E/-n change console logging.
	"dmesg": {short: "TkuxtHPrwdeJL", shortVal: "lfsF", long: []string{"--ctime", "--human", "--kernel", "--userspace", "--decode", "--follow", "--follow-new", "--color", "--nopager", "--json", "--notime", "--raw", "--show-delta", "--reltime"}, longVal: []string{"--level", "--facility", "--time-format", "--since", "--until", "--file", "--buffer-size"}, operands: 0},
	// ss -K kills sockets, -D writes a dump, -N switches namespace.
	"ss": {short: "HOnralotuwxSpsiemb46E0MZz", shortVal: "Af", long: []string{"--numeric", "--resolve", "--all", "--listening", "--options", "--extended", "--memory", "--processes", "--info", "--summary", "--tcp", "--udp", "--unix", "--raw", "--ipv4", "--ipv6", "--no-header", "--oneline", "--packet", "--sctp", "--dccp", "--vsock", "--tipc", "--xdp", "--mptcp", "--threads", "--cgroup", "--tos", "--bpf"}, longVal: []string{"--query", "--family"}, operands: -1},
	"systemctl": {subs: []string{"status", "is-active", "is-enabled", "is-failed", "is-system-running", "list-units", "list-unit-files", "list-timers", "list-sockets", "list-dependencies", "list-jobs", "show", "cat", "get-default"}, subOptional: true,
		short: "alqr", shortVal: "tpnoP", operands: -1,
		long:    []string{"--all", "--full", "--plain", "--no-legend", "--no-pager", "--value", "--failed", "--quiet", "--system", "--user", "--recursive", "--reverse", "--before", "--after", "--show-types"},
		longVal: []string{"--type", "--state", "--property", "--lines", "--output"}},
	// smartctl -t starts a self-test, -s/-S/-o change settings, -l scterc,N,N
	// and -l scttempint,N set values.
	"smartctl": {short: "aHixAcjV", shortVal: "dlnqf", long: []string{"--all", "--health", "--info", "--xall", "--attributes", "--capabilities", "--json", "--scan", "--scan-open"}, longVal: []string{"--device", "--log", "--nocheck", "--format", "--quietmode"}, operands: 1,
		value: func(opt, val string) bool { return !((opt == "-l" || opt == "--log") && strings.Contains(val, ",")) }},
	// sensors -s writes limits to the chips.
	"sensors": {short: "uAjfv", shortVal: "c", long: []string{"--no-adapter", "--fahrenheit", "--bus-list", "--version"}, longVal: []string{"--config-file"}, operands: -1},
	// curl only fetches over http(s); every option that sends, uploads or
	// writes a file is missing on purpose.
	"curl": {short: "sSfLkIvi46GgNq", shortVal: "mHAewxuEY", operands: -1,
		long:    []string{"--silent", "--show-error", "--fail", "--fail-with-body", "--location", "--insecure", "--head", "--include", "--verbose", "--ipv4", "--ipv6", "--get", "--compressed", "--http1.1", "--http2", "--no-buffer", "--no-progress-meter", "--globoff", "--location-trusted"},
		longVal: []string{"--max-time", "--connect-timeout", "--header", "--user-agent", "--referer", "--write-out", "--resolve", "--cacert", "--capath", "--pinnedpubkey", "--noproxy", "--proxy", "--retry", "--retry-delay", "--retry-max-time", "--unix-socket", "--user", "--cert", "--key", "--max-redirs", "--interface", "--dns-servers"},
		operand: func(o string) bool {
			l := strings.ToLower(o)
			return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || !strings.Contains(l, "://")
		},
		value: func(opt, val string) bool {
			// -w %output{file} writes the result to a file (curl 8.3+).
			return !((opt == "-w" || opt == "--write-out") && strings.Contains(val, "%output{"))
		}},
	"ip": {custom: ipReadOnly},

	"pvesm":      readSubs("status", "list", "path"),
	"pveam":      readSubs("list", "available"),
	"pct":        {subs: []string{"list", "status", "config", "listsnapshot", "pending"}, subOptional: true, afterSubAny: true, operands: -1},
	"qm":         {subs: []string{"list", "status", "config", "listsnapshot", "pending", "showcmd"}, subOptional: true, afterSubAny: true, operands: -1},
	"pvesh":      readSubs("get", "ls"),
	"pveversion": {short: "v", long: []string{"--verbose"}, operands: 0},
	"pvecm":      readSubs("status", "nodes"),
	"ha-manager": readSubs("status", "config"),
	"docker":     readSubs("ps", "inspect", "logs", "images", "info", "version", "stats", "top", "port"),
	"ufw":        {subs: []string{"status"}, subOptional: true, afterSubAny: true, operands: -1},
	"nft":        {subs: []string{"list"}, short: "anjsyc", afterSubAny: true, operands: -1},
	"apt":        readSubs("list", "policy", "show", "search", "depends", "rdepends"),
	"apt-cache":  readSubs("policy", "show", "search", "depends", "rdepends", "showpkg", "showsrc", "madison", "pkgnames", "stats"),
	"dpkg":       {custom: dpkgReadOnly},
	"zpool":      readSubs("status", "list", "iostat", "get", "history"),
	"zfs":        readSubs("list", "get"),
	"keepalived": {short: "v", long: []string{"--version"}, operands: 0},
	"haproxy":    {short: "vcq", shortVal: "f", operands: 0},
	"nginx":      {short: "tTvVq", shortVal: "c", operands: 0},
}

// splitCmds splits a script into commands. A single & (background) is a
// separator too: "echo ok & systemctl restart x" are two commands.
var splitCmds = regexp.MustCompile(`\|\||&&|[;|&\n]`)

// ReadOnly zegt of elk commando in het script alleen leest. Bij twijfel is
// het antwoord nee: dan blijft het gedrag van vroeger.
func ReadOnly(script string) bool {
	if strings.TrimSpace(script) == "" || strings.ContainsAny(script, "><`") || strings.Contains(script, "$(") {
		return false
	}
	any := false
	for _, part := range splitCmds.Split(script, -1) {
		part = strings.TrimSpace(part)
		if part == "" || strings.HasPrefix(part, "#") {
			continue
		}
		f := strings.Fields(part)
		for len(f) > 0 && (f[0] == "sudo" || f[0] == "timeout" || isDuration(f[0]) || f[0] == "set") {
			if f[0] == "set" {
				f = nil
				break
			}
			f = f[1:]
		}
		if len(f) == 0 {
			continue
		}
		r, ok := readCmds[f[0]]
		if !ok || !r.allows(f[1:]) {
			return false
		}
		any = true
	}
	return any
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func isDuration(s string) bool {
	if s == "" {
		return false
	}
	s = strings.TrimRight(s, "smhd")
	for _, r := range s {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	return s != ""
}

// allows says whether the arguments stay within the rule.
func (r *rule) allows(args []string) bool {
	if r.any {
		return true
	}
	// A variable can expand to any word, such as a subcommand.
	for _, a := range args {
		if strings.Contains(a, "$") {
			return false
		}
	}
	if r.custom != nil {
		return r.custom(args)
	}
	subSeen := r.subs == nil
	operands := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			// Everything after -- is an operand.
			for _, o := range args[i+1:] {
				if !r.takeOperand(o, &subSeen, &operands) {
					return false
				}
				if subSeen && r.afterSubAny && r.subs != nil {
					return true
				}
			}
			return subSeen || r.subOptional
		case strings.HasPrefix(a, "--"):
			name, val, hasVal := strings.Cut(a, "=")
			switch {
			case contains(r.long, name):
			case contains(r.longVal, name):
				if !hasVal {
					if i+1 >= len(args) {
						return false
					}
					i++
					val = args[i]
				}
			default:
				return false
			}
			if r.value != nil && !r.value(name, val) {
				return false
			}
		case len(a) > 1 && a[0] == '-' && !(r.numeric && isNumber(a[1:])):
			for k := 1; k < len(a); k++ {
				c := a[k]
				if strings.IndexByte(r.short, c) >= 0 {
					continue
				}
				opt := "-" + string(c)
				if strings.IndexByte(r.shortOpt, c) >= 0 {
					if r.value != nil && !r.value(opt, a[k+1:]) {
						return false
					}
					break
				}
				if strings.IndexByte(r.shortVal, c) < 0 {
					return false
				}
				val := a[k+1:]
				if val == "" {
					if i+1 >= len(args) {
						return false
					}
					i++
					val = args[i]
				}
				if r.value != nil && !r.value(opt, val) {
					return false
				}
				break
			}
		default:
			if !r.takeOperand(a, &subSeen, &operands) {
				return false
			}
			if r.subs != nil && r.afterSubAny && subSeen {
				return true
			}
		}
	}
	return subSeen || r.subOptional
}

// takeOperand checks one non-option argument: the subcommand first, then
// the count and the operand check.
func (r *rule) takeOperand(o string, subSeen *bool, n *int) bool {
	if !*subSeen {
		*subSeen = true
		return contains(r.subs, o)
	}
	*n++
	if r.operands >= 0 && *n > r.operands {
		return false
	}
	return r.operand == nil || r.operand(o)
}

func isNumber(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// ipReadOnly allows "ip [options] OBJECT [show|list|get ...]".
func ipReadOnly(args []string) bool {
	globals := []string{"-br", "-brief", "-4", "-6", "-s", "-stats", "-statistics", "-d", "-details", "-c", "-color", "-j", "-json", "-p", "-pretty", "-o", "-oneline", "-h", "-human", "-r", "-resolve"}
	objects := []string{"a", "addr", "address", "r", "ro", "route", "l", "link", "n", "neigh", "neighbor", "neighbour", "ru", "rule", "m", "maddr", "maddress", "netns", "-"}
	verbs := []string{"show", "sh", "list", "lst", "ls", "l", "get", "g"}
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		if !contains(globals, strings.SplitN(args[i], "=", 2)[0]) {
			return false
		}
		i++
	}
	if i >= len(args) || !contains(objects, args[i]) {
		return false
	}
	obj := args[i]
	i++
	if i >= len(args) {
		return true
	}
	if !contains(verbs, args[i]) {
		return false
	}
	if obj == "netns" && args[i] != "list" && args[i] != "ls" && args[i] != "lst" && args[i] != "l" {
		return false
	}
	return true
}

// dpkgReadOnly allows the query actions of dpkg.
func dpkgReadOnly(args []string) bool {
	if len(args) == 0 {
		return false
	}
	return contains([]string{"-l", "-s", "-L", "-S", "-p", "--list", "--status", "--listfiles", "--search", "--print-avail", "--get-selections", "--print-architecture", "--print-foreign-architectures", "--audit", "-C"}, args[0])
}
