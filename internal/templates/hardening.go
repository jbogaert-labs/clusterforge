package templates

// Verharding in de templates (Jonas 13/12, hardening-baseline punt 3).
// Elke rol van elk template krijgt als laatste stap HardeningStep: wat het
// hardening-rapport per node vond en wat een template zelf moet goedzetten.
// De sysctl-, SSH- en rechtenregels doet de plugin verharding-baseline op
// elke node; dit zijn de punten die bij een app of rol horen:
//
//   - /etc/resolv.conf met één search-regel (meerdere search-regels: alleen
//     de laatste telt, en Lynis/rkhunter melden het);
//   - Postfix-banner zonder OS-naam (smtpd_banner = $myhostname ESMTP);
//   - PostgreSQL- en Patroni-configs chmod 640 (wachtwoorden en
//     pg_hba); een Patroni-config van root krijgt groep postgres, want
//     Patroni draait als postgres;
//   - een rkhunter-whitelist per template (bekende vals-positieven van
//     Docker, PostgreSQL, keepalived en de app);
//   - unattended-upgrades uit op een clusternode (keepalived): ClusterForge
//     werkt die node per node bij, nooit alle leden tegelijk;
//   - nginx (webcheck 14/12, pentest: cipher_order niet afgedwongen): in
//     http van /etc/nginx/nginx.conf alleen TLS 1.2/1.3, ECDHE-ciphers en
//     ssl_prefer_server_ciphers on. Een site die zelf ssl_protocols of
//     ssl_prefer_server_ciphers zet (zoals de TLS-config van een app),
//     wint; dat hoort bij de app.
//
// De firewallregels (5432/3306/8008/514 alleen van clusternodes) staan in
// internal/firewall (Templates).
//
// Het script verandert alleen wat afwijkt en is veilig om bij elke
// Toepassen opnieuw te draaien.

import (
	"slices"
	"strings"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// HardeningTitle is de titel van de stap.
const HardeningTitle = "Verharding: resolv.conf, Postfix-banner, PostgreSQL-rechten, rkhunter, unattended-upgrades"

// rkhunterCommon geldt voor elke node van ClusterForge: Debian-scripts die
// rkhunter als verdacht ziet, en root alleen met sleutel (de baseline).
var rkhunterCommon = []string{
	"SCRIPTWHITELIST=/usr/bin/egrep",
	"SCRIPTWHITELIST=/usr/bin/fgrep",
	"SCRIPTWHITELIST=/usr/bin/which",
	"SCRIPTWHITELIST=/usr/bin/ldd",
	"SCRIPTWHITELIST=/usr/bin/lwp-request",
	"ALLOW_SSH_ROOT_USER=prohibit-password",
	"ALLOW_SSH_PROT_V1=0",
	"ALLOWHIDDENDIR=/etc/.java",
	"ALLOWHIDDENFILE=/etc/.updated",
	"ALLOWHIDDENFILE=/etc/.resolv.conf.systemd-resolved.bak",
	"ALLOWHIDDENFILE=/etc/.pve-ignore.resolv.conf",
	// De agent zelf en zijn helpers.
	"SCRIPTWHITELIST=/usr/local/bin/cf-agent",
}

// rkhunterExtra zijn de vals-positieven per onderdeel.
var rkhunterExtra = map[string][]string{
	"postgresql": {"ALLOWDEVFILE=/dev/shm/PostgreSQL.*", "ALLOWIPCPROC=/usr/lib/postgresql/*/bin/postgres"},
	"docker": {"ALLOWDEVFILE=/dev/shm/sem.*", "ALLOWHIDDENDIR=/var/lib/docker/.*", "ALLOWIPCPROC=/usr/bin/dockerd",
		"ALLOWIPCPROC=/usr/bin/containerd", "ALLOWPROCDELFILE=/usr/bin/containerd-shim-runc-v2"},
	"keepalived": {"ALLOWPROCLISTEN=/usr/sbin/keepalived", "ALLOWDEVFILE=/dev/shm/keepalived*"},
	"mariadb":    {"ALLOWDEVFILE=/dev/shm/mariadb*", "ALLOWIPCPROC=/usr/sbin/mariadbd"},
	"postfix":    {"ALLOWHIDDENDIR=/var/spool/postfix/.*"},
}

// HardeningOptions zegt wat een rol heeft.
type HardeningOptions struct {
	Template   string
	Keepalived bool
	PostgreSQL bool
	Docker     bool
	MariaDB    bool
	Postfix    bool
	Nginx      bool
}

// NginxCiphers is de cipherlijst voor nginx op de nodes en in NPM: Mozilla
// "intermediate", alleen ECDHE, de sterkste eerst.
const NginxCiphers = "ECDHE-ECDSA-AES256-GCM-SHA384:ECDHE-RSA-AES256-GCM-SHA384:ECDHE-ECDSA-CHACHA20-POLY1305:ECDHE-RSA-CHACHA20-POLY1305:ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-GCM-SHA256"

// nginxTLSWant schrijft naar stdout hoe /etc/nginx/nginx.conf moet zijn:
// de ssl_protocols-, ssl_ciphers- en ssl_prefer_server_ciphers-regels in
// http vervangen door die van ClusterForge, direct na "http {".
const nginxTLSWant = `nginx_tls_want() {
  awk '
    /# ClusterForge TLS/ { next }
    /^[[:space:]]*ssl_(protocols|ciphers|prefer_server_ciphers)[[:space:]]/ && depth == 1 { next }
    {
      line = $0
      sub(/#.*/, "", line)
      print
      if (!done && depth == 0 && line ~ /^[[:space:]]*http[[:space:]]*\{/) {
        print "\t# ClusterForge TLS (webcheck 14/12): TLS 1.2/1.3, de server kiest de cipher."
        print "\tssl_protocols TLSv1.2 TLSv1.3; # ClusterForge TLS"
        print "\tssl_ciphers ` + NginxCiphers + `; # ClusterForge TLS"
        print "\tssl_prefer_server_ciphers on; # ClusterForge TLS"
        done = 1
      }
      n = gsub(/\{/, "{", line); m = gsub(/\}/, "}", line)
      depth += n - m
    }
  ' "$1"
}
`

// RkhunterWhitelist is de inhoud van /etc/rkhunter.conf.d/50-clusterforge.conf.
func RkhunterWhitelist(o HardeningOptions) string {
	lines := []string{"# Beheerd door ClusterForge (template " + o.Template + "): bekende vals-positieven.", "# Wat je zelf nodig hebt, zet je in een eigen bestand in /etc/rkhunter.conf.d/."}
	lines = append(lines, rkhunterCommon...)
	add := func(on bool, key string) {
		if on {
			lines = append(lines, rkhunterExtra[key]...)
		}
	}
	add(o.PostgreSQL, "postgresql")
	add(o.Docker, "docker")
	add(o.Keepalived, "keepalived")
	add(o.MariaDB, "mariadb")
	add(o.Postfix, "postfix")
	return strings.Join(lines, "\n") + "\n"
}

// HardeningScript is het script van HardeningStep.
func HardeningScript(o HardeningOptions) string {
	var b strings.Builder
	b.WriteString(`set -u
# 1. resolv.conf: één search-regel (alle domeinen samen, volgorde blijft).
f=/etc/resolv.conf
if [ -f "$f" ] && [ ! -L "$f" ] && [ "$(grep -c '^[[:space:]]*search[[:space:]]' "$f")" -gt 1 ]; then
  doms=$(awk '/^[[:space:]]*search[[:space:]]/ {for (i = 2; i <= NF; i++) if (!seen[$i]++) printf "%s ", $i}' "$f" | sed 's/ $//')
  tmp=$(mktemp "$f.cf-XXXXXX")
  awk -v d="$doms" 'BEGIN {done = 0} /^[[:space:]]*search[[:space:]]/ { if (!done) { print "search " d; done = 1 } next } { print }' "$f" > "$tmp"
  cat "$tmp" > "$f" && rm -f "$tmp"
  echo "resolv.conf: één search-regel ($doms)"
fi
# 2. Postfix-banner zonder OS-naam.
if command -v postconf >/dev/null 2>&1; then
  cur=$(postconf -h smtpd_banner 2>/dev/null || true)
  if [ "$cur" != '$myhostname ESMTP' ]; then
    postconf -e 'smtpd_banner = $myhostname ESMTP' && echo "Postfix: smtpd_banner = \$myhostname ESMTP"
    systemctl is-active -q postfix && systemctl reload postfix
  fi
fi
# 3. PostgreSQL- en Patroni-configs: 640, eigenaar postgres. Patroni draait
#    als postgres en leest zijn config bij het starten: een config van root
#    krijgt groep postgres (root:postgres 640), anders start Patroni na een
#    herstart niet meer (PermissionError). 600 of 400 van root is dan ook te
#    streng en wordt 640.
for f in /etc/postgresql/*/*/*.conf /etc/patroni/*.yml /etc/patroni.yml; do
  [ -f "$f" ] || continue
  m=$(stat -c %a "$f")
  if [ "$m" != 640 ] && [ "$m" != 600 ] && [ "$m" != 400 ]; then
    chmod 640 "$f" && echo "$f: $m -> 640"
  fi
  id postgres >/dev/null 2>&1 || continue
  [ "$(stat -c %U "$f")" = root ] || continue
  if [ "${f#/etc/postgresql/}" != "$f" ]; then
    chown postgres:postgres "$f"
  elif [ "$(stat -c %G "$f")" != postgres ]; then
    chgrp postgres "$f" && chmod 640 "$f" && echo "$f: groep postgres (Patroni leest hem als postgres)"
  elif [ "$(stat -c %a "$f")" != 640 ]; then
    chmod 640 "$f" && echo "$f: $(stat -c %a "$f") -> 640 (Patroni leest hem als postgres)"
  fi
done
# 4. rkhunter-whitelist per template.
if [ -d /etc/rkhunter.conf.d ] || command -v rkhunter >/dev/null 2>&1; then
  mkdir -p /etc/rkhunter.conf.d
  w=/etc/rkhunter.conf.d/50-clusterforge.conf
  tmp=$(mktemp "$w.cf-XXXXXX")
  cat > "$tmp" <<'CF_RKHUNTER'
`)
	b.WriteString(RkhunterWhitelist(o))
	b.WriteString(`CF_RKHUNTER
  if cmp -s "$tmp" "$w"; then rm -f "$tmp"; else mv -f "$tmp" "$w" && chmod 644 "$w" && echo "rkhunter: whitelist $w bijgewerkt"; fi
fi
`)
	if o.Keepalived {
		b.WriteString(`# 5. Clusternode: unattended-upgrades uit; ClusterForge werkt node per node bij.
if systemctl list-unit-files unattended-upgrades.service >/dev/null 2>&1 && systemctl is-enabled -q unattended-upgrades 2>/dev/null; then
  systemctl disable --now unattended-upgrades >/dev/null 2>&1 && echo "unattended-upgrades uitgezet (clusternode)"
fi
if systemctl is-enabled -q apt-daily-upgrade.timer 2>/dev/null; then
  systemctl disable --now apt-daily-upgrade.timer >/dev/null 2>&1 && echo "apt-daily-upgrade.timer uitgezet (clusternode)"
fi
`)
	}
	if o.Nginx {
		b.WriteString(nginxTLSWant)
		b.WriteString(`# 6. nginx: TLS 1.2/1.3, ECDHE, de server kiest de cipher.
f=/etc/nginx/nginx.conf
if [ -f "$f" ] && command -v nginx >/dev/null 2>&1; then
  tmp=$(mktemp "$f.cf-XXXXXX")
  nginx_tls_want "$f" > "$tmp"
  if cmp -s "$tmp" "$f"; then
    rm -f "$tmp"
  else
    cp -p "$f" "$f.cf-bak"
    cat "$tmp" > "$f" && rm -f "$tmp"
    if nginx -t >/dev/null 2>&1; then
      echo "nginx: TLS 1.2/1.3 en ssl_prefer_server_ciphers on in $f"
      systemctl is-active -q nginx && systemctl reload nginx
    else
      cat "$f.cf-bak" > "$f"
      echo "nginx: nginx -t weigert de TLS-regels; $f staat terug zoals het was"
    fi
  fi
fi
`)
	}
	b.WriteString("exit 0\n")
	return b.String()
}

// HardeningCheck is de unless van de stap: 0 als alles al goed staat,
// zodat Toepassen en de inspectie niets te doen zien.
func HardeningCheck(o HardeningOptions) string {
	var b strings.Builder
	b.WriteString(`f=/etc/resolv.conf
if [ -f "$f" ] && [ ! -L "$f" ] && [ "$(grep -c '^[[:space:]]*search[[:space:]]' "$f")" -gt 1 ]; then exit 1; fi
if command -v postconf >/dev/null 2>&1 && [ "$(postconf -h smtpd_banner 2>/dev/null)" != '$myhostname ESMTP' ]; then exit 1; fi
for f in /etc/postgresql/*/*/*.conf /etc/patroni/*.yml /etc/patroni.yml; do
  [ -f "$f" ] || continue
  case "$(stat -c %a "$f")" in 640|600|400) ;; *) exit 1 ;; esac
  case "$f" in /etc/postgresql/*) continue ;; esac
  id postgres >/dev/null 2>&1 && [ "$(stat -c %U "$f")" = root ] && [ "$(stat -c %G:%a "$f")" != postgres:640 ] && exit 1
done
if [ -d /etc/rkhunter.conf.d ] || command -v rkhunter >/dev/null 2>&1; then
  cat <<'CF_RKHUNTER' | cmp -s - /etc/rkhunter.conf.d/50-clusterforge.conf || exit 1
`)
	b.WriteString(RkhunterWhitelist(o))
	b.WriteString("CF_RKHUNTER\nfi\n")
	if o.Keepalived {
		b.WriteString("systemctl is-enabled -q unattended-upgrades 2>/dev/null && exit 1\nsystemctl is-enabled -q apt-daily-upgrade.timer 2>/dev/null && exit 1\n")
	}
	if o.Nginx {
		// Een vorige poging die nginx -t weigerde, staat in .cf-bak: niet
		// elke Toepassen opnieuw proberen.
		b.WriteString(nginxTLSWant)
		b.WriteString(`f=/etc/nginx/nginx.conf
if [ -f "$f" ] && command -v nginx >/dev/null 2>&1 && ! nginx_tls_want "$f" | cmp -s - "$f"; then
  [ -f "$f.cf-bak" ] && cmp -s "$f.cf-bak" "$f" || exit 1
fi
`)
	}
	b.WriteString("exit 0\n")
	return b.String()
}

// HardeningStep is de stap voor één rol.
func HardeningStep(o HardeningOptions) Step {
	return Step{Step: protocol.Step{Command: &protocol.CommandStep{Run: HardeningScript(o), Unless: HardeningCheck(o)}}, Title: HardeningTitle}
}

// hardeningOptions leest uit de stappen wat de rol heeft.
func hardeningOptions(name string, steps []Step) HardeningOptions {
	o := HardeningOptions{Template: name}
	has := func(words ...string) bool {
		return slices.ContainsFunc(steps, func(s Step) bool {
			txt := ""
			switch {
			case s.Package != nil:
				txt = strings.Join(s.Package.Names, " ")
			case s.Command != nil:
				txt = s.Command.Run
			case s.File != nil:
				txt = s.File.Path
			case s.Service != nil:
				txt = s.Service.Name
			}
			for _, w := range words {
				if strings.Contains(txt, w) {
					return true
				}
			}
			return false
		})
	}
	o.Keepalived = slices.ContainsFunc(steps, func(s Step) bool { return s.File != nil && s.File.Path == KeepalivedConf })
	o.PostgreSQL = has("postgresql", "patroni")
	o.MariaDB = has("mariadb")
	o.Postfix = has("postfix")
	o.Nginx = slices.ContainsFunc(steps, func(s Step) bool { return s.Package != nil && slices.Contains(s.Package.Names, "nginx") })
	o.Docker = slices.ContainsFunc(steps, usesDocker)
	return o
}

// withHardening zet HardeningStep als laatste stap van de rol.
func withHardening(name string, steps []Step) []Step {
	if len(steps) == 0 {
		return steps
	}
	return append(steps, HardeningStep(hardeningOptions(name, steps)))
}
