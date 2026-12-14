package commands

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/updates"
)

// HA 6/12, punt 5: een zwaar commando (een image of programma bouwen) legde
// 2/12 een node van het ClusterForge-cluster plat: go compileerde zonder
// grens, het geheugen liep vol (OOM) en de server gaf 502. Zo'n commando
// draait daarom:
//   - op een node van het eigen cluster alleen als alle nodes van dat cluster
//     verbonden zijn, en nooit op de node met het VIP;
//   - overal in een eigen slice met een geheugengrens, op de laagste
//     CPU- en IO-voorrang, met één go-compiler tegelijk.

// heavyRe herkent bouwen: docker (buildx/compose/image) build, go build of
// install, make, npm/pnpm/yarn build, cargo build.
var heavyRe = regexp.MustCompile(`(?m)(^|[\s;&|(])(` +
	`docker\s+(buildx\s+|image\s+|compose\s+(-[^\s]+\s+[^\s]+\s+)*)?build\b|` +
	`go\s+(build|install)\b|` +
	`make(\s|$)|` +
	`(npm|pnpm|yarn)\s+(run\s+)?build\b|` +
	`cargo\s+build\b)`)

// Heavy zegt of script iets bouwt.
func Heavy(script string) bool {
	for _, line := range strings.Split(script, "\n") {
		if t := strings.TrimSpace(line); t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if heavyRe.MatchString(line) {
			return true
		}
	}
	return false
}

// HeavySlice is de systemd-slice waarin een zwaar commando draait.
const HeavySlice = "cf-bouw.slice"

// heavyPrelude zet de slice klaar (MemoryMax: de helft van het geheugen,
// hoogstens 2 GiB), laat elke docker build zijn stappen in die slice draaien
// met één go-compiler tegelijk, en start het script zelf in die slice met
// nice en ionice idle. $CF_BOUW_SCRIPT is het eigenlijke script.
const heavyPrelude = `# ClusterForge: zwaar commando (bouwen), HA 6/12 punt 5.
if [ -z "${CF_BOUW_IN_SLICE:-}" ] && [ "$(id -u)" = 0 ] && command -v systemd-run >/dev/null 2>&1; then
  mem=$(awk '/^MemTotal:/ {m = int($2 / 2 / 1024); if (m > 2048) m = 2048; if (m < 512) m = 512; print m}' /proc/meminfo 2>/dev/null)
  mkdir -p /run/systemd/system
  printf '[Unit]\nDescription=ClusterForge: zware commando'"'"'s (bouwen)\n\n[Slice]\nMemoryMax=%sM\nMemorySwapMax=0\nCPUWeight=10\nIOWeight=10\n' "${mem:-1024}" > /run/systemd/system/` + HeavySlice + `
  systemctl daemon-reload >/dev/null 2>&1 || true
  echo "== zwaar commando: in ` + HeavySlice + ` (geheugen hoogstens ${mem:-1024} MiB), nice 19, ionice idle, GOFLAGS=-p=1"
  cf_sh=/bin/sh
  [ -n "${BASH_VERSION:-}" ] && cf_sh=/bin/bash
  export CF_BOUW_IN_SLICE=1
  exec systemd-run --quiet --scope --collect --slice=` + HeavySlice + ` \
    nice -n 19 ionice -c 3 "$cf_sh" "$0" "$@"
fi
export GOFLAGS="${GOFLAGS:--p=1}" GOGC="${GOGC:-50}" GOMAXPROCS="${GOMAXPROCS:-1}"
export MAKEFLAGS="${MAKEFLAGS:--j1}" NODE_OPTIONS="${NODE_OPTIONS:---max-old-space-size=768}"
# Tijdelijke bestanden en de Go-cache op schijf, niet in /tmp: in een LXC (en
# op Debian 13) is /tmp een tmpfs die als geheugen telt (incident 6/12:
# 1,6 GB "shared" op cf-02). Na afloop gaan de tijdelijke bestanden weg.
CF_BOUW_TMP=${CF_BOUW_TMP:-/var/tmp/cf-bouw}
mkdir -p "$CF_BOUW_TMP/tmp" "$CF_BOUW_TMP/go-build" 2>/dev/null || true
export TMPDIR="$CF_BOUW_TMP/tmp" GOTMPDIR="$CF_BOUW_TMP/tmp" GOCACHE="${GOCACHE:-$CF_BOUW_TMP/go-build}"
trap 'rm -rf "$CF_BOUW_TMP/tmp"' EXIT
docker() {
  case "$1 ${2:-}" in
    "build "* | "buildx build" | "image build")
      command docker "$@" --cgroup-parent=` + HeavySlice + ` --build-arg GOFLAGS=-p=1 --build-arg GOGC=50 ;;
    *) command docker "$@" ;;
  esac
}
`

// WrapHeavy zet de prelude voor een zwaar shellscript. Een script met een
// andere interpreter blijft zoals het is.
func WrapHeavy(script string) string {
	if strings.HasPrefix(script, "#!") {
		first, rest, _ := strings.Cut(script, "\n")
		if !shellShebang.MatchString(first) {
			return script
		}
		return first + "\n" + heavyPrelude + rest
	}
	return heavyPrelude + script
}

// heavyCheck weigert een zwaar commando op het eigen cluster van
// ClusterForge als niet alle nodes daarvan verbonden zijn, of als een
// gekozen node het VIP heeft.
func heavyCheck(self string, all, chosen []updates.Node) error {
	if self == "" {
		return nil
	}
	hit := false
	for _, n := range chosen {
		if n.ClusterID == nil || n.ClusterSlug != self {
			continue
		}
		hit = true
		if n.VIPHolder {
			return &ConflictError{fmt.Sprintf("%s heeft het VIP van ClusterForge zelf: daar wordt niet gebouwd (een volle node legt de webinterface plat). Kies een andere node van het cluster.", n.Hostname)}
		}
	}
	if !hit {
		return nil
	}
	var down []string
	vip := false
	for _, n := range all {
		if n.ClusterID == nil || n.ClusterSlug != self {
			continue
		}
		if !n.Online {
			down = append(down, n.Hostname)
		}
		vip = vip || n.VIPHolder
	}
	switch {
	case len(down) > 0:
		return &ConflictError{fmt.Sprintf("niet alle nodes van ClusterForge zelf zijn gezond (%s niet verbonden): bouwen kan pas als alle nodes er zijn, anders blijft er geen reserve over", strings.Join(down, ", "))}
	case !vip:
		return &ConflictError{"geen enkele node van ClusterForge zelf heeft nu het VIP: bouwen kan pas als het cluster gezond is"}
	}
	return nil
}
