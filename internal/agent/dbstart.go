package agent

// Een MariaDB die gefaald is bij het starten (6/12). HomeAssistant3 stond
// vier dagen op "mariadb gefaald": de Galera-joiner kreeg de SST, maar de
// unit van MariaDB (Debian 11.8.6, User=mysql) faalde daarna met "Failed
// to set environment: Access denied". ExecStartPre en ExecStartPost doen
// systemctl set-/unset-environment _WSREP_START_POSITION als mysql, en dat
// weigert systemd in een unprivileged LXC. De oplossing is een drop-in die
// dezelfde regels opnieuw zet, met '+' (als root) voor de regels met
// systemctl (protocol.StuckRootDropInName). De agent:
//
//   - rekent die drop-in uit uit `systemctl cat` (zonder de drop-in zelf),
//     zodat hij klopt voor elke versie van MariaDB en na elke update;
//   - leest bij een gefaalde unit de reden uit de journal en herkent de
//     bekende oorzaken (protocol.Fail*);
//   - lost op verzoek van de server een bekende oorzaak op en start de
//     unit opnieuw (StuckFixStart).
//
// cf-agent mariadb-systemd doet het eerste vanaf de opdrachtregel, voor de
// template.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const rootDropInHead = `# ClusterForge: de regels met systemctl als root ('+'). In een unprivileged
# LXC weigert systemd "systemctl set-environment" van de gebruiker mysql
# (Access denied) en dan start MariaDB niet. ClusterForge rekent dit bestand
# uit uit de unit en de andere drop-ins, en werkt het bij als die wijzigen.
# Weghalen: dit bestand en systemctl daemon-reload.
`

// rootDropIn rekent de drop-in uit uit de uitvoer van `systemctl cat`:
// de ExecStartPre= en ExecStartPost= zoals systemd ze samenstelt, met '+'
// voor elke regel met systemctl die nog niet als root loopt. Het bestand
// self (de drop-in zelf) telt niet mee. needed zegt of er zo'n regel was.
func rootDropIn(cat, self string) (content string, needed bool) {
	lists := map[string][]string{"ExecStartPre": nil, "ExecStartPost": nil}
	skip, inService := false, false
	var cont string
	sc := bufio.NewScanner(strings.NewReader(cat))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		raw := sc.Text()
		if cont == "" && strings.HasPrefix(raw, "# /") {
			p := strings.TrimSpace(raw[2:])
			if strings.HasSuffix(p, ".service") || strings.HasSuffix(p, ".conf") {
				skip, inService = p == self || strings.HasSuffix(p, "/"+protocol.StuckRootDropInName), false
				continue
			}
		}
		line := strings.TrimSpace(raw)
		if cont != "" && (strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";")) {
			continue
		}
		if before, ok := strings.CutSuffix(line, `\`); ok {
			cont += before + " "
			continue
		}
		line, cont = cont+line, ""
		if skip || line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			inService = line == "[Service]"
			continue
		}
		if !inService {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if _, want := lists[k]; !ok || !want {
			continue
		}
		if v == "" {
			lists[k] = nil
			continue
		}
		lists[k] = append(lists[k], v)
	}
	var b strings.Builder
	b.WriteString(rootDropInHead + "[Service]\n")
	for _, k := range []string{"ExecStartPre", "ExecStartPost"} {
		b.WriteString(k + "=\n")
		for _, v := range lists[k] {
			if asRoot, changed := execAsRoot(v); changed {
				v, needed = asRoot, true
			}
			b.WriteString(k + "=" + v + "\n")
		}
	}
	return b.String(), needed
}

// execAsRoot zet '+' voor een regel met systemctl, tenzij hij al als root
// loopt ('+', '!' of '!!').
func execAsRoot(v string) (string, bool) {
	prefix := v[:len(v)-len(strings.TrimLeft(v, "-@:+!"))]
	if strings.ContainsAny(prefix, "+!") || !strings.Contains(v, "systemctl") {
		return v, false
	}
	return "+" + v, true
}

// rootDropInState zegt wat de drop-in moet zijn en of hij bijgewerkt moet
// worden: er is een regel met systemctl die niet als root loopt, of het
// bestand staat er al en wijkt af.
func (a *Agent) rootDropInState(ctx context.Context, unit string) (path, want string, todo bool, err error) {
	path, err = a.path(filepath.Join("/etc/systemd/system", unit+".service.d", protocol.StuckRootDropInName))
	if err != nil {
		return "", "", false, err
	}
	out, err := a.dbRun(ctx, "systemctl", "cat", unit+".service")
	if err != nil {
		return "", "", false, fmt.Errorf("systemctl cat: %w", err)
	}
	want, needed := rootDropIn(string(out), "")
	cur, rerr := os.ReadFile(path)
	exists := rerr == nil
	return path, want, (needed || exists) && string(cur) != want, nil
}

// writeRootDropIn schrijft de drop-in als dat moet en doet daemon-reload.
func (a *Agent) writeRootDropIn(ctx context.Context, unit string) (bool, error) {
	path, want, todo, err := a.rootDropInState(ctx, unit)
	if err != nil || !todo {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
		return false, err
	}
	if _, err := a.dbRun(ctx, "systemctl", "daemon-reload"); err != nil {
		return true, fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	return true, nil
}

// MariaDBSystemctlRoot is cf-agent mariadb-systemd: de drop-in voor de unit
// van MariaDB schrijven (check: alleen zeggen of het moet). Zonder MariaDB
// is er niets te doen.
func MariaDBSystemctlRoot(ctx context.Context, check bool) (todo bool, msg string, err error) {
	a := &Agent{}
	units, err := a.dbUnits(ctx)
	if err != nil {
		return false, "", err
	}
	u, ok := mariaUnit(units)
	if !ok || u.Active == "" {
		return false, "geen MariaDB op deze node", nil
	}
	if check {
		_, _, todo, err := a.rootDropInState(ctx, u.Name)
		if todo {
			return true, "de drop-in " + protocol.StuckRootDropInName + " moet geschreven worden", err
		}
		return false, "in orde", err
	}
	changed, err := a.writeRootDropIn(ctx, u.Name)
	if changed {
		return true, "drop-in " + protocol.StuckRootDropInName + " geschreven voor " + u.Name + ".service", err
	}
	return false, "in orde", err
}

var (
	reStartAttempt   = regexp.MustCompile(`(?i)^Starting .*(mariadb|mysql)`)
	reSystemctlDenie = regexp.MustCompile(`(?i)environment.*access denied|access denied.*environment`)
	reDiskFull       = regexp.MustCompile(`(?i)no space left on device|errcode: 28|disk is full|disk full`)
	reRunDir         = regexp.MustCompile(`(?i)(/var)?/run/mysqld.*(errcode: 2\b|errcode: 13\b|no such file|permission denied)|bind on unix socket: (no such file|permission denied)`)
	reSST            = regexp.MustCompile(`(?i)WSREP_SST: \[ERROR\]|\bSST (failed|script aborted)|state transfer.*failed|failed to prepare for .* SST|sst .*(failed|aborted)`)
	reErrorLine      = regexp.MustCompile(`(?i)\[ERROR\]|\berror\b|access denied|failed`)
	reGenericFail    = regexp.MustCompile(`(?i)^(Failed to start |.*: (Failed with result|Main process exited|Control process exited))`)
)

// failCause zoekt in de journal van de laatste startpoging de oorzaak: de
// regel die het zegt en een bekende oorzaak (leeg als onbekend).
func failCause(journal string) (reason, cause string) {
	lines := strings.Split(strings.TrimRight(journal, "\n"), "\n")
	start := 0
	for i := len(lines) - 1; i >= 0; i-- {
		if reStartAttempt.MatchString(strings.TrimSpace(lines[i])) {
			start = i
			break
		}
	}
	lines = lines[start:]
	for _, k := range []struct {
		re    *regexp.Regexp
		cause string
	}{{reSystemctlDenie, protocol.FailSystemctlDenied}, {reDiskFull, protocol.FailDiskFull}, {reRunDir, protocol.FailRunDir}, {reSST, protocol.FailSST}} {
		for _, l := range lines {
			if k.re.MatchString(l) {
				return clipLine(l), k.cause
			}
		}
	}
	// Onbekend: de laatste regel met een fout die meer zegt dan dat de
	// unit faalde, anders die van systemd.
	var generic string
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if !reErrorLine.MatchString(l) {
			continue
		}
		if !reGenericFail.MatchString(l) {
			return clipLine(l), ""
		}
		if generic == "" {
			generic = l
		}
	}
	return clipLine(generic), ""
}

func clipLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 300 {
		return string(r[:299]) + "…"
	}
	return s
}

// stuckFailInfo vult Failed, FailedSince, FailReason en FailCause.
func (a *Agent) stuckFailInfo(ctx context.Context, st *protocol.DBStuckResult) {
	st.Failed = true
	if out, err := a.dbRun(ctx, "systemctl", "show", "--property=InactiveEnterTimestamp", "--timestamp=unix", "--value", st.Unit+".service"); err == nil {
		if s, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "@"); ok {
			st.FailedSince, _ = strconv.ParseInt(s, 10, 64)
		}
	}
	out, err := a.dbRun(ctx, "journalctl", "-u", st.Unit, "-n", "120", "--no-pager", "-o", "cat")
	if err != nil && len(out) == 0 {
		st.FailReason = "de journal is niet te lezen: " + err.Error()
		return
	}
	st.FailReason, st.FailCause = failCause(string(out))
}

// stuckFixStart lost een bekende oorzaak op en start MariaDB opnieuw.
func (a *Agent) stuckFixStart(ctx context.Context, st *protocol.DBStuckResult) error {
	if st.Running {
		st.Done = "niets te doen: MariaDB draait"
		return nil
	}
	if !st.Failed {
		return errors.New("MariaDB is niet gefaald; ClusterForge start een gestopte MariaDB niet vanzelf")
	}
	var did string
	switch st.FailCause {
	case protocol.FailSystemctlDenied:
		if _, err := a.writeRootDropIn(ctx, st.Unit); err != nil {
			return fmt.Errorf("de drop-in %s: %w", protocol.StuckRootDropInName, err)
		}
		did = "drop-in " + protocol.StuckRootDropInName + " geschreven"
	case protocol.FailRunDir:
		if _, err := a.dbRun(ctx, "install", "-d", "-m", "755", "-o", "mysql", "-g", "root", "/run/mysqld"); err != nil {
			return fmt.Errorf("/run/mysqld maken: %w", err)
		}
		did = "/run/mysqld gemaakt"
	case protocol.FailSST:
		did = "opnieuw gestart voor een nieuwe SST"
	default:
		return fmt.Errorf("geen bekende oorzaak (%s); ClusterForge start MariaDB niet vanzelf", orUnknown(st.FailReason))
	}
	_, _ = a.dbRun(ctx, "systemctl", "reset-failed", st.Unit+".service")
	if _, err := a.dbRun(ctx, "systemctl", "start", st.Unit+".service"); err != nil {
		a.stuckFailInfo(ctx, st)
		return fmt.Errorf("%s, maar MariaDB start nog altijd niet: %s", did, orUnknown(st.FailReason))
	}
	// Even wachten tot MariaDB antwoordt (Type=notify: meestal meteen).
	for i := 0; i < 10; i++ {
		*st = a.stuckInspect(ctx, st.Unit)
		if st.Running || ctx.Err() != nil {
			break
		}
		time.Sleep(time.Second)
	}
	st.Done = did + "; MariaDB gestart"
	return nil
}
