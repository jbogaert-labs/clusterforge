package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Beveiligingstools (fase 27 M7, protocol 45). Elke actie loopt op de
// achtergrond via systemd-run (een volledige ClamAV-scan of een AIDE-
// basislijn duurt lang); de stand en het resultaat komen bij een volgende
// status. Pakketten, bronnen en commando's staan hier vast.

const toolsDir = "/var/lib/clusterforge/tools"

const toolApt = "apt-get -q -y -o DPkg::Lock::Timeout=300"

// auditdRules is de regelset van ClusterForge: wijzigingen aan accounts,
// sudo, SSH, cron en systemd, kernelmodules en commando's als root door
// een echte gebruiker.
const auditdRules = `## Beheerd door ClusterForge (Kwetsbaarheden → Tools).
-w /etc/passwd -p wa -k identity
-w /etc/group -p wa -k identity
-w /etc/shadow -p wa -k identity
-w /etc/gshadow -p wa -k identity
-w /etc/sudoers -p wa -k sudoers
-w /etc/sudoers.d/ -p wa -k sudoers
-w /etc/ssh/sshd_config -p wa -k sshd
-w /etc/ssh/sshd_config.d/ -p wa -k sshd
-w /etc/crontab -p wa -k cron
-w /etc/cron.d/ -p wa -k cron
-w /var/spool/cron/ -p wa -k cron
-w /etc/systemd/system/ -p wa -k systemd
-w /usr/bin/sudo -p x -k priv
-w /usr/bin/su -p x -k priv
-a always,exit -F arch=b64 -S init_module,finit_module,delete_module -k modules
-a always,exit -F arch=b64 -S execve -F euid=0 -F auid>=1000 -F auid!=unset -k root_cmd
`

// Bugs 7/12 punt 1: op elitedeskmini liep aideinit 4,5 dag. AIDE las alle
// rootfs van de CT's (ZFS-subvols), /mnt/pve (NFS) en /var/lib/vz; de
// dnode-cache van ZFS liep vol en arc_prune draaide op 70-90 % CPU. In CT's
// met Docker (vaultx3, Docker-trippel3) draaide de dagelijkse aide --update
// van het pakket op ~90 % CPU, op alle nodes tegelijk.
//
// Daarom, vóór elke AIDE-actie:
//   - aideConfFile sluit gasten, back-ups, netwerk- en FUSE-mounts,
//     Docker en /run, /proc, ... uit (statisch, plus wat /proc/mounts nu
//     als NFS/CIFS/FUSE/overlay of ZFS-gastvolume toont);
//   - de dagelijkse timer van het pakket (dailyaidecheck) gaat uit:
//     ClusterForge plant de runs zelf, via de wachtrij gespreid (één node
//     per cluster, één AIDE per Proxmox-host, basislijn 's nachts);
//   - AIDE zelf draait met nice 19, ionice idle en een harde tijdslimiet
//     (aideTimeout; systemd stopt de unit na aideRuntimeMax).
const (
	aideConfFile = "/etc/aide/aide.conf.d/10_aide_clusterforge"
	// 7/12 10:10: AIDE liep 6 u in de media-CT's en op I9; een scan die
	// langer dan 2 u loopt, stopt (en de server geeft een alarm).
	aideTimeout    = "2h"
	aideRuntimeMax = "2h15min"
	// Scan 7/12: op I9 nam dailyaidecheck 11,8G geheugen en 6,7G swap.
	aideMemoryMax = "1536M"
	aideCPUQuota  = "50%"
	aideDropIn    = "/etc/systemd/system/dailyaidecheck.service.d/90-clusterforge.conf"
)

// aideLimits zijn de systemd-grenzen van een AIDE-run (ook in de drop-in
// van dailyaidecheck, mocht iemand die timer weer aanzetten).
var aideLimits = []string{"Nice=19", "IOSchedulingClass=idle", "CPUWeight=10", "IOWeight=10",
	"MemoryMax=" + aideMemoryMax, "MemorySwapMax=0", "CPUQuota=" + aideCPUQuota, "RuntimeMaxSec=" + aideRuntimeMax}

// aideExcludes zijn de vaste uitsluitingen (AIDE-regex, verankerd aan het
// begin van het pad).
var aideExcludes = []string{
	"/proc", "/sys", "/dev", "/run", "/var/run", "/var/lock", "/tmp", "/var/tmp",
	// Data in plaats van systeem (7/12 10:10: AIDE scande op de media-nodes
	// de SeaweedFS-volumes): /srv, databases, caches, logs en back-ups.
	"/srv", "/var/cache/weed-mount", "/var/lib/seaweedfs", "/var/lib/postgresql", "/var/lib/mysql", "/var/lib/mariadb",
	"/var/lib/patroni", "/var/lib/etcd", "/var/lib/redis", "/var/backups", "/var/log", "/var/cache", "/var/mail",
	"/home/[^/]+/\\.cache", "/root/\\.cache",
	// Proxmox: gasten, ISO's en back-ups, opslag van PVE.
	"/rpool", "/var/lib/vz", "/mnt/pve", "/etc/pve", "/var/lib/lxcfs", "/var/lib/pve-cluster",
	"/[^/]+/subvol-[0-9]+-disk-[0-9]+", "/[^/]+/basevol-[0-9]+-disk-[0-9]+",
	"/[^/]+/data/subvol-[0-9]+-disk-[0-9]+",
	// Docker en containerd (lagen en overlay).
	"/var/lib/docker", "/var/lib/containerd", "/var/lib/containers",
	// ClusterForge zelf (logboeken van tools en runs).
	"/var/lib/clusterforge",
}

// aideSetup schrijft aideConfFile en zet de dagelijkse timer van het
// pakket uit. Mounts van netwerk-, FUSE- en overlay-bestandssystemen en de
// ZFS-volumes van gasten komen erbij zoals ze nu op de node staan.
var aideSetup = func() string {
	var b strings.Builder
	b.WriteString("if [ -d /etc/aide/aide.conf.d ]; then\n{\n")
	b.WriteString("echo '# Beheerd door ClusterForge (Kwetsbaarheden -> Tools): gasten, netwerkmounts, Docker en /run, /proc, ... niet scannen.'\n")
	for _, e := range aideExcludes {
		b.WriteString("echo '!" + e + "(/|$)'\n")
	}
	b.WriteString(`awk '$3 ~ /^(nfs|nfs4|cifs|smb3|smbfs|fuse|fuseblk|fuse\..*|overlay|9p|ceph|glusterfs|davfs|sshfs|zfs)$/ {print $3, $1, $2}' /proc/mounts | ` +
		`while read -r t dev m; do
  case "$m" in /|*\\*) continue ;; esac
  if [ "$t" = zfs ]; then case "$dev" in */subvol-*|*/basevol-*|*/vm-*|*/data|*/data/*) ;; *) continue ;; esac; fi
  printf '!%s(/|$)\n' "$(printf %s "$m" | sed 's/[]$*.^+?(){}|[\\]/\\&/g')"
done | sort -u
} > ` + aideConfFile + `.tmp && mv ` + aideConfFile + `.tmp ` + aideConfFile + `
fi
mkdir -p ` + path.Dir(aideDropIn) + ` && printf '%s\n' '# Beheerd door ClusterForge: AIDE laag in prioriteit en begrensd.' '[Service]' ` + "'" + strings.Join(aideLimits, "' '") + "'" + ` > ` + aideDropIn + ` && systemctl daemon-reload >/dev/null 2>&1
systemctl disable --now dailyaidecheck.timer >/dev/null 2>&1; systemctl stop dailyaidecheck.service >/dev/null 2>&1; systemctl mask dailyaidecheck.timer >/dev/null 2>&1
[ -f /etc/default/aide ] && sed -i 's/^CRON_DAILY_RUN=.*/CRON_DAILY_RUN=no/' /etc/default/aide
true`)
	return b.String()
}()

// aideLimited draait een AIDE-commando laag in prioriteit en met een harde
// tijdslimiet; na de limiet zegt de uitvoer dat het afgebroken is.
func aideLimited(cmd string) string {
	return "timeout -k 10m " + aideTimeout + " nice -n 19 ionice -c3 -t " + cmd + "\n" +
		"rc=$?\n" +
		"[ $rc -eq 124 ] && echo \"ClusterForge: AIDE afgebroken na de tijdslimiet van " + aideTimeout + "; kijk de uitsluitingen in " + aideConfFile + " na\"\n" +
		"exit $rc"
}

// Scan 7/12 punt 2: clamav-freshclam-once.service faalde op 50 van de 62
// nodes ("Failed to lock the log file"), omdat de freshclam-daemon al
// draaide. ClusterForge houdt de daemon (clamav-freshclam.service) en zet
// de once-timer uit; de run draait freshclam alleen zelf als de daemon er
// niet is. Een gefaalde daemon start opnieuw.
const freshclamSetup = `systemctl disable --now clamav-freshclam-once.timer >/dev/null 2>&1
systemctl stop clamav-freshclam-once.service >/dev/null 2>&1
systemctl mask clamav-freshclam-once.timer clamav-freshclam-once.service >/dev/null 2>&1
systemctl reset-failed clamav-freshclam-once.service clamav-freshclam.service >/dev/null 2>&1
if systemctl cat clamav-freshclam.service >/dev/null 2>&1; then
  systemctl is-active -q clamav-freshclam.service || systemctl enable --now clamav-freshclam.service >/dev/null 2>&1 || echo "ClusterForge: clamav-freshclam start niet: $(systemctl is-active clamav-freshclam.service)"
fi
true`

// Scan 7/12 punt 3: chkrootkit en rkhunter hingen 4 dagen in D-state op
// elitedeskmini (ifpromisc, lsof -K i) door dode NFS-mounts. Vooraf test
// netfsCheck elke netwerkmount (stat in de achtergrond, 5 s); hangt er
// een, dan slaat de run over met een duidelijke melding. De run zelf heeft
// een timeout en systemd stopt de unit na rootkitRuntimeMax.
const (
	rootkitTimeout    = "2h"
	rootkitRuntimeMax = "3h"
)

const netfsCheck = `dead=""
for m in $(awk '$3 ~ /^(nfs|nfs4|cifs|smb3|smbfs|fuse\.sshfs|davfs|ceph|glusterfs|9p)$/ && $2 !~ /\\/ {print $2}' /proc/mounts); do
  ( stat -f "$m" >/dev/null 2>&1 ) &
  p=$!; i=0
  while kill -0 $p 2>/dev/null && [ $i -lt 5 ]; do sleep 1; i=$((i+1)); done
  kill -0 $p 2>/dev/null && dead="$dead $m"
done
if [ -n "$dead" ]; then
  echo "ClusterForge: netwerkmount reageert niet:$dead. Overgeslagen: lsof en ifpromisc zouden blijven hangen (D-state). Herstel de NAS of ontkoppel de mount (umount -f -l)."
  exit 3
fi`

// rootkitLimited draait chkrootkit of rkhunter laag in prioriteit en met
// een tijdslimiet.
func rootkitLimited(cmd string) string {
	return "timeout -k 5m " + rootkitTimeout + " nice -n 19 ionice -c3 -t " + cmd + "\n" +
		"rc=$?\n" +
		"[ $rc -eq 124 ] && echo \"ClusterForge: afgebroken na de tijdslimiet van " + rootkitTimeout + "\"\n" +
		"exit $rc"
}

// aideWatch (7/12 10:10): op elke node met AIDE zet de agent bij de start
// de uitsluitingen en de grenzen (ook zonder actie uit ClusterForge, zodat
// een scan van vóór de update ze krijgt) en stopt hij om het kwartier een
// AIDE-run van ClusterForge die langer dan aideTimeout loopt.
func (a *Agent) aideWatch(ctx context.Context) {
	dir, err := a.path("/etc/aide")
	if err != nil {
		return
	}
	if _, err := os.Stat(dir); err != nil {
		return
	}
	if out, err := a.execTimeout(ctx, 2*time.Minute, "sh", "-c", aideSetup); err != nil && a.Log != nil {
		a.Log.Warn("AIDE-uitsluitingen zetten mislukt", "err", err, "output", strings.TrimSpace(string(out)))
	}
	limit, _ := time.ParseDuration(aideTimeout)
	unit := toolUnit(protocol.ToolAIDE) + ".service"
	props := []string{"set-property", "--runtime", unit}
	for _, l := range aideLimits {
		if strings.HasPrefix(l, "MemoryMax=") || strings.HasPrefix(l, "CPUQuota=") || strings.HasPrefix(l, "MemorySwapMax=") ||
			strings.HasPrefix(l, "CPUWeight=") || strings.HasPrefix(l, "IOWeight=") {
			props = append(props, l)
		}
	}
	t := time.NewTicker(15 * time.Minute)
	defer t.Stop()
	for {
		out, _ := a.exec(ctx, "systemctl", "show", unit, "-p", "ActiveState", "-p", "ActiveEnterTimestampMonotonic")
		kv := map[string]string{}
		for _, l := range strings.Split(string(out), "\n") {
			if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
				kv[k] = v
			}
		}
		if kv["ActiveState"] == "active" || kv["ActiveState"] == "activating" {
			// Een run van vóór de update krijgt de grenzen alsnog.
			_, _ = a.exec(ctx, "systemctl", props...)
			if since, ok := a.unitAge(kv["ActiveEnterTimestampMonotonic"]); ok && since > limit {
				if a.Log != nil {
					a.Log.Warn("AIDE loopt te lang; gestopt", "duration", since.Round(time.Minute))
				}
				_, _ = a.execTimeout(ctx, 2*time.Minute, "systemctl", "stop", unit)
				if d, err := a.path(toolsDir + "/" + protocol.ToolAIDE); err == nil {
					for _, act := range []string{protocol.ToolRun, protocol.ToolBaseline, protocol.ToolInstall} {
						if _, err := os.Stat(filepath.Join(d, act+".started")); err == nil {
							if _, err := os.Stat(filepath.Join(d, act+".ended")); err != nil {
								_ = os.WriteFile(filepath.Join(d, act+".exit"), []byte("124\n"), 0o600)
								_ = os.WriteFile(filepath.Join(d, act+".ended"), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
							}
						}
					}
					_ = os.Remove(filepath.Join(d, "running"))
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// unitAge rekent ActiveEnterTimestampMonotonic (µs sinds de start) om naar
// hoe lang de unit al loopt.
func (a *Agent) unitAge(mono string) (time.Duration, bool) {
	us, err := strconv.ParseInt(strings.TrimSpace(mono), 10, 64)
	if err != nil || us <= 0 {
		return 0, false
	}
	p, err := a.path("/proc/uptime")
	if err != nil {
		return 0, false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return 0, false
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, false
	}
	up, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0, false
	}
	return time.Duration(up*float64(time.Second)) - time.Duration(us)*time.Microsecond, true
}

type toolDef struct {
	pkg     string // pakket voor de stand (dpkg)
	install string
	run     string
	remove  string
	// baseline: AIDE en rkhunter (na een verwachte wijziging).
	baseline string
}

var toolDefs = map[string]toolDef{
	protocol.ToolClamAV: {pkg: "clamav",
		install: toolApt + " update && " + toolApt + " install clamav clamav-freshclam\n" + freshclamSetup,
		run: freshclamSetup + "\n" +
			"systemctl is-active -q clamav-freshclam.service 2>/dev/null || freshclam --quiet || true\n" +
			"clamscan -r -i --no-summary --max-filesize=100M --max-scansize=300M " +
			"--exclude-dir='^/proc' --exclude-dir='^/sys' --exclude-dir='^/dev' --exclude-dir='^/run' " +
			"--exclude-dir='^/var/lib/docker/overlay2' --exclude-dir='^/var/lib/clusterforge' /",
		remove: toolApt + " remove clamav clamav-freshclam"},
	protocol.ToolAIDE: {pkg: "aide",
		install:  toolApt + " update && " + toolApt + " install aide && " + aideSetup + "\n" + aideLimited("aideinit -y -f"),
		run:      aideSetup + "\n" + aideLimited("aide --config=/etc/aide/aide.conf --check"),
		baseline: aideSetup + "\n" + aideLimited("aideinit -y -f"),
		remove: "rm -f " + aideConfFile + " " + aideDropIn + "; systemctl unmask dailyaidecheck.timer >/dev/null 2>&1; " +
			toolApt + " remove aide"},
	protocol.ToolRkhunter: {pkg: "rkhunter",
		install:  toolApt + " update && " + toolApt + " install rkhunter && rkhunter --propupd --nocolors",
		run:      netfsCheck + "\n" + rootkitLimited("rkhunter --check --sk --rwo --nocolors"),
		baseline: netfsCheck + "\n" + rootkitLimited("rkhunter --propupd --nocolors"),
		remove:   toolApt + " remove rkhunter"},
	protocol.ToolChkrootkit: {pkg: "chkrootkit",
		install: toolApt + " update && " + toolApt + " install chkrootkit",
		run:     netfsCheck + "\n" + rootkitLimited("chkrootkit -q"),
		remove:  toolApt + " remove chkrootkit"},
	protocol.ToolLynis: {pkg: "lynis",
		install: toolApt + " update && " + toolApt + " install lynis",
		run:     "lynis audit system --quick --quiet --no-colors",
		remove:  toolApt + " remove lynis"},
	protocol.ToolAuditd: {pkg: "auditd",
		install: toolApt + " update && " + toolApt + " install auditd && mkdir -p /etc/audit/rules.d && " +
			"cat > /etc/audit/rules.d/90-clusterforge.rules <<'CFRULES'\n" + auditdRules + "CFRULES\n" +
			"systemctl enable --now auditd && augenrules --load",
		remove: "rm -f /etc/audit/rules.d/90-clusterforge.rules && augenrules --load; " + toolApt + " remove auditd"},
	// Trivy uit de apt-bron van Aqua Security (met signed-by); scant de
	// images van de draaiende containers op hoge en kritieke CVE's.
	protocol.ToolTrivy: {pkg: "trivy",
		install: toolApt + " update && " + toolApt + " install ca-certificates curl gpg && install -d -m 0755 /etc/apt/keyrings && " +
			"curl -fsSL https://aquasecurity.github.io/trivy-repo/deb/public.key | gpg --dearmor --yes -o /etc/apt/keyrings/trivy.gpg && " +
			"echo 'deb [signed-by=/etc/apt/keyrings/trivy.gpg] https://aquasecurity.github.io/trivy-repo/deb generic main' > /etc/apt/sources.list.d/trivy.list && " +
			toolApt + " update && " + toolApt + " install trivy",
		// Ook de app-mappen (AI-CVE-check 13/12): pip- en npm-pakketten in
		// /opt, /srv en /var/www met een lockfile of requirements, als
		// "app:<map>".
		run: "d=" + toolsDir + "/trivy/images; rm -rf $d; mkdir -p $d\n" +
			"trivy image --download-db-only -q || true\n" +
			"if command -v docker >/dev/null; then\n" +
			"docker ps --format '{{.Image}}' | sort -u | head -n 50 | while read -r img; do\n" +
			"  f=$d/$(printf %s \"$img\" | tr -c 'A-Za-z0-9._-' '_')\n" +
			"  printf '%s' \"$img\" > \"$f.name\"\n" +
			"  trivy image -q --scanners vuln --severity HIGH,CRITICAL --format json -o \"$f.json\" \"$img\" 2> \"$f.err\"\n" +
			"done\n" +
			"fi\n" +
			"for dir in /opt/* /srv/* /var/www/*; do\n" +
			"  [ -d \"$dir\" ] || continue\n" +
			"  find \"$dir\" -maxdepth 3 -not -path '*/node_modules/*' \\( -name 'requirements*.txt' -o -name 'Pipfile.lock' -o -name 'poetry.lock' -o -name 'package-lock.json' -o -name 'yarn.lock' -o -name 'pnpm-lock.yaml' \\) -print -quit 2>/dev/null | grep -q . || continue\n" +
			"  f=$d/app_$(printf %s \"$dir\" | tr -c 'A-Za-z0-9._-' '_')\n" +
			"  printf 'app:%s' \"$dir\" > \"$f.name\"\n" +
			"  trivy fs -q --scanners vuln --pkg-types library --severity HIGH,CRITICAL --skip-dirs '**/node_modules/**/node_modules' --format json -o \"$f.json\" \"$dir\" 2> \"$f.err\"\n" +
			"done",
		remove: toolApt + " remove trivy && rm -f /etc/apt/sources.list.d/trivy.list /etc/apt/keyrings/trivy.gpg"},
}

func (a *Agent) tools(ctx context.Context, spec *protocol.ToolsSpec) (*protocol.ToolsResult, error) {
	if spec == nil {
		return nil, errors.New("geen toolverzoek")
	}
	switch spec.Action {
	case protocol.ToolStatus:
	case protocol.ToolStop:
		if _, ok := toolDefs[spec.Tool]; !ok {
			return nil, fmt.Errorf("onbekende tool %q", spec.Tool)
		}
		if out, err := a.execTimeout(ctx, 2*time.Minute, "systemctl", "stop", toolUnit(spec.Tool)+".service"); err != nil {
			return nil, fmt.Errorf("%s stoppen mislukt: %s", spec.Tool, strings.TrimSpace(string(out)))
		}
		if dir, err := a.path(toolsDir + "/" + spec.Tool); err == nil {
			_ = os.Remove(filepath.Join(dir, "running"))
		}
	default:
		if err := a.toolStart(ctx, spec.Tool, spec.Action); err != nil {
			return nil, err
		}
	}
	res := &protocol.ToolsResult{Tools: []protocol.ToolState{}}
	for _, t := range protocol.SecurityTools {
		res.Tools = append(res.Tools, a.toolState(ctx, t))
	}
	return res, nil
}

func toolUnit(tool string) string { return "cf-tool-" + tool }

func (a *Agent) toolRunning(ctx context.Context, tool string) bool {
	out, _ := a.exec(ctx, "systemctl", "is-active", toolUnit(tool)+".service")
	s := strings.TrimSpace(string(out))
	return s == "active" || s == "activating"
}

// toolScript is het script van één actie: het schrijft de uitvoer, de
// begin- en eindtijd en de exitcode naar toolsDir/<tool>/.
func toolScript(tool, action, body string) string {
	d := toolsDir + "/" + tool
	return `#!/bin/sh
# ClusterForge: ` + tool + ` ` + action + `
d=` + d + `
echo ` + action + ` > $d/running
date -u +%Y-%m-%dT%H:%M:%SZ > $d/` + action + `.started
rm -f $d/` + action + `.exit $d/` + action + `.ended
export DEBIAN_FRONTEND=noninteractive LC_ALL=C
(
` + body + `
) > $d/` + action + `.log 2>&1
echo $? > $d/` + action + `.exit
date -u +%Y-%m-%dT%H:%M:%SZ > $d/` + action + `.ended
rm -f $d/running
`
}

func (a *Agent) toolStart(ctx context.Context, tool, action string) error {
	def, ok := toolDefs[tool]
	if !ok {
		return fmt.Errorf("onbekende tool %q", tool)
	}
	body := map[string]string{protocol.ToolInstall: def.install, protocol.ToolRun: def.run, protocol.ToolRemove: def.remove,
		protocol.ToolBaseline: def.baseline}[action]
	if body == "" {
		return fmt.Errorf("%s kent de actie %q niet", tool, action)
	}
	if a.toolRunning(ctx, tool) {
		return fmt.Errorf("%s is al bezig", tool)
	}
	dir, err := a.path(toolsDir + "/" + tool)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	script := filepath.Join(dir, action+".sh")
	if err := os.WriteFile(script, []byte(toolScript(tool, action, body)), 0o700); err != nil {
		return err
	}
	// Laag in prioriteit, zodat de diensten op de node voorgaan (HA 6/12,
	// punt 6: nice 19, IO idle, laagste CPU- en IO-gewicht).
	args := []string{"--unit=" + toolUnit(tool), "--collect", "--property=Nice=19", "--property=IOSchedulingClass=idle",
		"--property=CPUWeight=10", "--property=IOWeight=10"}
	if tool == protocol.ToolAIDE && action != protocol.ToolRemove {
		// Vangnet boven de timeout in het script, en grenzen aan geheugen
		// en CPU (bugs 7/12 punt 1, scan 7/12).
		for _, l := range aideLimits[4:] {
			args = append(args, "--property="+l)
		}
	}
	if (tool == protocol.ToolChkrootkit || tool == protocol.ToolRkhunter) && action != protocol.ToolRemove {
		args = append(args, "--property=RuntimeMaxSec="+rootkitRuntimeMax)
	}
	args = append(args, "--description=ClusterForge: "+tool+" "+action, "/bin/sh", toolsDir+"/"+tool+"/"+action+".sh")
	if out, err := a.exec(ctx, "systemd-run", args...); err != nil {
		return fmt.Errorf("%s starten mislukt: %s", tool, dpkgError(out, err))
	}
	return nil
}

func (a *Agent) toolState(ctx context.Context, tool string) protocol.ToolState {
	st := protocol.ToolState{Tool: tool, Last: map[string]protocol.ToolRunState{}}
	def := toolDefs[tool]
	if out, err := a.exec(ctx, "dpkg-query", "-W", "-f=${db:Status-Abbrev} ${Version}", def.pkg); err == nil {
		f := strings.Fields(string(out))
		if len(f) >= 2 && strings.HasPrefix(f[0], "ii") {
			st.Installed, st.Version = true, f[1]
		}
	}
	dir, err := a.path(toolsDir + "/" + tool)
	if err != nil {
		return st
	}
	if a.toolRunning(ctx, tool) {
		b, _ := os.ReadFile(filepath.Join(dir, "running"))
		st.Running = strings.TrimSpace(string(b))
		if st.Running == "" {
			st.Running = "bezig"
		}
	}
	for _, action := range []string{protocol.ToolInstall, protocol.ToolRun, protocol.ToolBaseline, protocol.ToolRemove} {
		if r, ok := readToolRun(dir, tool, action); ok {
			st.Last[action] = r
		}
	}
	if tool == protocol.ToolAuditd && st.Installed {
		out, _ := a.exec(ctx, "systemctl", "is-active", "auditd")
		st.Active = strings.TrimSpace(string(out)) == "active"
		if out, err := a.exec(ctx, "auditctl", "-l"); err == nil {
			for _, l := range strings.Split(string(out), "\n") {
				if strings.HasPrefix(l, "-") {
					st.Rules++
				}
			}
		}
	}
	return st
}

func readTime(p string) *time.Time {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	if err != nil {
		return nil
	}
	return &t
}

func readToolRun(dir, tool, action string) (protocol.ToolRunState, bool) {
	r := protocol.ToolRunState{Started: readTime(filepath.Join(dir, action+".started")), Ended: readTime(filepath.Join(dir, action+".ended"))}
	if r.Started == nil {
		return r, false
	}
	if b, err := os.ReadFile(filepath.Join(dir, action+".exit")); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			r.Exit = &n
		}
	}
	log, _ := os.ReadFile(filepath.Join(dir, action+".log"))
	r.Tail = toolTail(string(log), 20, 2048)
	if action == protocol.ToolRun && r.Ended != nil {
		r.Items = parseToolItems(tool, string(log))
		if tool == protocol.ToolTrivy {
			r.Images = readTrivy(filepath.Join(dir, "images"))
		}
	}
	return r, true
}

func toolTail(s string, lines, max int) string {
	l := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(l) > lines {
		l = l[len(l)-lines:]
	}
	out := strings.Join(l, "\n")
	if len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}

// parseToolItems haalt de vondsten uit de uitvoer van een run.
func parseToolItems(tool, log string) []string {
	items := []string{}
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" && !strings.HasPrefix(s, "ClusterForge:") && len(items) < protocol.MaxToolItems {
			items = append(items, s)
		}
	}
	lines := strings.Split(log, "\n")
	switch tool {
	case protocol.ToolClamAV:
		for _, l := range lines {
			if strings.HasSuffix(l, " FOUND") {
				add(l)
			}
		}
	case protocol.ToolAIDE:
		section := ""
		for _, l := range lines {
			t := strings.TrimSpace(l)
			switch {
			case strings.HasPrefix(t, "Added entries"):
				section = "toegevoegd"
			case strings.HasPrefix(t, "Removed entries"):
				section = "verwijderd"
			case strings.HasPrefix(t, "Changed entries"):
				section = "gewijzigd"
			case strings.HasPrefix(t, "Detailed information"):
				section = ""
			case section != "":
				if i := strings.Index(t, ": /"); i > 0 {
					add(section + " " + t[i+2:])
				}
			}
		}
	case protocol.ToolRkhunter:
		for _, l := range lines {
			if strings.Contains(l, "Warning:") {
				add(l)
			}
		}
	case protocol.ToolChkrootkit:
		for _, l := range lines {
			add(l)
		}
	}
	return items
}

func readTrivy(dir string) []protocol.TrivyImage {
	names, _ := filepath.Glob(filepath.Join(dir, "*.name"))
	sort.Strings(names)
	out := []protocol.TrivyImage{}
	rank := map[string]int{"CRITICAL": 0, "HIGH": 1, "MEDIUM": 2, "LOW": 3, "UNKNOWN": 4}
	for _, n := range names {
		base := strings.TrimSuffix(n, ".name")
		img, _ := os.ReadFile(n)
		ti := protocol.TrivyImage{Image: strings.TrimSpace(string(img)), Counts: map[string]int{}, Vulns: []protocol.TrivyVuln{}}
		b, err := os.ReadFile(base + ".json")
		if err != nil {
			e, _ := os.ReadFile(base + ".err")
			ti.Error = toolTail(string(e), 3, 300)
			if ti.Error == "" {
				ti.Error = "geen resultaat"
			}
			out = append(out, ti)
			continue
		}
		var rep struct {
			Results []struct {
				Vulnerabilities []struct {
					VulnerabilityID  string
					PkgName          string
					InstalledVersion string
					FixedVersion     string
					Severity         string
					Title            string
				}
			}
		}
		if err := json.Unmarshal(b, &rep); err != nil {
			ti.Error = "uitvoer van trivy niet te lezen"
			out = append(out, ti)
			continue
		}
		seen := map[string]bool{}
		for _, r := range rep.Results {
			for _, v := range r.Vulnerabilities {
				k := v.VulnerabilityID + "|" + v.PkgName
				if seen[k] {
					continue
				}
				seen[k] = true
				ti.Counts[strings.ToLower(v.Severity)]++
				t := v.Title
				if len(t) > 120 {
					t = t[:117] + "…"
				}
				ti.Vulns = append(ti.Vulns, protocol.TrivyVuln{ID: v.VulnerabilityID, Pkg: v.PkgName, Version: v.InstalledVersion, Fixed: v.FixedVersion,
					Severity: strings.ToLower(v.Severity), Title: t})
			}
		}
		slices.SortStableFunc(ti.Vulns, func(x, y protocol.TrivyVuln) int {
			return rank[strings.ToUpper(x.Severity)] - rank[strings.ToUpper(y.Severity)]
		})
		if len(ti.Vulns) > 20 {
			ti.Vulns = ti.Vulns[:20]
		}
		out = append(out, ti)
	}
	return out
}
