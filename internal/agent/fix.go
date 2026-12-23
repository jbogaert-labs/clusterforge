package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Veilige oplossingen (fase 27 M6, protocol 44). De agent kent zelf wat
// elke regel schrijft; de server kiest alleen welke regels uit
// protocol.FixableRules. SSH krijgt een terugdraaitimer (systemd-run): wie
// zich buitensluit, krijgt na een paar minuten de oude instellingen terug.

const (
	// 00-: sshd neemt de eerste waarde die het leest; met 00 komt onze
	// drop-in vóór bv. 50-cloud-init.conf (bug 13/12). Oudere agents
	// schreven 01-clusterforge.conf; die wordt samengevoegd en weggehaald.
	fixSSHDropIn    = "/etc/ssh/sshd_config.d/00-clusterforge.conf"
	fixSSHDropInOld = "/etc/ssh/sshd_config.d/01-clusterforge.conf"
	fixSSHConfig    = "/etc/ssh/sshd_config"
	fixSSHConfigDir = "/etc/ssh/sshd_config.d"
	fixSysctlFile   = "/etc/sysctl.d/90-clusterforge.conf"
	fixStateDir     = "/var/lib/clusterforge/fix"
	// fixSSHBackup: de back-up van vóór protocol 68 (één bestand).
	fixSSHBackup = fixStateDir + "/sshd-backup.conf"
	// fixSSHFiles: per bestand dat een SSH-wijziging raakt de inhoud van
	// vóór de eerste wachtende wijziging (<naam> of <naam>.absent);
	// fixSSHManifest de lijst van die bestanden.
	fixSSHFiles     = fixStateDir + "/ssh-files"
	fixSSHManifest  = fixStateDir + "/ssh-files.list"
	fixSSHScript    = fixStateDir + "/ssh-rollback.sh"
	fixRollbackUnit = "cf-ssh-rollback"
)

const fixHeader = "# Beheerd door ClusterForge (Kwetsbaarheden → Verharding).\n# ClusterForge past alleen zijn eigen regels aan; wat je zelf toevoegt blijft staan.\n"

type kv struct{ key, val string }

var fixSSH = map[string][]kv{
	"ssh-root-login":      {{"PermitRootLogin", "prohibit-password"}},
	"ssh-empty-passwords": {{"PermitEmptyPasswords", "no"}},
	"ssh-password-auth":   {{"PasswordAuthentication", "no"}, {"KbdInteractiveAuthentication", "no"}},
	"ssh-max-auth-tries":  {{"MaxAuthTries", "3"}},
	"ssh-x11":             {{"X11Forwarding", "no"}},
	// ssh-weak-crypto: berekend uit wat sshd nu aanbiedt, zonder de
	// zwakke algoritmen (zie weakSSH).
	"ssh-weak-crypto": nil,
}

// weakSSH zijn de zwakke delen per sshd-sleutel (zelfde als de regel op
// de server).
var weakSSH = []struct {
	key   string
	parts []string
}{
	{"Ciphers", []string{"cbc", "3des", "arcfour", "blowfish"}},
	{"MACs", []string{"md5", "hmac-sha1", "umac-64"}},
	{"KexAlgorithms", []string{"group1-", "group14-sha1", "group-exchange-sha1"}},
}

var fixSysctl = map[string][]kv{
	"net-redirects": {{"net.ipv4.conf.all.accept_redirects", "0"}, {"net.ipv4.conf.default.accept_redirects", "0"},
		{"net.ipv6.conf.all.accept_redirects", "0"}, {"net.ipv6.conf.default.accept_redirects", "0"}},
	"net-redirects6":     {{"net.ipv6.conf.all.accept_redirects", "0"}, {"net.ipv6.conf.default.accept_redirects", "0"}},
	"net-source-route":   {{"net.ipv4.conf.all.accept_source_route", "0"}, {"net.ipv4.conf.default.accept_source_route", "0"}},
	"net-send-redirects": {{"net.ipv4.conf.all.send_redirects", "0"}, {"net.ipv4.conf.default.send_redirects", "0"}},
	// 2 (los): werkt ook met keepalived en asymmetrische routes.
	"net-rp-filter":      {{"net.ipv4.conf.all.rp_filter", "2"}, {"net.ipv4.conf.default.rp_filter", "2"}},
	"net-syncookies":     {{"net.ipv4.tcp_syncookies", "1"}},
	"net-martians":       {{"net.ipv4.conf.all.log_martians", "1"}, {"net.ipv4.conf.default.log_martians", "1"}},
	"net-icmp-broadcast": {{"net.ipv4.icmp_echo_ignore_broadcasts", "1"}},
	"kern-aslr":          {{"kernel.randomize_va_space", "2"}},
	// 2 en niet 1: met 1 kan het pas na een herstart terug.
	"kern-bpf":       {{"kernel.unprivileged_bpf_disabled", "2"}},
	"kern-links":     {{"fs.protected_symlinks", "1"}, {"fs.protected_hardlinks", "1"}},
	"kern-kptr":      {{"kernel.kptr_restrict", "1"}},
	"kern-dmesg":     {{"kernel.dmesg_restrict", "1"}},
	"kern-ptrace":    {{"kernel.yama.ptrace_scope", "1"}},
	"kern-suid-dump": {{"fs.suid_dumpable", "0"}},
}

type fileFix struct {
	path         string
	mode         os.FileMode
	owner, group string
}

var fixFiles = map[string]fileFix{
	"file-shadow":      {"/etc/shadow", 0o640, "root", "shadow"},
	"file-gshadow":     {"/etc/gshadow", 0o640, "root", "shadow"},
	"file-passwd":      {"/etc/passwd", 0o644, "root", "root"},
	"file-sshd-config": {"/etc/ssh/sshd_config", 0o600, "root", "root"},
	"file-sudoers":     {"/etc/sudoers", 0o440, "root", "root"},
}

var fixServices = map[string]bool{"svc-telnet": true, "svc-fail2ban": true}

func (a *Agent) fix(ctx context.Context, spec *protocol.FixSpec) (*protocol.FixResult, error) {
	if spec == nil || len(spec.Rules) == 0 {
		return nil, errors.New("geen regels om op te lossen")
	}
	after := protocol.FixRollbackDefault
	if spec.RollbackAfter > 0 {
		after = time.Duration(spec.RollbackAfter) * time.Second
	}
	if after < protocol.FixRollbackMin || after > protocol.FixRollbackMax {
		return nil, fmt.Errorf("terugdraaitimer moet tussen %s en %s liggen", protocol.FixRollbackMin, protocol.FixRollbackMax)
	}
	res := &protocol.FixResult{Outcomes: []protocol.FixOutcome{}}
	var ssh, sysctl []string
	seen := map[string]bool{}
	for _, r := range spec.Rules {
		if seen[r] {
			continue
		}
		seen[r] = true
		_, isSSH := fixSSH[r]
		switch {
		case !slices.Contains(protocol.FixableRules, r):
			res.Outcomes = append(res.Outcomes, protocol.FixOutcome{Rule: r, Error: "deze regel lost ClusterForge niet zelf op"})
		case isSSH:
			ssh = append(ssh, r)
		case fixSysctl[r] != nil:
			sysctl = append(sysctl, r)
		case fixFiles[r].path != "":
			res.Outcomes = append(res.Outcomes, a.fixFile(r, fixFiles[r]))
		case fixServices[r]:
			res.Outcomes = append(res.Outcomes, a.fixService(ctx, r))
		default:
			res.Outcomes = append(res.Outcomes, protocol.FixOutcome{Rule: r, Error: "deze agent kent die oplossing niet"})
		}
	}
	if len(sysctl) > 0 {
		res.Outcomes = append(res.Outcomes, a.fixSysctl(ctx, sysctl)...)
	}
	if len(ssh) > 0 {
		outs, pending := a.fixSSH(ctx, ssh, after)
		res.Outcomes = append(res.Outcomes, outs...)
		if pending {
			at := time.Now().Add(after).UTC().Truncate(time.Second)
			res.SSHPending, res.RollbackAt = true, &at
		}
	}
	return res, nil
}

// mergeConf zet de sleutels van kvs in content: een bestaande regel met die
// sleutel wordt vervangen, een nieuwe komt achteraan. sshd: "Sleutel
// waarde" (hoofdletterongevoelig); sysctl: "sleutel = waarde".
func mergeConf(content string, kvs []kv, sysctl bool) string {
	keyOf := func(line string) string {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, ";") {
			return ""
		}
		if sysctl {
			k, _, _ := strings.Cut(l, "=")
			return strings.TrimSpace(k)
		}
		if f := strings.Fields(l); len(f) > 0 {
			return strings.ToLower(f[0])
		}
		return ""
	}
	format := func(x kv) string {
		if sysctl {
			return x.key + " = " + x.val
		}
		return x.key + " " + x.val
	}
	if content == "" {
		content = fixHeader
	}
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	for _, x := range kvs {
		want := x.key
		if !sysctl {
			want = strings.ToLower(x.key)
		}
		done := false
		for i, l := range lines {
			if keyOf(l) == want {
				if done {
					lines[i] = "\x00" // dubbel: alleen de eerste telt bij sshd
					continue
				}
				lines[i], done = format(x), true
			}
		}
		if !done {
			lines = append(lines, format(x))
		}
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if l != "\x00" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n") + "\n"
}

func (a *Agent) fixSysctl(ctx context.Context, rules []string) []protocol.FixOutcome {
	outs := make([]protocol.FixOutcome, 0, len(rules))
	fail := func(err error) []protocol.FixOutcome {
		for _, r := range rules {
			outs = append(outs, protocol.FixOutcome{Rule: r, Error: err.Error()})
		}
		return outs
	}
	p, err := a.path(fixSysctlFile)
	if err != nil {
		return fail(err)
	}
	old, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fail(err)
	}
	var all []kv
	for _, r := range rules {
		all = append(all, fixSysctl[r]...)
	}
	if err := writeFileAtomic(p, []byte(mergeConf(string(old), all, true)), 0o644); err != nil {
		return fail(fmt.Errorf("%s schrijven: %w", fixSysctlFile, err))
	}
	for _, r := range rules {
		o := protocol.FixOutcome{Rule: r}
		var errs []string
		for _, x := range fixSysctl[r] {
			if out, err := a.exec(ctx, "sysctl", "-w", x.key+"="+x.val); err != nil {
				errs = append(errs, x.key+": "+dpkgError(out, err))
				continue
			}
			o.Changed = append(o.Changed, x.key+" = "+x.val)
		}
		if len(errs) > 0 {
			o.Error = "staat in " + fixSysctlFile + " maar kon nu niet gezet worden (" + strings.Join(errs, "; ") + ")"
		} else {
			o.OK = true
		}
		outs = append(outs, o)
	}
	return outs
}

// fixFile maakt de rechten alleen strenger, nooit ruimer.
func (a *Agent) fixFile(rule string, f fileFix) protocol.FixOutcome {
	o := protocol.FixOutcome{Rule: rule}
	p, err := a.path(f.path)
	if err != nil {
		o.Error = err.Error()
		return o
	}
	fi, err := os.Stat(p)
	if err != nil {
		o.Error = err.Error()
		return o
	}
	c := a.Collector
	if c == nil {
		c = &Collector{Root: a.Root}
	}
	uid, gid := idOf(c.read("/etc/passwd"), f.owner), idOf(c.read("/etc/group"), f.group)
	if uid < 0 || gid < 0 {
		o.Error = fmt.Sprintf("gebruiker %s of groep %s bestaat niet", f.owner, f.group)
		return o
	}
	if err := os.Chown(p, uid, gid); err != nil {
		o.Error = err.Error()
		return o
	}
	mode := fi.Mode().Perm() & f.mode
	if err := os.Chmod(p, mode); err != nil {
		o.Error = err.Error()
		return o
	}
	o.OK, o.Changed = true, []string{fmt.Sprintf("%s: %s:%s %04o", f.path, f.owner, f.group, uint32(mode))}
	return o
}

// idOf zoekt de uid of gid van name in /etc/passwd of /etc/group; -1 als
// die er niet is.
func idOf(file, name string) int {
	for _, line := range strings.Split(file, "\n") {
		f := strings.Split(line, ":")
		if len(f) >= 3 && f[0] == name {
			if n, err := strconv.Atoi(f[2]); err == nil {
				return n
			}
		}
	}
	return -1
}

func (a *Agent) fixService(ctx context.Context, rule string) protocol.FixOutcome {
	o := protocol.FixOutcome{Rule: rule}
	active := func(u string) bool {
		out, _ := a.exec(ctx, "systemctl", "is-active", u)
		return strings.TrimSpace(string(out)) == "active"
	}
	var units []string
	switch rule {
	case "svc-telnet":
		units = []string{"telnet.socket", "rsh.socket"}
	case "svc-fail2ban":
		if !active("crowdsec") {
			o.Error = "CrowdSec draait niet; fail2ban blijft aan tot CrowdSec actief is"
			return o
		}
		units = []string{"fail2ban"}
	}
	for _, u := range units {
		if !active(u) {
			continue
		}
		if out, err := a.exec(ctx, "systemctl", "disable", "--now", u); err != nil {
			o.Error = u + ": " + dpkgError(out, err)
			return o
		}
		o.Changed = append(o.Changed, u+" uitgezet")
	}
	o.OK = true
	if len(o.Changed) == 0 {
		o.Changed = []string{"draaide al niet meer"}
	}
	return o
}

var reSSHInclude = regexp.MustCompile(`(?mi)^\s*Include\s+\S*sshd_config\.d/`)

// dropWeak haalt de zwakke algoritmen uit een kommalijst van sshd -T.
func dropWeak(list string, parts []string) (kept, removed []string) {
	for _, x := range strings.Split(list, ",") {
		x = strings.TrimSpace(x)
		if x == "" {
			continue
		}
		weak := false
		for _, p := range parts {
			if strings.Contains(x, p) {
				weak = true
				break
			}
		}
		if weak {
			removed = append(removed, x)
		} else {
			kept = append(kept, x)
		}
	}
	return kept, removed
}

// hasAuthorizedKeys: heeft root of een gebruiker met login-shell een
// niet-lege authorized_keys? Zonder sleutel geen wachtwoorden uitzetten.
func hasAuthorizedKeys(c *Collector) bool {
	for _, line := range strings.Split(c.read("/etc/passwd"), "\n") {
		f := strings.Split(line, ":")
		if len(f) < 7 || f[5] == "" {
			continue
		}
		sh := f[6]
		if f[0] != "root" && (sh == "" || strings.HasSuffix(sh, "nologin") || strings.HasSuffix(sh, "/false")) {
			continue
		}
		for _, name := range []string{"authorized_keys", "authorized_keys2"} {
			for _, l := range strings.Split(c.read(filepath.Join(f[5], ".ssh", name)), "\n") {
				l = strings.TrimSpace(l)
				if l != "" && !strings.HasPrefix(l, "#") {
					return true
				}
			}
		}
	}
	return false
}

// hasRootAuthorizedKeys: heeft root zelf een niet-lege authorized_keys?
func hasRootAuthorizedKeys(c *Collector) bool {
	for _, line := range strings.Split(c.read("/etc/passwd"), "\n") {
		f := strings.Split(line, ":")
		if len(f) < 7 || f[0] != "root" || f[5] == "" {
			continue
		}
		return keysIn(c, f[5])
	}
	return false
}

func keysIn(c *Collector, home string) bool {
	for _, name := range []string{"authorized_keys", "authorized_keys2"} {
		for _, l := range strings.Split(c.read(filepath.Join(home, ".ssh", name)), "\n") {
			l = strings.TrimSpace(l)
			if l != "" && !strings.HasPrefix(l, "#") {
				return true
			}
		}
	}
	return false
}

func (a *Agent) sshRollbackPending(ctx context.Context) bool {
	out, _ := a.exec(ctx, "systemctl", "is-active", fixRollbackUnit+".timer")
	return strings.TrimSpace(string(out)) == "active"
}

// ensureRunSSHD maakt /run/sshd, zoals het sshd-pakket bij het starten
// doet. Zonder die map weigeren sshd -t en sshd -T ("Missing privilege
// separation directory"), bv. bij socket-activatie (bug 13/12).
func (a *Agent) ensureRunSSHD() {
	if p, err := a.path("/run/sshd"); err == nil {
		_ = os.MkdirAll(p, 0o755)
	}
}

func (a *Agent) sshUnitActive(ctx context.Context, unit string) bool {
	out, _ := a.exec(ctx, "systemctl", "is-active", unit)
	return strings.TrimSpace(string(out)) == "active"
}

// reloadSSH laat sshd de nieuwe instellingen lezen. Draait ssh.service,
// dan herladen. Met socket-activatie (ssh.socket actief, ssh.service
// niet) start elke nieuwe verbinding een sshd die de config opnieuw
// leest: niets te herladen (bug 13/12: "ssh.service is not active, cannot
// reload"). note zegt wat er gebeurde.
func (a *Agent) reloadSSH(ctx context.Context) (note string, err error) {
	for _, u := range []string{"ssh", "sshd"} {
		if a.sshUnitActive(ctx, u+".service") {
			out, err := a.exec(ctx, "systemctl", "reload", u)
			if err != nil {
				return "", errors.New("sshd herladen mislukt: " + dpkgError(out, err))
			}
			return u + ".service herladen", nil
		}
	}
	for _, u := range []string{"ssh.socket", "sshd.socket"} {
		if a.sshUnitActive(ctx, u) {
			return u + " actief (socket-activatie): nieuwe verbindingen lezen de config opnieuw", nil
		}
	}
	// Onbekende opstelling: zoals vroeger gewoon proberen.
	out, err := a.exec(ctx, "systemctl", "reload", "ssh")
	if err == nil {
		return "ssh herladen", nil
	}
	if out2, err2 := a.exec(ctx, "systemctl", "reload", "sshd"); err2 == nil {
		return "sshd herladen", nil
	} else if len(out2) > 0 {
		out = out2
	}
	return "", errors.New("sshd draait niet (ssh.service en ssh.socket inactief) en herladen mislukt: " + dpkgError(out, err))
}

// sshEffective: zet sshd -T de waarde zoals gevraagd?
func sshEffective(cur map[string]string, x kv) bool {
	v := strings.ToLower(cur[strings.ToLower(x.key)])
	want := strings.ToLower(x.val)
	if want == "prohibit-password" && v == "without-password" {
		return true
	}
	return v == want
}

// sshFileKey is de naam van een back-up in fixSSHFiles.
func sshFileKey(p string) string { return strings.ReplaceAll(strings.TrimPrefix(p, "/"), "/", "%") }

// sshConflicts zoekt regels buiten een Match-blok die een van keys eerder
// zetten dan onze drop-in: in sshd_config vóór de Include-regel, en in
// drop-ins die alfabetisch vóór de onze komen. Geeft per bestand de nieuwe
// inhoud met die regels uitgecommentarieerd (bug 13/12: "een ander bestand
// zet het eerder").
func (a *Agent) sshConflicts(c *Collector, keys []string) map[string]string {
	lower := map[string]bool{}
	for _, k := range keys {
		lower[strings.ToLower(k)] = true
	}
	out := map[string]string{}
	scan := func(path, content string, stopAtInclude bool) {
		lines := strings.Split(content, "\n")
		changed, inMatch := false, false
		for i, l := range lines {
			f := strings.Fields(strings.TrimSpace(l))
			if len(f) == 0 || strings.HasPrefix(f[0], "#") {
				continue
			}
			k := strings.ToLower(f[0])
			if stopAtInclude && k == "include" && reSSHInclude.MatchString(l) {
				break
			}
			if k == "match" {
				inMatch = true
			}
			if inMatch || !lower[k] {
				continue
			}
			lines[i], changed = "# Uitgezet door ClusterForge (Verharding, zie "+fixSSHDropIn+"): "+strings.TrimSpace(l), true
		}
		if changed {
			out[path] = strings.Join(lines, "\n")
		}
	}
	scan(fixSSHConfig, c.read(fixSSHConfig), true)
	if dir, err := a.path(fixSSHConfigDir); err == nil {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			name := e.Name()
			p := fixSSHConfigDir + "/" + name
			if e.IsDir() || !strings.HasSuffix(name, ".conf") || p == fixSSHDropIn || p == fixSSHDropInOld || name >= filepath.Base(fixSSHDropIn) {
				continue
			}
			scan(p, c.read(p), false)
		}
	}
	return out
}

// fixSSH schrijft de SSH-instellingen in de drop-in, controleert met
// sshd -t, zet de terugdraaitimer en laat sshd ze lezen. pending is true
// als de instellingen veranderd zijn en de timer loopt. Wacht er al een
// wijziging, dan komt deze erbij: de timer begint opnieuw en terugdraaien
// zet alles terug naar vóór de eerste (bug 13/12).
func (a *Agent) fixSSH(ctx context.Context, rules []string, after time.Duration) ([]protocol.FixOutcome, bool) {
	outs := make([]protocol.FixOutcome, 0, len(rules))
	failAll := func(msg string) ([]protocol.FixOutcome, bool) {
		for _, r := range rules {
			outs = append(outs, protocol.FixOutcome{Rule: r, Error: msg})
		}
		return outs, false
	}
	c := a.Collector
	if c == nil {
		c = &Collector{Root: a.Root}
	}
	a.ensureRunSSHD()
	stateDir, err := a.path(fixStateDir)
	if err != nil {
		return failAll(err.Error())
	}
	manifest := filepath.Join(stateDir, filepath.Base(fixSSHManifest))
	filesDir := filepath.Join(stateDir, filepath.Base(fixSSHFiles))
	pending := a.sshRollbackPending(ctx)
	if pending {
		if _, err := os.Stat(manifest); err != nil {
			return failAll("er wacht nog een SSH-wijziging van een oudere agentversie op bevestiging; bevestig of draai die eerst terug")
		}
	}
	if !reSSHInclude.MatchString(c.read(fixSSHConfig)) {
		return failAll("/etc/ssh/sshd_config leest /etc/ssh/sshd_config.d/ niet in (geen Include-regel); pas dit met de hand aan")
	}
	out, err := a.exec(ctx, "sshd", "-T")
	if err != nil {
		return failAll("sshd -T: " + dpkgError(out, err))
	}
	cur := parseSSHD(out)

	var all []kv
	want := map[string][]kv{}
	for _, r := range rules {
		switch r {
		case "ssh-weak-crypto":
			var list []kv
			for _, w := range weakSSH {
				kept, removed := dropWeak(cur[strings.ToLower(w.key)], w.parts)
				if len(removed) == 0 {
					continue
				}
				if len(kept) == 0 {
					list = nil
					break
				}
				list = append(list, kv{w.key, strings.Join(kept, ",")})
			}
			if len(list) == 0 {
				outs = append(outs, protocol.FixOutcome{Rule: r, Error: "geen sterke algoritmen over om te houden, of niets zwaks gevonden"})
				continue
			}
			want[r] = list
		case "ssh-root-login":
			// PermitRootLogin prohibit-password locks out whoever logs in
			// as root with a password: only with a key for root itself.
			if !hasRootAuthorizedKeys(c) {
				outs = append(outs, protocol.FixOutcome{Rule: r,
					Error: "root heeft geen authorized_keys; zet eerst een sleutel voor root, anders kan wie als root met een wachtwoord inlogt niet meer binnen"})
				continue
			}
			want[r] = fixSSH[r]
		case "ssh-password-auth":
			if !hasAuthorizedKeys(c) {
				outs = append(outs, protocol.FixOutcome{Rule: r,
					Error: "geen enkele authorized_keys gevonden (root of gebruikers met login-shell); zet eerst een sleutel, anders sluit je jezelf buiten"})
				continue
			}
			want[r] = fixSSH[r]
		default:
			want[r] = fixSSH[r]
		}
		all = append(all, want[r]...)
	}
	if len(all) == 0 {
		return outs, false
	}

	// Nieuwe inhoud per bestand ("" met del = weghalen).
	type change struct {
		content string
		del     bool
	}
	changes := map[string]change{}
	read := func(p string) (string, bool, error) {
		q, err := a.path(p)
		if err != nil {
			return "", false, err
		}
		b, err := os.ReadFile(q)
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return string(b), err == nil, err
	}
	cfOld, cfExists, err := read(fixSSHDropIn)
	if err != nil {
		return failAll(err.Error())
	}
	base := cfOld
	if legacy, ok, err := read(fixSSHDropInOld); err != nil {
		return failAll(err.Error())
	} else if ok {
		if !cfExists {
			base = legacy
		}
		changes[fixSSHDropInOld] = change{del: true}
	}
	next := mergeConf(base, all, false)
	if !cfExists || next != cfOld {
		changes[fixSSHDropIn] = change{content: next}
	}
	keys := make([]string, 0, len(all))
	for _, x := range all {
		keys = append(keys, x.key)
	}
	for p, content := range a.sshConflicts(c, keys) {
		changes[p] = change{content: content}
	}
	if len(changes) == 0 {
		for r, list := range want {
			outs = append(outs, protocol.FixOutcome{Rule: r, OK: true, Changed: []string{"stond al in " + fixSSHDropIn + " (" + kvText(list) + ")"}})
		}
		return outs, false
	}

	// Back-ups: wat er stond vóór de eerste wachtende wijziging blijft
	// staan; alleen nieuwe bestanden komen erbij.
	if err := os.MkdirAll(filesDir, 0o700); err != nil {
		return failAll(err.Error())
	}
	if !pending {
		_ = os.RemoveAll(filesDir)
		_ = os.Remove(manifest)
		if err := os.MkdirAll(filesDir, 0o700); err != nil {
			return failAll(err.Error())
		}
	}
	var listed []string
	if b, err := os.ReadFile(manifest); err == nil {
		listed = strings.Fields(string(b))
	}
	before := map[string]*string{} // inhoud vóór deze wijziging (nil = bestond niet)
	paths := make([]string, 0, len(changes))
	for p := range changes {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		content, ok, err := read(p)
		if err != nil {
			return failAll(err.Error())
		}
		if ok {
			before[p] = &content
		} else {
			before[p] = nil
		}
		if slices.Contains(listed, p) {
			continue
		}
		key := filepath.Join(filesDir, sshFileKey(p))
		if ok {
			err = os.WriteFile(key, []byte(content), 0o600)
		} else {
			err = os.WriteFile(key+".absent", nil, 0o600)
		}
		if err != nil {
			return failAll(err.Error())
		}
		listed = append(listed, p)
	}
	if err := os.WriteFile(manifest, []byte(strings.Join(listed, "\n")+"\n"), 0o600); err != nil {
		return failAll(err.Error())
	}
	restore := func() {
		for p, b := range before {
			q, err := a.path(p)
			if err != nil {
				continue
			}
			if b == nil {
				_ = os.Remove(q)
			} else {
				_ = writeFileAtomic(q, []byte(*b), 0o644)
			}
		}
	}
	for _, p := range paths {
		q, err := a.path(p)
		if err == nil {
			ch := changes[p]
			if ch.del {
				err = os.Remove(q)
			} else {
				err = writeFileAtomic(q, []byte(ch.content), 0o644)
			}
		}
		if err != nil {
			restore()
			return failAll(fmt.Sprintf("%s schrijven: %v", p, err))
		}
	}
	if out, err := a.exec(ctx, "sshd", "-t"); err != nil {
		restore()
		return failAll("sshd -t keurt de nieuwe instellingen af, niets gewijzigd: " + dpkgError(out, err))
	}

	// Terugdraaitimer vóór het herladen.
	script := filepath.Join(stateDir, filepath.Base(fixSSHScript))
	if err := os.WriteFile(script, []byte(rollbackScript(listed)), 0o700); err != nil {
		restore()
		return failAll(err.Error())
	}
	if pending {
		_, _ = a.exec(ctx, "systemctl", "stop", fixRollbackUnit+".timer")
	}
	secs := strconv.Itoa(int(after / time.Second))
	if out, err := a.exec(ctx, "systemd-run", "--unit="+fixRollbackUnit, "--on-active="+secs+"s", "--timer-property=AccuracySec=1s",
		"--description=ClusterForge: SSH-wijziging terugdraaien als ze niet bevestigd wordt", "/bin/sh", fixSSHScript); err != nil {
		restore()
		if pending {
			// De eerdere wijziging heeft geen timer meer: helemaal terug.
			_, _ = a.exec(ctx, "/bin/sh", fixSSHScript)
			return failAll("kon geen nieuwe terugdraaitimer zetten; alle wachtende SSH-wijzigingen zijn teruggedraaid: " + dpkgError(out, err))
		}
		return failAll("kon geen terugdraaitimer zetten, daarom niets gewijzigd: " + dpkgError(out, err))
	}
	reloadNote, err := a.reloadSSH(ctx)
	if err != nil {
		_, _ = a.exec(ctx, "systemctl", "stop", fixRollbackUnit+".timer")
		_, _ = a.exec(ctx, "/bin/sh", fixSSHScript)
		return failAll(err.Error() + "; oude instellingen teruggezet")
	}

	now := map[string]string{}
	if out, err := a.exec(ctx, "sshd", "-T"); err == nil {
		now = parseSSHD(out)
	}
	var extra []string
	for _, p := range paths {
		if p != fixSSHDropIn {
			if changes[p].del {
				extra = append(extra, p+" samengevoegd en weggehaald")
			} else {
				extra = append(extra, p+": eerdere waarde uitgezet")
			}
		}
	}
	for _, r := range rules {
		list, ok := want[r]
		if !ok {
			continue
		}
		o := protocol.FixOutcome{Rule: r, OK: true, Changed: append([]string{kvText(list), reloadNote}, extra...)}
		for _, x := range list {
			if r == "ssh-weak-crypto" {
				for _, w := range weakSSH {
					if w.key == x.key {
						if _, removed := dropWeak(now[strings.ToLower(x.key)], w.parts); len(removed) > 0 {
							o.OK, o.Error = false, x.key+" bevat nog "+strings.Join(removed, ",")+"; een Match-blok of ander bestand zet het anders"
						}
					}
				}
				continue
			}
			if !sshEffective(now, x) {
				o.OK, o.Error = false, fmt.Sprintf("sshd gebruikt nog %s %s: een Match-blok of een Include buiten sshd_config.d zet het anders", x.key, orDashAgent(now[strings.ToLower(x.key)]))
			}
		}
		outs = append(outs, o)
	}
	return outs, true
}

func orDashAgent(s string) string {
	if s == "" {
		return "–"
	}
	return s
}

func kvText(list []kv) string {
	parts := make([]string, len(list))
	for i, x := range list {
		v := x.val
		if len(v) > 60 {
			v = v[:57] + "…"
		}
		parts[i] = x.key + " " + v
	}
	return strings.Join(parts, ", ")
}

// rollbackScript zet elk bestand uit files terug zoals het was vóór de
// eerste wachtende wijziging, en laat sshd de config opnieuw lezen
// (herladen als ssh.service draait; met socket-activatie hoeft dat niet).
func rollbackScript(files []string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n# ClusterForge: SSH-wijziging terugdraaien (niet op tijd bevestigd).\nmkdir -p /run/sshd\n")
	for _, p := range files {
		k := fixSSHFiles + "/" + sshFileKey(p)
		fmt.Fprintf(&b, "if [ -f '%s' ]; then cp '%s' '%s'; elif [ -f '%s.absent' ]; then rm -f '%s'; fi\n", k, k, p, k, p)
	}
	b.WriteString(`if systemctl is-active -q ssh.service; then systemctl reload ssh
elif systemctl is-active -q sshd.service; then systemctl reload sshd
fi
rm -rf ` + fixSSHFiles + ` ` + fixSSHManifest + ` ` + fixSSHBackup + ` ` + fixSSHScript + `
`)
	return b.String()
}

// fixConfirm houdt de SSH-wijziging.
func (a *Agent) fixConfirm(ctx context.Context) error {
	if !a.sshRollbackPending(ctx) {
		return errors.New("er wacht geen SSH-wijziging; de timer liep misschien al af en zette de oude instellingen terug")
	}
	if out, err := a.exec(ctx, "systemctl", "stop", fixRollbackUnit+".timer"); err != nil {
		return errors.New("timer stoppen mislukt: " + dpkgError(out, err))
	}
	for _, p := range []string{fixSSHBackup, fixSSHScript, fixSSHManifest, fixSSHFiles} {
		if q, err := a.path(p); err == nil {
			_ = os.RemoveAll(q)
		}
	}
	return nil
}

// fixRollback zet de SSH-wijziging meteen terug.
func (a *Agent) fixRollback(ctx context.Context) error {
	if !a.sshRollbackPending(ctx) {
		return errors.New("er wacht geen SSH-wijziging; de timer liep misschien al af en zette de oude instellingen terug")
	}
	_, _ = a.exec(ctx, "systemctl", "stop", fixRollbackUnit+".timer")
	if out, err := a.exec(ctx, "/bin/sh", fixSSHScript); err != nil {
		return errors.New("terugdraaien mislukt: " + dpkgError(out, err))
	}
	return nil
}
