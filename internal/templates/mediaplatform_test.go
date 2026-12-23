package templates

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// mpContext is media-platform op drie nodes, gerenderd voor de tweede, met
// de parameters van de test plus extra.
func mpContext(t *testing.T, extra map[string]any) (*Template, Context) {
	t.Helper()
	tpl, ok := Latest("media-platform")
	if !ok {
		t.Fatal("geen template media-platform")
	}
	in := map[string]any{
		"vip": "192.168.10.150", "vrid": 50, "auth_pass": "geheim12", "db_vip": "192.168.10.144",
		"platform_ref": "claude/stappenplan-uitwerken-lu4uv3", "seaweedfs_image": "chrislusf/seaweedfs:3.97",
		"db_password": "Wachtwoord-123", "office_jwt_secret": "officegeheim1", "office_link_secret": "linkgeheim12",
		"media_worker_key": "mediasleutel1",
	}
	for k, v := range extra {
		in[k] = v
	}
	params, err := tpl.Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	c := Context{Params: params, Cluster: ClusterInfo{Name: "Platform", Slug: "platform", Environment: "prod"}}
	for i := 1; i <= 3; i++ {
		c.Nodes = append(c.Nodes, NodeInfo{Hostname: fmt.Sprintf("media-%02d", i), Role: "node", Index: i,
			Address: fmt.Sprintf("192.168.10.%d", 145+i), Prefix: 24, Interface: "eth0"})
	}
	c.Node = &c.Nodes[1]
	return tpl, c
}

func TestRenderMediaPlatform(t *testing.T) {
	tpl, c := mpContext(t, nil)
	// Bug 19/12: nieuwe CT's kregen geen /dev/fuse; het template vraagt FUSE aan.
	if !tpl.Fuse {
		t.Fatal("media-platform moet fuse: true zetten")
	}
	// Bug 19/12: de master van node 1 krijgt pas een leider als de meeste
	// nodes draaien; die wachtstap komt dus na de software van alle nodes.
	steps, err := tpl.Steps("node", c)
	if err != nil {
		t.Fatal(err)
	}
	var late []string
	for _, s := range steps {
		if s.AfterAll {
			late = append(late, s.Title)
		}
	}
	if len(late) != 2 || late[0] != "SeaweedFS-master antwoordt" || late[1] != "nodes schrijven en lezen bij elkaar (SeaweedFS)" {
		t.Fatalf("stappen na alle nodes: %v", late)
	}
	params := c.Params
	if params["replication"] != "001" || params["nodes"] != 3 || params["db_password"] == nil || params["arr"] != false ||
		params["blob_split"] != false {
		t.Fatalf("standaarden: %+v", params)
	}
	files, services := npmFiles(t, tpl, c)
	// cf-platform krijgt nooit een service-stap: alleen keepalived start het.
	if strings.Contains(strings.Join(services, ","), "cf-platform,") || strings.HasSuffix(strings.Join(services, ","), "cf-platform") {
		t.Fatalf("services: %v", services)
	}
	peers := "192.168.10.146:9333,192.168.10.147:9333,192.168.10.148:9333"
	for path, want := range map[string][]string{
		"/etc/clusterforge/seaweedfs.yaml": {"image: chrislusf/seaweedfs:3.97", "master -ip=192.168.10.147", "-peers=" + peers,
			"-defaultReplication=001", "-mserver=" + peers, "-port=8081", "-defaultReplicaPlacement=001"},
		"/etc/seaweedfs/filer.toml": {"[postgres2]", `hostname = "192.168.10.144"`, "port = 5432", `database = "seaweedfs"`, `password = "Wachtwoord-123"`},
		"/etc/clusterforge/platform.env": {"DATA_ROOT=/srv/platform-data\n", "NODE_NAME=media-02\n",
			"PLATFORM_DATABASE_URL=postgresql+asyncpg://platform:Wachtwoord-123@192.168.10.144:5432/platform\n",
			"PLATFORM_CLUSTER_NODES=media-01=192.168.10.146,media-02=192.168.10.147,media-03=192.168.10.148\n",
			"OFFICE_JWT_SECRET=officegeheim1\n", "ANALYSE=aan\n", "BEELD=aan\n", "PLAATSEN=aan\n",
			"MODELLEN_ROOT=/opt/cf-platform/modellen\n", "SLEUTELS_ROOT=/var/lib/cf-platform/sleutels/gezichten\n",
			"ANALYSE_WORKER_KEY=" + sha256hex("analyse mediasleutel1") + "\n", "\nARR=uit\n", "\nPLATFORM_BLOB_SPLIT=false\n",
			"\nPLATFORM_BLOB_DEFAULT_COPIES=2\n"},
		"/etc/clusterforge/platform-arr.yaml": {"qbittorrent:\n    restart: \"no\"\n    volumes:\n      - /var/lib/cf-platform/arr/qbittorrent:/config\n      - /var/lib/cf-platform/torrents:/downloads\n",
			"      - /var/lib/cf-platform/arr:/data/arr\n", "prowlarr:\n    restart: \"no\"\n    volumes:\n      - /var/lib/cf-platform/arr/prowlarr:/config\n",
			"prowlarr:\n    restart: \"no\"\n", "platform:\n    volumes:\n      - /var/lib/cf-platform/torrents:/data/import/torrents\n"},
		"/etc/clusterforge/platform-analyse.yaml":      {"analyse:\n    image: cf-platform:local", "analyse-omzetten:", "PLATFORM_ANALYSE_POSTGRES: \"true\""},
		"/etc/systemd/system/cf-platform-status.timer": {"OnUnitActiveSec=60"},
		"/etc/clusterforge/platform-cluster.yaml": {"PLATFORM_MODE: cluster", `restart: "no"`, "image: cf-platform:local",
			"PLATFORM_BLOB_SPLIT: ${PLATFORM_BLOB_SPLIT:-false}\n", "PLATFORM_BLOB_DEFAULT_COPIES: ${PLATFORM_BLOB_DEFAULT_COPIES:-3}\n"},
		"/usr/local/lib/clusterforge/platform-src.sh": {"REF='claude/stappenplan-uitwerken-lu4uv3'", "SRC=/opt/cf-platform/src", "-p cf-platform"},
		"/usr/local/lib/clusterforge/platform-ctl.sh": {"docker image inspect -f '{{.Id}}' cf-platform:local", "-f /etc/clusterforge/platform-cluster.yaml",
			"docker compose -p cf-platform", "VIP='192.168.10.150'", "overstap proef|echt", "db-copy \"$url\" --leegmaken",
			"REPLICATIE='001'", "db_backup\n    systemctl restart cf-platform", "\"app\":\"media-platform\"", "--format '{{.Names}} {{.Status}}'",
			"sleutels-klaar) sleutels_klaar ;;", "python -m app.cli sleutels-check </dev/null",
			"docker info --format '{{.MemoryLimit}} {{.CPUCfsQuota}}'", "mapregels) shift; mapregels \"$@\" ;;"},
		"/etc/systemd/system/cf-platform.service": {"ConditionPathExists=/var/lib/cf-platform/actief\n", "\nBindsTo=keepalived.service\n",
			"\nAfter=docker.service cf-platform-mount.service keepalived.service\n", "\nSuccessExitStatus=3\n"},
		"/etc/systemd/system/cf-platform-mount.service": {"\nExecStart=/usr/local/lib/clusterforge/platform-ctl.sh mount\n",
			"\nMemoryMax=2G\n", "\nMemorySwapMax=0\n", "\nEnvironment=GOMEMLIMIT=1280MiB\n"},
		"/etc/keepalived/keepalived.conf": {"\n    timeout 30\n    fall 6\n", "priority 140\n", "nopreempt", "notify_master", "192.168.10.146\n        192.168.10.148\n", "include /etc/keepalived/conf.d/*.conf\n"},
	} {
		got, ok := files[path]
		if !ok {
			t.Errorf("geen bestand %s", path)
			continue
		}
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s mist %q:\n%s", path, w, got)
			}
		}
	}
	// De mount geeft geen replicatie mee: de filer kiest per map (fs.configure).
	for _, l := range strings.Split(files["/etc/systemd/system/cf-platform-mount.service"], "\n") {
		if strings.HasPrefix(l, "ExecStart=") && strings.Contains(l, "-replication") {
			t.Errorf("mount met -replication: %s", l)
		}
	}
	scripts := []string{"/usr/local/lib/clusterforge/platform-src.sh", "/usr/local/lib/clusterforge/platform-ctl.sh", "/usr/local/lib/clusterforge/platform-weed.sh"}
	for _, path := range scripts {
		for _, sh := range []string{"sh", "dash"} {
			if _, err := exec.LookPath(sh); err != nil {
				continue
			}
			cmd := exec.Command(sh, "-n")
			cmd.Stdin = strings.NewReader(files[path])
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s -n %s: %v %s", sh, path, err, out)
			}
		}
	}
	if _, err := exec.LookPath("shellcheck"); err == nil {
		dir := t.TempDir()
		for _, path := range scripts {
			p := filepath.Join(dir, filepath.Base(path))
			must(t, os.WriteFile(p, []byte(files[path]), 0o755))
			if out, err := exec.Command("shellcheck", "-s", "sh", "-S", "warning", p).CombinedOutput(); err != nil {
				t.Errorf("shellcheck %s:\n%s", path, out)
			}
		}
	}
}

// De sleutels gaan met wissen naar de andere nodes, maar alleen na
// sleutels-klaar op de VIP-node: faalt die, dan kopieert de sync niets
// (syncBefore in de agent). De back-ups wissen nooit.
func TestMediaPlatformSyncs(t *testing.T) {
	tpl, c := mpContext(t, nil)
	syncs, err := tpl.RenderSyncs(c)
	if err != nil || len(syncs) != 3 {
		t.Fatalf("syncs: %+v %v", syncs, err)
	}
	if s := syncs[0]; s.Name != "platform-sleutels" || s.Source != "/var/lib/cf-platform/sleutels/" || s.Target != s.Source ||
		!s.Delete || s.Before != "/usr/local/lib/clusterforge/platform-ctl.sh sleutels-klaar" || !s.Alert {
		t.Errorf("sync van de sleutels: %+v", s)
	}
	if s := syncs[1]; s.Name != "platform-arr" || s.Source != "/var/lib/cf-platform/arr/" || s.Target != s.Source || !s.Delete ||
		s.Before != "/usr/local/lib/clusterforge/platform-ctl.sh arr-klaar" || !slices.Contains(s.Exclude, "MediaCover/") {
		t.Errorf("sync van mediabeheer: %+v", s)
	}
	if s := syncs[2]; s.Name != "platform-backups" || s.Delete || s.Before != "" {
		t.Errorf("sync van de back-ups: %+v", s)
	}
}

// mpNode is een nagespeelde node van media-platform: platform-ctl.sh met de
// paden van de node in een eigen map, en nep-commando's. Een bestand in die
// map zet een toestand aan: vip (deze node heeft het VIP), mounted,
// active-<unit> (systemctl is-active), cli-<commando> (wat app.cli
// <commando> in de container afdrukt; zonder bestand kent de versie het
// commando niet) met cli-<commando>.rc, uid (stat -c %u van elke map),
// docker-info, nproc, services (compose config --services), healthy (/health,
// pas als compose up --no-build van de app liep: app-up), vol-status en leader
// (de master van SeaweedFS), fs-conf, weed-fails en weed-noapply (weed
// shell, zie weedStub), arr-running. Een paar laten een stap wachten of
// iets doen: app-blocks (compose up van de app loopt tot app-stop), app-crash
// (compose up van de app stopt meteen met 1), koppel-blocks (arr-koppel
// wacht op koppel-go), arrup-blocks (up -d van qBittorrent en Prowlarr wacht
// op arrup-go), health-drops-vip en koppel-drops-vip (die stap neemt het VIP
// weg). De printserver: print-image (het image cf-printserver:local bestaat;
// docker build maakt het), print-build-fails, print-state (de stand van zijn
// container; zonder bestand bestaat hij niet) en ss (wat ss -ltnp toont).
// nft -f schrijft zijn invoer in nft-in. Elk nep-commando schrijft zijn
// argumenten in log.
// weedStub is weed shell: het schrijft zijn invoer in weed-in en doet
// fs.configure na op fs-conf (een regel per map: "map collectie replicatie",
// - voor leeg), met de JSON van fs.configure zoals protojson die schrijft
// (wisselend aantal spaties na de dubbele punt). Met weed-fails faalt het
// zonder uitvoer (geen master of filer), met weed-noapply schrijft
// -apply niets. Met weed-locked heeft een ander het slot (replicatie --nu):
// lock komt dan niet terug, dus wat erna komt gebeurt niet.
const weedStub = `echo "weed $*" >> "$CF_TEST_DIR/log"
if [ -f "$CF_TEST_DIR/weed-fails" ]; then cat >/dev/null; echo "error: no filer" >&2; exit 1; fi
conf=$CF_TEST_DIR/fs-conf
touch "$conf"
tee -a "$CF_TEST_DIR/weed-in" | while read -r cmd args; do
  [ "$cmd" = lock ] && [ -f "$CF_TEST_DIR/weed-locked" ] && exit 1
  [ "$cmd" = fs.configure ] || continue
  if [ -n "$args" ]; then
    p=-; c=-; r=-
    for a in $args; do case $a in
      -locationPrefix=*) p=${a#*=};; -collection=*) c=${a#*=};; -replication=*) r=${a#*=};; esac; done
    if [ ! -f "$CF_TEST_DIR/weed-noapply" ]; then
      grep -v "^$p " "$conf" > "$conf.new"; echo "$p $c $r" >> "$conf.new"; mv "$conf.new" "$conf"
    fi
  fi
  printf '{\n  "version":  0,\n  "locations":  ['
  sep=""
  while read -r p c r; do
    [ "$c" = - ] && c=""; [ "$r" = - ] && r=""
    printf '%s\n    {\n      "locationPrefix":  "%s",\n      "collection": "%s",\n      "replication":  "%s",\n      "ttl":  "",\n      "diskType":  "",\n      "readOnly":  false\n    }' "$sep" "$p" "$c" "$r"
    sep=,
  done < "$conf"
  printf '\n  ]\n}\n\n'
done`

type mpNode struct {
	t           *testing.T
	dir, script string
}

func newMPNode(t *testing.T, files map[string]string) *mpNode {
	t.Helper()
	dir := t.TempDir()
	paths := strings.NewReplacer(
		"/etc/clusterforge/", dir+"/etc/",
		"/srv/platform-data", dir+"/data",
		"/opt/cf-platform/src", dir+"/src",
		"/opt/cf-platform/modellen", dir+"/modellen",
		"/opt/platform/data", dir+"/single",
		"/run/cf-platform.hash", dir+"/hash",
		"/run/cf-platform-arr.", dir+"/run-arr.",
		"/run/cf-platform-backup.", dir+"/run-backup.",
		"/run/cf-platform-gezond", dir+"/run-gezond",
		"/run/cf-platform-mount.", dir+"/run-mount.",
		"/run/cf-platform-start", dir+"/run-start",
		"/run/cf-platform-verfris", dir+"/run-verfris",
		"/run/cf-platform-waakhond-herstart", dir+"/run-waakhond-herstart",
		"/sys/fs/cgroup", dir+"/cg",
		"/var/log/cf-platform-heap", dir+"/heaplog",
		"/var/log/cf-platform-qbit.log", dir+"/qbitlog",
		"/var/backups/cf-platform", dir+"/backups",
		"/var/lib/clusterforge", dir+"/varlib",
		"/var/lib/cf-platform", dir+"/cfp",
		"/usr/local/bin/weed", "weed",
		"/var/cache/weed-mount", dir+"/weedcache",
		"/etc/systemd/system/clamav-daemon.", dir+"/systemd/clamav-daemon.",
		"/etc/clamav/", dir+"/clamav/",
		"/var/lib/clamav", dir+"/clamavdb",
	)
	n := &mpNode{t: t, dir: dir, script: filepath.Join(dir, "platform-ctl.sh")}
	must(t, os.MkdirAll(filepath.Join(dir, "bin"), 0o755))
	must(t, os.MkdirAll(filepath.Join(dir, "src/infra/single"), 0o755))
	must(t, os.MkdirAll(filepath.Join(dir, "data"), 0o755))
	for path, content := range files {
		if strings.HasPrefix(path, "/etc/clusterforge/") {
			write(t, map[string]string{paths.Replace(path): paths.Replace(content)})
		}
	}
	must(t, os.WriteFile(n.script, []byte(paths.Replace(files["/usr/local/lib/clusterforge/platform-ctl.sh"])), 0o755))
	realStat, err := exec.LookPath("stat")
	if err != nil {
		t.Skip("stat staat niet op deze machine")
	}
	realSleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep staat niet op deze machine")
	}
	realSha, err := exec.LookPath("sha256sum")
	if err != nil {
		t.Skip("sha256sum staat niet op deze machine")
	}
	stubs := map[string]string{
		"ip": `case "$*" in *docker0*) [ -f "$CF_TEST_DIR/docker0" ] && echo "3: docker0    inet $(cat "$CF_TEST_DIR/docker0")/16 scope global docker0"; exit 0;; esac
[ -f "$CF_TEST_DIR/vip" ] && echo "2: eth0    inet 192.168.10.150/24 scope global secondary eth0"; exit 0`,
		"mountpoint": `[ -f "$CF_TEST_DIR/mount-hangs" ] && exec ` + realSleep + ` 60
[ -f "$CF_TEST_DIR/mounted" ]`,
		"systemctl": `case "$1 $2" in "is-active --quiet") [ -f "$CF_TEST_DIR/active-$3" ]; exit $?;; "is-failed --quiet") exit 1;; esac
case "$*" in
*ExecMainStartTimestampMonotonic*) cat "$CF_TEST_DIR/mount-start" 2>/dev/null; exit 0;;
*ActiveEnterTimestampMonotonic*) cat "$CF_TEST_DIR/platform-start" 2>/dev/null; exit 0;;
*ControlGroup*) cat "$CF_TEST_DIR/mount-cg" 2>/dev/null; exit 0;;
*MainPID*) cat "$CF_TEST_DIR/mount-pid" 2>/dev/null; exit 0;;
"show "*) exit 0;;
"stop cf-platform-mount") rm -f "$CF_TEST_DIR/mounted";;
"start --no-block cf-platform-mount") : > "$CF_TEST_DIR/mounted";;
esac
echo "systemctl $*" >> "$CF_TEST_DIR/log"`,
		"hostname":   `echo media-02`,
		"pg_isready": `[ -f "$CF_TEST_DIR/db-weg" ] && exit 2; exit 0`,
		"nft": `case "$*" in *-f*) cat > "$CF_TEST_DIR/nft-in";; *) cat > /dev/null;; esac
echo "nft $*" >> "$CF_TEST_DIR/log"; [ ! -f "$CF_TEST_DIR/nft-fails" ]`,
		"ss":          `cat "$CF_TEST_DIR/ss" 2>/dev/null; exit 0`,
		"systemd-run": `echo "systemd-run $*" >> "$CF_TEST_DIR/log"`,
		"sha256sum": `case "$*" in */geo/*) [ -f "$CF_TEST_DIR/geo-sha-hangs" ] && exec ` + realSleep + ` 60;; esac
exec ` + realSha + ` "$@"`,
		"stat": `case "$*" in */geo/*) [ -f "$CF_TEST_DIR/geo-stat-hangs" ] && exec ` + realSleep + ` 60;; esac
if [ "$1 $2" = "-c %u" ] && [ -f "$CF_TEST_DIR/uid" ]; then cat "$CF_TEST_DIR/uid"; exit 0; fi
exec ` + realStat + ` "$@"`,
		"chown": `echo "chown $*" >> "$CF_TEST_DIR/log"`,
		"setpriv": `echo "setpriv $*" >> "$CF_TEST_DIR/log"
while case "$1" in --*) true;; *) false;; esac; do shift; done; exec "$@"`,
		"sleep": `exit 0`,
		"nproc": `cat "$CF_TEST_DIR/nproc" 2>/dev/null || echo 8`,
		"curl": `case "$*" in
*/health*) code=""; case "$*" in *http_code*) code=1;; esac
  if [ -f "$CF_TEST_DIR/healthy" ] && [ -f "$CF_TEST_DIR/app-up" ]; then
    [ -f "$CF_TEST_DIR/health-drops-vip" ] && rm -f "$CF_TEST_DIR/vip"
    [ -n "$code" ] && printf 200; exit 0
  fi
  [ -n "$code" ] && printf 503; exit 22;;
*/vol/status*) cat "$CF_TEST_DIR/vol-status";;
*/debug/pprof/*) [ -f "$CF_TEST_DIR/pprof-up" ] || exit 7
  o=""; while [ $# -gt 0 ]; do [ "$1" = -o ] && o=$2; shift; done
  case "$o" in *goroutine-*) echo "goroutine profile: total 4321" > "$o";; *.txt) cat "$CF_TEST_DIR/pprof-heap" > "$o";; *) echo gz > "$o";; esac;;
*/api/version*) [ -f "$CF_TEST_DIR/ollama-up" ] || exit 7; echo '{"version":"0.12.3"}';;
*/cluster/status*) if [ -s "$CF_TEST_DIR/leader" ]; then cat "$CF_TEST_DIR/leader"
  elif [ -f "$CF_TEST_DIR/leader" ]; then echo '{"IsLeader":true}'
  elif [ -f "$CF_TEST_DIR/follower" ]; then echo '{"Leader":"192.168.10.148:9333","Peers":["192.168.10.146:9333"]}'
  else echo '{}'; fi;;
*) exit 1;;
esac`,
		"weed": weedStub,
		"pg_dump": `echo "pg_dump $* PGPASSWORD=$PGPASSWORD" >> "$CF_TEST_DIR/log"
while [ $# -gt 0 ]; do [ "$1" = -f ] && echo dump > "$2"; shift; done`,
		"docker": `echo "docker $*${PLATFORM_BLOB_SPLIT:+ [PLATFORM_BLOB_SPLIT=$PLATFORM_BLOB_SPLIT]}" >> "$CF_TEST_DIR/log"
[ "$1" = compose ] && echo "cpus ${MEDIA_CPUS:-} ${OFFICE_CPUS:-} ${ANALYSE_CPUS:-}" > "$CF_TEST_DIR/cpus"
[ "$1 $3" = "info {{.NCPU}}" ] && { cat "$CF_TEST_DIR/docker-ncpu" 2>/dev/null; exit 0; }
w() { i=0; while [ ! -f "$CF_TEST_DIR/$1" ] && [ $i -lt 400 ]; do ` + realSleep + ` 0.025; i=$((i + 1)); done; }
case "$1" in
info) cat "$CF_TEST_DIR/docker-info" 2>/dev/null;;
network) case "$2" in inspect) eval "n=\${$#}"; cat "$CF_TEST_DIR/net-$n" 2>/dev/null || exit 1;; rm) rm -f "$CF_TEST_DIR/net-$3";; esac;;
inspect) case "$*" in *printserver*) cat "$CF_TEST_DIR/print-state" 2>/dev/null;; *) cat "$CF_TEST_DIR/app-state" 2>/dev/null;; esac;;
image) case "$*" in *cf-printserver*) [ -f "$CF_TEST_DIR/print-image" ]; exit $?;; esac;;
build) case "$*" in *cf-printserver*) [ -f "$CF_TEST_DIR/print-build-fails" ] && exit 1; : > "$CF_TEST_DIR/print-image";; esac;;
ps) case "$*" in *project=cf-upscaler*|*project=cf-ondertitelaar*) [ -f "$CF_TEST_DIR/gpu-running" ] && echo gpu1; exit 0;;
  *service=printserver*) [ -f "$CF_TEST_DIR/print-state" ] && echo print1; exit 0;; esac
  [ -f "$CF_TEST_DIR/arr-running" ] || exit 0
  case "$*" in *service=qbittorrent*) echo qbit1;; *service=prowlarr*) echo prowl1;; esac;;
compose) case "$*" in
  *" config --services"*) cat "$CF_TEST_DIR/services";;
  *" exec -T platform python -m app.cli "*)
    sub=${*##*app.cli }; sub=${sub%% *}
    if [ "$sub" = arr-koppel ]; then
      [ -f "$CF_TEST_DIR/koppel-drops-vip" ] && rm -f "$CF_TEST_DIR/vip"
      [ -f "$CF_TEST_DIR/koppel-blocks" ] && w koppel-go
    fi
    [ -f "$CF_TEST_DIR/cli-$sub" ] || { echo "app.cli: invalid choice: '$sub'" >&2; exit 2; }
    cat "$CF_TEST_DIR/cli-$sub"; exit "$(cat "$CF_TEST_DIR/cli-$sub.rc" 2>/dev/null || echo 0)";;
  *" up --no-build "*)
    [ -f "$CF_TEST_DIR/app-crash" ] && exit 1
    : > "$CF_TEST_DIR/app-up"
    [ -f "$CF_TEST_DIR/app-blocks" ] && w app-stop;;
  *" up -d --no-deps "*) [ -f "$CF_TEST_DIR/arrup-blocks" ] && w arrup-go;;
  esac;;
esac
exit 0`,
	}
	for name, body := range stubs {
		must(t, os.WriteFile(filepath.Join(dir, "bin", name), []byte("#!/bin/sh\n"+body+"\n"), 0o755))
	}
	return n
}

// set zet toestanden aan (inhoud "" is een leeg bestand) of uit (nil).
func (n *mpNode) set(states map[string]*string) {
	n.t.Helper()
	for name, v := range states {
		p := filepath.Join(n.dir, name)
		if v == nil {
			_ = os.Remove(p)
			continue
		}
		must(n.t, os.MkdirAll(filepath.Dir(p), 0o755))
		must(n.t, os.WriteFile(p, []byte(*v), 0o644))
	}
}

// cmd is platform-ctl.sh met de nep-commando's; de log blijft staan.
func (n *mpNode) cmd(args ...string) *exec.Cmd {
	cmd := exec.Command("/bin/sh", append([]string{n.script}, args...)...)
	cmd.Env = append(os.Environ(), "PATH="+filepath.Join(n.dir, "bin")+":"+os.Getenv("PATH"), "CF_TEST_DIR="+n.dir)
	return cmd
}

// run draait platform-ctl.sh met een lege log, tot ook wat het op de
// achtergrond startte (arr_start) klaar is.
func (n *mpNode) run(args ...string) (string, error) {
	n.t.Helper()
	_ = os.Remove(filepath.Join(n.dir, "log"))
	out, err := n.cmd(args...).CombinedOutput()
	return string(out), err
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// started is platform-ctl.sh op de achtergrond. done sluit pas als ook wat
// het zelf op de achtergrond startte klaar is (de uitvoer is een pipe).
type started struct {
	out  syncBuf
	done chan struct{}
	err  error
}

func (n *mpNode) start(args ...string) *started {
	n.t.Helper()
	s := &started{done: make(chan struct{})}
	cmd := n.cmd(args...)
	cmd.Stdout, cmd.Stderr = &s.out, &s.out
	must(n.t, cmd.Start())
	go func() { s.err = cmd.Wait(); close(s.done) }()
	return s
}

func (s *started) wait(t *testing.T) error {
	t.Helper()
	select {
	case <-s.done:
		return s.err
	case <-time.After(30 * time.Second):
		t.Fatalf("platform-ctl.sh stopte niet:\n%s", s.out.String())
		return nil
	}
}

// waitFor wacht tot ok, hoogstens tien seconden.
func (n *mpNode) waitFor(what string, ok func() bool) {
	n.t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			n.t.Fatalf("wachten op %s:\n%s", what, n.log())
		}
	}
}

// upArr is up met mediabeheer: de app (compose up op de voorgrond) loopt tot
// arr_start zijn laatste regel "Mediabeheer: …" schreef.
func (n *mpNode) upArr() (string, error) {
	n.t.Helper()
	_ = os.Remove(filepath.Join(n.dir, "log"))
	n.set(map[string]*string{"app-blocks": on(""), "app-stop": nil, "app-up": nil})
	s := n.start("up")
	n.waitFor("Mediabeheer:", func() bool { return strings.Contains(s.out.String(), "Mediabeheer:") })
	n.set(map[string]*string{"app-stop": on("")})
	err := s.wait(n.t)
	n.set(map[string]*string{"app-blocks": nil})
	return s.out.String(), err
}

func (n *mpNode) log() string {
	b, _ := os.ReadFile(filepath.Join(n.dir, "log"))
	return string(b)
}

func on(s string) *string { return &s }

// TestMediaPlatformSleutelsKlaar: de controle vóór de sync met wissen laat
// alleen door als alles klopt; anders kopieert en wist de sync niets. Een
// node die niet stuurt (geen VIP van het platform, of het platform draait er
// niet) stopt met protocol.SyncBeforeSkip (113: de agent telt de run als
// overgeslagen), een fout van de sleutels met 1.
func TestMediaPlatformSleutelsKlaar(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	keys := filepath.Join(n.dir, "cfp/sleutels/gezichten")
	must(t, os.MkdirAll(keys, 0o700))
	ok := map[string]*string{"vip": on(""), "active-cf-platform": on(""), "uid": on("10001\n"),
		"cli-sleutels-check": on("sleutelmap: in orde\n"), "cli-sleutels-check.rc": on("0"),
		"src/infra/single/compose.analyse.yaml": on("")}
	for _, tc := range []struct {
		name  string
		state map[string]*string
		setup func(t *testing.T)
		want  string
		code  int
		exec  bool // sleutels-check in de container gedraaid
	}{
		{"zonder VIP", map[string]*string{"vip": nil}, nil,
			"Niets gekopieerd of gewist: deze node heeft het VIP van het platform (192.168.10.150) niet", protocol.SyncBeforeSkip, false},
		{"platform draait niet", map[string]*string{"active-cf-platform": nil}, nil,
			"Niets gekopieerd of gewist: het platform draait hier niet", protocol.SyncBeforeSkip, false},
		// Zonder de analyse zijn er geen sleutels: overslaan, ook zonder map.
		{"analyse uit", map[string]*string{"src/infra/single/compose.analyse.yaml": nil}, func(t *testing.T) { must(t, os.RemoveAll(filepath.Dir(keys))) },
			"de analyse (gezichten) staat uit", protocol.SyncBeforeSkip, false},
		{"andere eigenaar", map[string]*string{"uid": on("0\n")}, nil, "niet van uid 10001", 1, false},
		{"map ontbreekt", nil, func(t *testing.T) { must(t, os.Remove(keys)) }, "is geen gewone map", 1, false},
		{"map is een symlink", nil, func(t *testing.T) {
			must(t, os.Rename(keys, keys+".echt"))
			must(t, os.Symlink(keys+".echt", keys))
		}, "is geen gewone map", 1, false},
		{"bovenliggende map is een symlink", nil, func(t *testing.T) {
			parent := filepath.Dir(keys)
			must(t, os.Rename(parent, parent+".echt"))
			must(t, os.Symlink(parent+".echt", parent))
		}, "is geen gewone map", 1, false},
		{"versie zonder sleutels-check", map[string]*string{"cli-sleutels-check": nil}, nil, "niets gekopieerd of gewist", 1, true},
		{"sleutel ontbreekt", map[string]*string{"cli-sleutels-check.rc": on("1")}, nil, "niets gekopieerd of gewist", 1, true},
		// Een fout van sleutels-check met de code van overslaan blijft een
		// fout: de node met het VIP stuurt, dus niet overgeslagen.
		{"sleutels-check stopt met de code van overslaan", map[string]*string{"cli-sleutels-check.rc": on(fmt.Sprint(protocol.SyncBeforeSkip))}, nil,
			"niets gekopieerd of gewist", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			must(t, os.RemoveAll(filepath.Join(n.dir, "cfp")))
			must(t, os.MkdirAll(keys, 0o700))
			n.set(ok)
			n.set(tc.state)
			if tc.setup != nil {
				tc.setup(t)
			}
			out, err := n.run("sleutels-klaar")
			var ee *exec.ExitError
			if !errors.As(err, &ee) || ee.ExitCode() != tc.code || !strings.Contains(out, tc.want) {
				t.Errorf("sleutels-klaar gaf %v (code %d verwacht):\n%s", err, tc.code, out)
			}
			if got := strings.Contains(n.log(), "app.cli sleutels-check"); got != tc.exec {
				t.Errorf("sleutels-check gedraaid: %v:\n%s", got, n.log())
			}
		})
	}
	n.set(ok)
	must(t, os.RemoveAll(filepath.Join(n.dir, "cfp")))
	must(t, os.MkdirAll(keys, 0o700))
	if out, err := n.run("sleutels-klaar"); err != nil || !strings.Contains(out, "sleutelmap: in orde") {
		t.Errorf("sleutels-klaar: %v\n%s", err, out)
	}
	if l := n.log(); !strings.Contains(l, "docker compose -p cf-platform") || !strings.Contains(l, "exec -T platform python -m app.cli sleutels-check") {
		t.Errorf("docker: %s", l)
	}
}

// TestMediaPlatformBackup: de back-up van de database laat de rijen van de
// tabellen van backup-wipe-tables weg, of die van de vaste lijst als de
// versie het commando niet kent of het platform hier niet draait.
func TestMediaPlatformBackup(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	fixed := []string{"face_person", "face", "face_scan", "face_owner", "blob_embed"}
	for _, tc := range []struct {
		name  string
		state map[string]*string
		want  []string
		exec  bool
	}{
		{"versie met het commando", map[string]*string{"active-cf-platform": on(""), "cli-backup-wipe-tables": on("face\nblob_embed\nfoo;drop\n")},
			[]string{"face", "blob_embed"}, true},
		{"versie zonder het commando", map[string]*string{"active-cf-platform": on(""), "cli-backup-wipe-tables": nil}, fixed, true},
		{"commando zegt niets bruikbaars", map[string]*string{"active-cf-platform": on(""), "cli-backup-wipe-tables": on("*\n")}, fixed, true},
		{"platform draait hier niet", map[string]*string{"active-cf-platform": nil, "cli-backup-wipe-tables": on("face\n")}, fixed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n.set(tc.state)
			out, err := n.run("db-backup")
			if err != nil {
				t.Fatalf("db-backup: %v\n%s", err, out)
			}
			var argv string
			for _, l := range strings.Split(n.log(), "\n") {
				if strings.HasPrefix(l, "pg_dump ") {
					argv, _, _ = strings.Cut(l, " PGPASSWORD=")
				}
			}
			var excl []string
			for _, f := range strings.Fields(argv) {
				if v, ok := strings.CutPrefix(f, "--exclude-table-data="); ok {
					excl = append(excl, v)
				}
			}
			if strings.Join(excl, " ") != strings.Join(tc.want, " ") || strings.Contains(argv, "Wachtwoord-123") ||
				!strings.Contains(argv, "-h 192.168.10.144 -p 5432 -U platform -d platform") {
				t.Errorf("pg_dump %s (weggelaten: %v)", argv, excl)
			}
			if got := strings.Contains(n.log(), "app.cli backup-wipe-tables"); got != tc.exec {
				t.Errorf("backup-wipe-tables gedraaid: %v", got)
			}
			// De melding in het meldingencentrum: alleen als de app hier draait.
			if got := strings.Contains(n.log(), "app.cli backup-melding gelukt --waar "); got != tc.exec {
				t.Errorf("backup-melding gedraaid: %v\n%s", got, n.log())
			}
		})
	}
	if dumps, _ := filepath.Glob(filepath.Join(n.dir, "backups", "platform-*-onbekend.dump")); len(dumps) == 0 {
		t.Error("geen back-up")
	}
}

// composeFiles zijn de -f-bestanden (alleen de naam) van de laatste docker
// compose in de log van de node.
func (n *mpNode) composeFiles() string {
	var files []string
	for _, l := range strings.Split(n.log(), "\n") {
		if !strings.HasPrefix(l, "docker compose ") {
			continue
		}
		files = files[:0]
		f := strings.Fields(l)
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "-f" {
				files = append(files, filepath.Base(f[i+1]))
			}
		}
	}
	return strings.Join(files, " ")
}

// TestMediaPlatformCompose: de grenzen van media, office en analyse alleen
// als Docker ze aankan en de versie ze heeft (zoals install.sh), en elk
// bestand alleen als zijn cpus op de node passen (Docker weigert meer); de
// analyse alleen met ANALYSE=aan en compose.analyse.yaml.
func TestMediaPlatformCompose(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	src := filepath.Join(n.dir, "src/infra/single")
	base := "compose.yaml compose.office.yaml compose.media.yaml"
	// Zoals in het platform (0.8.1 en 0.8.2).
	limits := map[string]string{
		"compose.office-limits.yaml":  "services:\n  office:\n    mem_limit: 2g\n    cpus: 2\n",
		"compose.media-limits.yaml":   "services:\n  media:\n    mem_limit: 3g\n    cpus: 3.0\n",
		"compose.analyse-limits.yaml": "services:\n  analyse:\n    cpus: 1.0\n    cpu_shares: 256\n  analyse-omzetten:\n    cpus: \"1.0\"\n",
	}
	for _, tc := range []struct {
		name  string
		state map[string]*string
		want  string
	}{
		{"0.8.0 zonder grenzen", map[string]*string{"docker-info": on("true true\n")}, base + " platform-cluster.yaml"},
		{"0.8.1, Docker zonder grenzen", map[string]*string{"src/infra/single/compose.analyse.yaml": on(""), "docker-info": on("false true\n")},
			base + " compose.analyse.yaml platform-analyse.yaml platform-cluster.yaml"},
		{"0.8.2 met grenzen", map[string]*string{"docker-info": on("true true\n")},
			base + " compose.office-limits.yaml compose.media-limits.yaml compose.analyse.yaml compose.analyse-limits.yaml platform-analyse.yaml platform-cluster.yaml"},
		{"0.8.2, docker info faalt", map[string]*string{"docker-info": nil},
			base + " compose.analyse.yaml platform-analyse.yaml platform-cluster.yaml"},
		{"0.8.2, 3 vCPU", map[string]*string{"docker-info": on("true true\n"), "nproc": on("3\n")},
			base + " compose.office-limits.yaml compose.media-limits.yaml compose.analyse.yaml compose.analyse-limits.yaml platform-analyse.yaml platform-cluster.yaml"},
		{"0.8.2, 2 vCPU: media zonder grenzen", map[string]*string{"nproc": on("2\n")},
			base + " compose.office-limits.yaml compose.analyse.yaml compose.analyse-limits.yaml platform-analyse.yaml platform-cluster.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if strings.HasPrefix(tc.name, "0.8.2") {
				for name, content := range limits {
					must(t, os.WriteFile(filepath.Join(src, name), []byte(content), 0o644))
				}
			}
			n.set(tc.state)
			if out, err := n.run("compose", "config"); err != nil {
				t.Fatalf("compose: %v %s", err, out)
			}
			if got := n.composeFiles(); got != tc.want {
				t.Errorf("bestanden:\n got %s\nwant %s", got, tc.want)
			}
		})
	}
	// up zegt het één keer, op de node zelf.
	n.set(map[string]*string{"vip": on(""), "mounted": on("")})
	out, err := n.run("up")
	if want := "Let op: compose.media-limits.yaml vraagt meer cpu's dan deze node heeft (2); media start zonder grenzen."; err != nil ||
		!strings.Contains(out, want) || strings.Contains(out, "office-limits") || strings.Contains(out, "analyse-limits") {
		t.Errorf("up met 2 vCPU: %v\n%s", err, out)
	}
	n.set(map[string]*string{"nproc": on("4\n")})
	if out, err := n.run("up"); err != nil || strings.Contains(out, "Let op") {
		t.Errorf("up met 4 vCPU: %v\n%s", err, out)
	}

	// Analyse uit: geen bestanden van de analyse, ook niet zijn grenzen.
	tpl, c = mpContext(t, map[string]any{"analyse": false})
	files, _ = npmFiles(t, tpl, c)
	n = newMPNode(t, files)
	src = filepath.Join(n.dir, "src/infra/single")
	for name := range limits {
		must(t, os.WriteFile(filepath.Join(src, name), nil, 0o644))
	}
	n.set(map[string]*string{"src/infra/single/compose.analyse.yaml": on(""), "docker-info": on("true true\n")})
	if out, err := n.run("compose", "ps"); err != nil {
		t.Fatalf("compose: %v %s", err, out)
	}
	if got, want := n.composeFiles(), base+" compose.office-limits.yaml compose.media-limits.yaml platform-cluster.yaml"; got != want {
		t.Errorf("analyse uit:\n got %s\nwant %s", got, want)
	}
}

// TestMediaPlatformUp: up start het platform alleen op de node met het VIP;
// zonder stopt het met 3, wat cf-platform.service als gewoon gestopt ziet.
func TestMediaPlatformUp(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	hash := filepath.Join(n.dir, "hash")

	n.set(map[string]*string{"mounted": on("")})
	out, err := n.run("up")
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 || !strings.Contains(out, "heeft het VIP 192.168.10.150 niet") {
		t.Fatalf("up zonder VIP: %v\n%s", err, out)
	}
	if strings.Contains(n.log(), "docker") {
		t.Errorf("up zonder VIP raakte docker: %s", n.log())
	}
	if _, err := os.Stat(hash); err == nil {
		t.Error("up zonder VIP schreef de vingerafdruk")
	}

	n.set(map[string]*string{"vip": on(""), "mounted": nil})
	if out, err := n.run("up"); !errors.As(err, &ee) || ee.ExitCode() != 1 || !strings.Contains(out, "is niet gemount") {
		t.Fatalf("up zonder mount: %v\n%s", err, out)
	}

	n.set(map[string]*string{"mounted": on("")})
	if out, err := n.run("up"); err != nil {
		t.Fatalf("up: %v\n%s", err, out)
	}
	if l := n.log(); !strings.Contains(l, " up --no-build --remove-orphans\n") {
		t.Errorf("docker: %s", l)
	}
	if _, err := os.Stat(hash); err != nil {
		t.Errorf("geen vingerafdruk: %v", err)
	}
}

// De hulpteksten zeggen wat er echt gebeurt: Versie wijzigen bouwt niet.
func TestMediaPlatformHelp(t *testing.T) {
	tpl, _ := mpContext(t, nil)
	help := map[string]string{}
	for _, p := range tpl.Params {
		help[p.Name] = p.Help
	}
	for name, want := range map[string][]string{
		"platform_ref": {"Versie wijzigen bouwt niet; gebruik het commando Platform bijwerken.", "Nooit install.sh op een clusternode."},
		"analyse":      {"±4 GB vrij op de schijf", "12 tot 16 GB RAM per node"},
		// De downloads staan op de oude node: qBittorrent begint niet opnieuw.
		"arr": {"na een failover mist qBittorrent de bestanden van een lopende download;", "de app ziet die als mislukt en zoekt de titel opnieuw."},
		"cpu": {"media 3 vCPU", "start media zonder grenzen"},
	} {
		for _, w := range want {
			if !strings.Contains(help[name], w) {
				t.Errorf("hulptekst van %s mist %q: %s", name, w, help[name])
			}
		}
	}
	if strings.Contains(help["platform_ref"], "bouwt de nieuwe versie") {
		t.Errorf("hulptekst van platform_ref: %s", help["platform_ref"])
	}
	if strings.Contains(help["arr"], "begint een lopende download opnieuw") {
		t.Errorf("hulptekst van arr: %s", help["arr"])
	}
}

// TestMediaPlatformArr: qBittorrent en Prowlarr alleen met ARR=aan en een
// versie met compose.arr.yaml, na de app en arr-koppel, met de downloads op
// de node; nooit meer na down of zonder het VIP.
func TestMediaPlatformArr(t *testing.T) {
	up := map[string]*string{"vip": on(""), "mounted": on(""), "healthy": on(""),
		"services": on("platform\noffice\nmedia\nqbittorrent\nprowlarr\n"), "cli-arr-koppel": on("qBittorrent: gekoppeld als gebruiker platform\n")}
	arrUp := " up -d --no-deps qbittorrent prowlarr\n"

	// Standaard uit, ook met compose.arr.yaml: up zoals altijd.
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	off := newMPNode(t, files)
	off.set(up)
	off.set(map[string]*string{"src/infra/single/compose.arr.yaml": on("")})
	if out, err := off.run("up"); err != nil {
		t.Fatalf("up: %v\n%s", err, out)
	}
	if l := off.log(); strings.Contains(l, "arr-koppel") || strings.Contains(l, "qbittorrent") || strings.Contains(l, "config --services") ||
		!strings.Contains(l, " up --no-build --remove-orphans\n") || strings.Contains(off.composeFiles(), "arr") {
		t.Errorf("ARR uit: %s", l)
	}
	if _, err := os.Stat(filepath.Join(off.dir, "cfp/torrents")); err == nil {
		t.Error("ARR uit maakte de map van de downloads")
	}
	// platform-arr.yaml telt dan niet mee in de vingerafdruk: geen herstart.
	off.set(map[string]*string{"active-cf-platform": on(""), "etc/platform-arr.yaml": on("services: {}\n")})
	if out, err := off.run("unchanged"); err != nil {
		t.Errorf("ARR uit, platform-arr.yaml gewijzigd: %v %s", err, out)
	}

	tpl, c = mpContext(t, map[string]any{"arr": true})
	files, _ = npmFiles(t, tpl, c)
	if !strings.Contains(files["/etc/clusterforge/platform.env"], "\nARR=aan\n") {
		t.Errorf("platform.env: %s", files["/etc/clusterforge/platform.env"])
	}
	n := newMPNode(t, files)
	n.set(up)

	// Aan, maar een versie zonder compose.arr.yaml: up zoals altijd.
	if out, err := n.run("up"); err != nil {
		t.Fatalf("up: %v\n%s", err, out)
	}
	if l := n.log(); strings.Contains(l, "arr-koppel") || !strings.Contains(l, " up --no-build --remove-orphans\n") {
		t.Errorf("zonder compose.arr.yaml: %s", l)
	}

	// Aan, met compose.arr.yaml: eerst de app, dan arr-koppel (pas als de app
	// antwoordt), dan de twee.
	n.set(map[string]*string{"src/infra/single/compose.arr.yaml": on("")})
	out, err := n.upArr()
	if err != nil {
		t.Fatalf("up: %v\n%s", err, out)
	}
	l := n.log()
	app := strings.Index(l, " up --no-build --remove-orphans platform office media\n")
	koppel := strings.Index(l, " exec -T platform python -m app.cli arr-koppel\n")
	arr := strings.Index(l, arrUp)
	if app < 0 || koppel < app || arr < koppel || !strings.Contains(out, "Prowlarr op http://192.168.10.150:9696") {
		t.Errorf("volgorde: app %d, koppel %d, arr %d\n%s\n%s", app, koppel, arr, l, out)
	}
	if got, want := n.composeFiles(), "compose.yaml compose.office.yaml compose.media.yaml platform-cluster.yaml compose.arr.yaml platform-arr.yaml"; got != want {
		t.Errorf("bestanden:\n got %s\nwant %s", got, want)
	}
	torrents := filepath.Join(n.dir, "cfp/torrents")
	if fi, err := os.Stat(torrents); err != nil || fi.Mode().Perm() != 0o750 || !strings.Contains(l, "chown 10001:10001 "+torrents+"\n") {
		t.Errorf("map van de downloads: %v %v\n%s", fi, err, l)
	}
	// Het mountpunt in de importmap maakt het platform zelf (uid 10001).
	if _, err := os.Stat(filepath.Join(n.dir, "data/import/torrents")); err != nil ||
		!strings.Contains(l, "setpriv --reuid=10001 --regid=10001 --clear-groups mkdir -p "+n.dir+"/data/import/torrents\n") {
		t.Errorf("mountpunt in de importmap: %v\n%s", err, l)
	}
	// Met ARR=aan telt platform-arr.yaml mee in de vingerafdruk.
	n.set(map[string]*string{"active-cf-platform": on("")})
	if out, err := n.run("unchanged"); err != nil {
		t.Errorf("unchanged na up: %v %s", err, out)
	}
	arrYAML := filepath.Join(n.dir, "etc/platform-arr.yaml")
	orig, err := os.ReadFile(arrYAML)
	must(t, err)
	must(t, os.WriteFile(arrYAML, append(append([]byte{}, orig...), "# anders\n"...), 0o644))
	if _, err := n.run("unchanged"); err == nil {
		t.Error("unchanged zag de wijziging in platform-arr.yaml niet")
	}
	must(t, os.WriteFile(arrYAML, orig, 0o644))
	n.set(map[string]*string{"active-cf-platform": nil})

	// Wat niet lukt of niet meer mag: de twee starten niet.
	for _, tc := range []struct {
		name   string
		state  map[string]*string
		koppel bool // arr-koppel gedraaid
		want   string
	}{
		{"koppelen lukt niet", map[string]*string{"cli-arr-koppel": nil}, true, "koppelen lukte niet"},
		{"app antwoordt niet", map[string]*string{"healthy": nil}, false, "de app antwoordt niet"},
		{"VIP weg terwijl de app start", map[string]*string{"health-drops-vip": on("")}, false, "deze node heeft het VIP niet meer"},
		{"VIP weg tijdens arr-koppel", map[string]*string{"koppel-drops-vip": on("")}, true, "deze node heeft het VIP niet meer"},
	} {
		n.set(up)
		n.set(tc.state)
		out, err := n.upArr()
		l := n.log()
		if err != nil || strings.Contains(l, arrUp) || strings.Contains(l, "app.cli arr-koppel") != tc.koppel ||
			!strings.Contains(out, tc.want) || !strings.Contains(out, "qBittorrent en Prowlarr starten niet") {
			t.Errorf("%s: %v\n%s\n%s", tc.name, err, out, l)
		}
		n.set(map[string]*string{"health-drops-vip": nil, "koppel-drops-vip": nil})
	}

	// De app stopt (of start niet) vóór ze antwoordt: arr_start houdt op
	// zodra up weg is, niet pas na een kwartier.
	n.set(up)
	n.set(map[string]*string{"app-crash": on(""), "app-up": nil})
	out, err = n.run("up")
	if err == nil || strings.Contains(n.log(), "arr-koppel") || !strings.Contains(out, "het platform stopt hier") ||
		strings.Contains(out, "antwoordt niet") {
		t.Errorf("app stopt meteen: %v\n%s\n%s", err, out, n.log())
	}
	n.set(map[string]*string{"app-crash": nil})

	// down terwijl arr-koppel loopt: daarna start er niets meer, ook al loopt
	// up nog en heeft de node het VIP nog.
	n.set(up)
	_ = os.Remove(filepath.Join(n.dir, "log"))
	n.set(map[string]*string{"app-blocks": on(""), "app-stop": nil, "app-up": nil, "koppel-blocks": on(""), "koppel-go": nil})
	s := n.start("up")
	n.waitFor("arr-koppel", func() bool { return strings.Contains(n.log(), "app.cli arr-koppel") })
	if out, err := n.cmd("down").CombinedOutput(); err != nil {
		t.Fatalf("down: %v\n%s", err, out)
	}
	n.set(map[string]*string{"koppel-go": on("")})
	n.waitFor("Mediabeheer:", func() bool { return strings.Contains(s.out.String(), "Mediabeheer:") })
	n.set(map[string]*string{"app-stop": on("")})
	if err := s.wait(t); err != nil || strings.Contains(n.log(), arrUp) || !strings.Contains(s.out.String(), "starten niet") {
		t.Errorf("down tijdens arr-koppel: %v\n%s\n%s", err, s.out.String(), n.log())
	}
	n.set(map[string]*string{"koppel-blocks": nil, "app-blocks": nil})

	// down terwijl qBittorrent en Prowlarr starten: down wacht tot dat klaar
	// is en stopt ze dan; arr_start ziet zelf ook dat down begon.
	n.set(up)
	_ = os.Remove(filepath.Join(n.dir, "log"))
	n.set(map[string]*string{"app-blocks": on(""), "app-stop": nil, "app-up": nil, "arrup-blocks": on(""), "arrup-go": nil, "arr-running": nil})
	s = n.start("up")
	n.waitFor("up -d", func() bool { return strings.Contains(n.log(), arrUp) })
	d := n.start("down")
	select {
	case <-d.done:
		t.Errorf("down wachtte niet tot qBittorrent en Prowlarr gestart waren: %v\n%s", d.err, d.out.String())
	case <-time.After(300 * time.Millisecond):
	}
	n.set(map[string]*string{"arr-running": on(""), "arrup-go": on("")})
	if err := d.wait(t); err != nil {
		t.Errorf("down: %v\n%s", err, d.out.String())
	}
	n.waitFor("Mediabeheer:", func() bool { return strings.Contains(s.out.String(), "Mediabeheer:") })
	n.set(map[string]*string{"app-stop": on("")})
	err = s.wait(t)
	l = n.log()
	if stop := strings.LastIndex(l, "docker stop qbit1\n"); err != nil || stop < strings.Index(l, arrUp) ||
		!strings.Contains(l, "docker stop prowl1\n") || !strings.Contains(s.out.String(), "qBittorrent en Prowlarr weer gestopt") {
		t.Errorf("down tijdens het starten: %v\n%s\n%s", err, s.out.String(), l)
	}
	n.set(map[string]*string{"arrup-blocks": nil, "app-blocks": nil, "arr-running": nil})

	// Een symlink als map van de downloads: niet starten.
	n.set(up)
	must(t, os.RemoveAll(torrents))
	must(t, os.Symlink(n.dir, torrents))
	if out, err := n.run("up"); err == nil || !strings.Contains(out, "is een symlink") || strings.Contains(n.log(), "compose") {
		t.Errorf("symlink: %v\n%s", err, out)
	}

	// down stopt ze, ook als ARR intussen uit staat.
	for _, node := range []*mpNode{n, off} {
		node.set(map[string]*string{"arr-running": on("")})
		if out, err := node.run("down"); err != nil {
			t.Fatalf("down: %v\n%s", err, out)
		}
		if l := node.log(); !strings.Contains(l, " stop\n") || !strings.Contains(l, "docker stop qbit1\n") || !strings.Contains(l, "docker stop prowl1\n") {
			t.Errorf("down: %s", l)
		}
	}
}

// TestMediaPlatformBlobSplit: aan zet PLATFORM_BLOB_SPLIT=true in platform.env,
// en PLATFORM_BLOB_DEFAULT_COPIES volgt de replicatie (001 is 2, 002 is 3).
func TestMediaPlatformBlobSplit(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"blob_split": true, "replication": "002"})
	files, _ := npmFiles(t, tpl, c)
	env := files["/etc/clusterforge/platform.env"]
	for _, w := range []string{"\nPLATFORM_BLOB_SPLIT=true\n", "\nPLATFORM_BLOB_DEFAULT_COPIES=3\n", "\nARR=uit\n"} {
		if !strings.Contains(env, w) {
			t.Errorf("platform.env mist %q:\n%s", w, env)
		}
	}
	if strings.Count(env, "PLATFORM_BLOB_DEFAULT_COPIES=") != 1 {
		t.Errorf("platform.env:\n%s", env)
	}
	// Fase 11 tot 0.8.2 negeert PLATFORM_BLOB_SPLIT niet: films en series gaan
	// naar blobs-media/, en die regel zet ClusterForge niet. Dat zegt de uitleg.
	if !strings.Contains(env, "fase 11 tot 0.8.2 kent alleen PLATFORM_BLOB_SPLIT") {
		t.Errorf("platform.env zegt niet wat fase 11 tot 0.8.2 doet:\n%s", env)
	}
	help := ""
	for _, p := range tpl.Params {
		if p.Name == "blob_split" {
			help = p.Help
		}
	}
	if !strings.Contains(help, "blobs-media/") || !strings.Contains(help, "zet ClusterForge niet") {
		t.Errorf("uitleg van blob_split zegt niet dat de regel voor blobs-media/ ontbreekt: %q", help)
	}
}

// TestMediaPlatformFingerprintCopies: een ander aantal kopieën van de
// standaard (platform.env) telt als een wijziging, zodat restart-if-changed
// het platform herstart.
func TestMediaPlatformFingerprintCopies(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	n.set(map[string]*string{"vip": on(""), "mounted": on(""), "active-cf-platform": on("")})
	if out, err := n.run("up"); err != nil {
		t.Fatalf("up: %v\n%s", err, out)
	}
	if out, err := n.run("unchanged"); err != nil {
		t.Fatalf("unchanged na up: %v %s", err, out)
	}
	envPath := filepath.Join(n.dir, "etc/platform.env")
	env, err := os.ReadFile(envPath)
	must(t, err)
	if !strings.Contains(string(env), "\nPLATFORM_BLOB_DEFAULT_COPIES=2\n") {
		t.Fatalf("platform.env:\n%s", env)
	}
	must(t, os.WriteFile(envPath, []byte(strings.Replace(string(env), "PLATFORM_BLOB_DEFAULT_COPIES=2", "PLATFORM_BLOB_DEFAULT_COPIES=3", 1)), 0o600))
	if _, err := n.run("unchanged"); err == nil {
		t.Error("unchanged na een ander aantal kopieën")
	}
}

// mpStatus is de stand die status --stil schreef, als id -> check.
func (n *mpNode) mpStatus() map[string]map[string]any {
	n.t.Helper()
	if out, err := n.run("status", "--stil"); err != nil {
		n.t.Fatalf("status: %v %s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(n.dir, "varlib/app-status/media-platform.json"))
	must(n.t, err)
	var st struct {
		Checks []map[string]any `json:"checks"`
	}
	if err := json.Unmarshal(b, &st); err != nil {
		n.t.Fatalf("status: %v\n%s", err, b)
	}
	checks := map[string]map[string]any{}
	for _, c := range st.Checks {
		checks[c["id"].(string)] = c
	}
	return checks
}

// TestMediaPlatformMapregels: met kopieën per bibliotheek aan zet
// platform-ctl.sh de regels voor /blobs-r1/ tot /blobs-r3/ in SeaweedFS
// (fs.configure, zonder lock: dat wacht op replicatie --nu), alleen wat
// ontbreekt of anders is, en laat het een regel voor /blobs-media/ staan. Uit doet het niets. up start ook als
// het niet lukt; status meldt het (amber) op de node met het VIP.
func TestMediaPlatformMapregels(t *testing.T) {
	good := "/blobs-r1/ r1 000\n/blobs-r2/ r2 001\n/blobs-r3/ r3 002\n"
	weedIn := func(n *mpNode) string {
		b, _ := os.ReadFile(filepath.Join(n.dir, "weed-in"))
		return string(b)
	}

	// Uit (standaard): geen weed shell, ook niet bij up en status.
	tpl, c := mpContext(t, map[string]any{"replication": "002"})
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	must(t, os.WriteFile(filepath.Join(n.dir, "data/.cf-platform-active"), []byte("x"), 0o644))
	n.set(map[string]*string{"vip": on(""), "mounted": on(""), "fs-conf": on("/blobs-media/ media 001\n")})
	if out, err := n.run("mapregels"); err != nil || !strings.Contains(out, "staan uit") {
		t.Errorf("mapregels uit: %v %s", err, out)
	}
	if out, err := n.run("mapregels", "--check"); err != nil {
		t.Errorf("--check uit: %v %s", err, out)
	}
	if out, err := n.run("up"); err != nil {
		t.Fatalf("up uit: %v %s", err, out)
	}
	if _, ok := n.mpStatus()["mapregels"]; ok {
		t.Error("status met de regels per map terwijl het uit staat")
	}
	if strings.Contains(n.log(), "weed shell") || weedIn(n) != "" {
		t.Errorf("weed shell terwijl het uit staat: %s %s", n.log(), weedIn(n))
	}

	// Aan: r1 ontbreekt, r2 staat op een andere replicatie, r3 klopt al.
	tpl, c = mpContext(t, map[string]any{"replication": "002", "blob_split": true})
	files, _ = npmFiles(t, tpl, c)
	n = newMPNode(t, files)
	must(t, os.WriteFile(filepath.Join(n.dir, "data/.cf-platform-active"), []byte("x"), 0o644))
	fsConf := filepath.Join(n.dir, "fs-conf")
	n.set(map[string]*string{"vip": on(""), "mounted": on(""),
		"fs-conf": on("/blobs-media/ media 001\n/blobs-r2/ r2 002\n/blobs-r3/ r3 002\n")})
	if _, err := n.run("mapregels", "--check"); err == nil {
		t.Error("--check: r1 ontbreekt en r2 is anders")
	}
	st := n.mpStatus()["mapregels"]
	if st == nil || st["ok"] != false || st["severity"] != "amber" ||
		!strings.Contains(st["detail"].(string), "/blobs-r1/, /blobs-r2/; platform-ctl.sh mapregels") {
		t.Errorf("status: %v", st)
	}
	if strings.Contains(weedIn(n), "lock") || strings.Contains(weedIn(n), "-apply") {
		t.Errorf("--check en status schreven: %s", weedIn(n))
	}
	n.set(map[string]*string{"weed-in": nil})
	out, err := n.run("mapregels")
	if err != nil || !strings.Contains(out, "Regels per map zetten: /blobs-r1/ (collectie r1, replicatie 000), /blobs-r2/ (collectie r2, replicatie 001)") ||
		!strings.Contains(out, "staan goed") {
		t.Fatalf("mapregels: %v\n%s", err, out)
	}
	if want := "fs.configure\nfs.configure -locationPrefix=/blobs-r1/ -collection=r1 -replication=000 -apply\n" +
		"fs.configure -locationPrefix=/blobs-r2/ -collection=r2 -replication=001 -apply\nfs.configure\n"; weedIn(n) != want {
		t.Errorf("weed shell:\n%s", weedIn(n))
	}
	if !strings.Contains(n.log(), "weed shell -master=127.0.0.1:9333") {
		t.Errorf("weed: %s", n.log())
	}
	conf, _ := os.ReadFile(fsConf)
	for _, w := range []string{"/blobs-media/ media 001\n", "/blobs-r1/ r1 000\n", "/blobs-r2/ r2 001\n", "/blobs-r3/ r3 002\n"} {
		if !strings.Contains(string(conf), w) {
			t.Errorf("fs-conf mist %q:\n%s", w, conf)
		}
	}
	// Alles goed: niets meer te schrijven.
	n.set(map[string]*string{"weed-in": nil})
	if out, err := n.run("mapregels", "--check"); err != nil {
		t.Errorf("--check na mapregels: %v %s", err, out)
	}
	if out, err := n.run("mapregels"); err != nil || !strings.Contains(out, "staan goed") {
		t.Errorf("mapregels opnieuw: %v %s", err, out)
	}
	if weedIn(n) != "fs.configure\nfs.configure\n" {
		t.Errorf("weed shell schreef opnieuw:\n%s", weedIn(n))
	}
	if st := n.mpStatus()["mapregels"]; st == nil || st["ok"] != true ||
		st["detail"] != "/blobs-r1/, /blobs-r2/ en /blobs-r3/ staan goed" {
		t.Errorf("status: %v", st)
	}

	// replicatie --nu heeft het slot van weed shell (uren): mapregels wacht
	// er niet op, fs.configure vraagt er niet om.
	n.set(map[string]*string{"fs-conf": on("/blobs-r3/ r3 002\n"), "weed-locked": on(""), "weed-in": nil})
	if out, err := n.run("mapregels"); err != nil || !strings.Contains(out, "staan goed") {
		t.Errorf("mapregels terwijl een ander het slot heeft: %v\n%s", err, out)
	}
	if conf, _ := os.ReadFile(fsConf); string(conf) != "/blobs-r3/ r3 002\n/blobs-r1/ r1 000\n/blobs-r2/ r2 001\n" {
		t.Errorf("fs-conf met het slot bij een ander:\n%s", conf)
	}
	n.set(map[string]*string{"weed-locked": nil})

	// up zet ze vóór het platform start.
	n.set(map[string]*string{"fs-conf": on(""), "weed-in": nil})
	out, err = n.run("up")
	if err != nil || !strings.Contains(out, "Regels per map zetten") {
		t.Fatalf("up: %v\n%s", err, out)
	}
	if conf, _ := os.ReadFile(fsConf); string(conf) != good {
		t.Errorf("fs-conf na up:\n%s", conf)
	}
	if l := n.log(); !strings.Contains(l, " up --no-build --remove-orphans\n") || strings.Index(l, "weed shell") > strings.Index(l, "docker compose") {
		t.Errorf("up: %s", l)
	}

	// -apply schrijft niets: mapregels zegt het, up start toch.
	n.set(map[string]*string{"fs-conf": on(""), "weed-noapply": on("")})
	if out, err := n.run("mapregels"); err == nil || !strings.Contains(out, "staan nog niet goed: /blobs-r1/, /blobs-r2/, /blobs-r3/") {
		t.Errorf("mapregels zonder apply: %v\n%s", err, out)
	}
	n.set(map[string]*string{"weed-noapply": nil})

	// weed shell faalt (geen master of filer): een waarschuwing, en up start toch.
	n.set(map[string]*string{"weed-fails": on("")})
	if out, err := n.run("mapregels"); err == nil || !strings.Contains(out, "Let op: kon de regels per map van SeaweedFS niet lezen") {
		t.Errorf("mapregels zonder weed: %v\n%s", err, out)
	}
	if _, err := n.run("mapregels", "--check"); err == nil {
		t.Error("--check zonder weed")
	}
	out, err = n.run("up")
	// Zonder regels start het platform, maar zonder te verhuizen
	if err != nil || !strings.Contains(out, "Let op: de regels per map van SeaweedFS staan niet goed; het platform start toch, maar verhuist niets") ||
		!strings.Contains(n.log(), " up --no-build --remove-orphans [PLATFORM_BLOB_SPLIT=false]\n") {
		t.Errorf("up zonder weed: %v\n%s\n%s", err, out, n.log())
	}
	if st := n.mpStatus()["mapregels"]; st == nil || st["ok"] != false || st["severity"] != "amber" ||
		!strings.Contains(st["detail"].(string), "niet te lezen") {
		t.Errorf("status zonder weed: %v", st)
	}
	// Een node zonder het VIP meldt het niet (de regels gelden voor het cluster).
	n.set(map[string]*string{"vip": nil})
	if _, ok := n.mpStatus()["mapregels"]; ok {
		t.Error("status op een node zonder VIP met de regels per map")
	}
}

// vol is een volume in /vol/status zoals een oudere SeaweedFS het schrijft
// (Id eerst); een nieuwere zet Collection eerst (hier een map).
type vol struct {
	Id               int
	Size             int
	ReplicaPlacement map[string]int
	Ttl              map[string]int
	Collection       string
}

func volStatus(t *testing.T, pretty bool, nodes map[string][]any) string {
	t.Helper()
	v := map[string]any{"Version": "30GB 3.97", "Volumes": map[string]any{"Free": 10, "Max": 30,
		"DataCenters": map[string]any{"dc1": map[string]any{"rack1": nodes}}}}
	var b []byte
	var err error
	if pretty {
		b, err = json.MarshalIndent(v, "", "  ")
	} else {
		b, err = json.Marshal(v)
	}
	must(t, err)
	return string(b)
}

// TestMediaPlatformReplicatie: de replicatie van ClusterForge geldt alleen
// voor de volumes zonder collectie; de collecties van de kopieën per
// bibliotheek (r1, r2) en de oude collectie media van fase 11 blijven zoals
// ze zijn, en de controle wordt er niet rood van.
func TestMediaPlatformReplicatie(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"replication": "002"})
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	media := func(id int) map[string]any {
		return map[string]any{"Id": id, "Collection": "media", "ReplicaPlacement": map[string]int{"node": 1}, "Ttl": nil, "DiskId": 0}
	}
	plain := func(id, copies int) map[string]any {
		return map[string]any{"Id": id, "Collection": "", "ReplicaPlacement": map[string]int{"node": copies}, "Ttl": map[string]int{"Count": 0}, "DiskId": 0}
	}
	nodes := func(two int) map[string][]any {
		return map[string][]any{
			"192.168.10.146:8081": {vol{Id: 1, ReplicaPlacement: map[string]int{"node": 2}, Ttl: map[string]int{"Count": 0, "Unit": 0}},
				vol{Id: 2, ReplicaPlacement: map[string]int{"node": two}}, vol{Id: 3, ReplicaPlacement: map[string]int{"node": 1}, Collection: "media"},
				vol{Id: 6, ReplicaPlacement: map[string]int{"node": 1}, Collection: "r2"}, vol{Id: 7, ReplicaPlacement: map[string]int{}, Collection: "r1"}},
			"192.168.10.147:8081": {media(3), plain(1, 2), plain(5, two), media(4)},
			"192.168.10.148:8081": {plain(1, 2), media(4), plain(5, two)},
		}
	}
	for _, pretty := range []bool{false, true} {
		n.set(map[string]*string{"leader": on(""), "vol-status": on(volStatus(t, pretty, nodes(1))), "weed-in": nil})
		if _, err := n.run("replicatie", "--check"); err == nil {
			t.Errorf("--check (pretty %v): volumes 2 en 5 staan op 001", pretty)
		}
		out, err := n.run("replicatie", "--nu")
		if err != nil || !strings.Contains(out, "2 volumes naar replicatie 002") {
			t.Fatalf("replicatie --nu: %v\n%s", err, out)
		}
		in, _ := os.ReadFile(filepath.Join(n.dir, "weed-in"))
		if want := "lock\nvolume.configure.replication -volumeId 2 -replication 002\n" +
			"volume.configure.replication -volumeId 5 -replication 002\nvolume.fix.replication -force -doDelete=false\nunlock\n"; string(in) != want {
			t.Errorf("weed shell (pretty %v):\n%s", pretty, in)
		}
		if !strings.Contains(n.log(), "weed shell -master=127.0.0.1:9333") {
			t.Errorf("weed: %s", n.log())
		}
		// Volumes 2 en 5 omgezet: in orde, ook al staat media op 001.
		n.set(map[string]*string{"vol-status": on(volStatus(t, pretty, nodes(2)))})
		if out, err := n.run("replicatie", "--check"); err != nil {
			t.Errorf("--check na de omzetting (pretty %v): %v %s", pretty, err, out)
		}
		if out, err := n.run("replicatie"); err != nil || !strings.Contains(out, "Alle volumes staan al op 002") {
			t.Errorf("replicatie: %v %s", err, out)
		}
	}
	// Leider volgens het adres, zonder IsLeader (en met de gRPC-poort):
	// deze node (192.168.10.147) controleert wel.
	n.set(map[string]*string{"leader": on(`{"Leader": "192.168.10.147:9333.19333", "Peers": []}`), "vol-status": on(volStatus(t, false, nodes(1)))})
	if out, err := n.run("replicatie", "--check"); err == nil {
		t.Errorf("--check als leider volgens het adres: volumes 2 en 5 staan op 001\n%s", out)
	}
	// Een andere node is de leider: niets te doen, maar wel gezegd.
	n.set(map[string]*string{"leader": nil, "follower": on("")})
	if out, err := n.run("replicatie", "--check"); err != nil || !strings.Contains(out, "192.168.10.148:9333 is het") {
		t.Errorf("--check als volger: %v %s", err, out)
	}
	// Geen leider bij de masters: geen stille 0 meer.
	n.set(map[string]*string{"follower": nil})
	if out, err := n.run("replicatie", "--check"); err == nil || !strings.Contains(out, "geen leider") {
		t.Errorf("--check zonder leider: %v %s", err, out)
	}
	// Zelf faalt het niet (een eerste uitrol heeft nog geen leider), maar
	// het zegt het wel.
	if out, err := n.run("replicatie"); err != nil || !strings.Contains(out, "geen leider") {
		t.Errorf("replicatie zonder leider: %v %s", err, out)
	}
	// Op de achtergrond, in een eigen unit.
	n.set(map[string]*string{"leader": on("")})
	if out, err := n.run("replicatie"); err != nil || !strings.Contains(n.log(), "systemd-run --unit cf-platform-replicatie") {
		t.Errorf("replicatie: %v %s\n%s", err, out, n.log())
	}
}

func sha256hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// TestMediaPlatformCheckFuse: check (keepalived) blijft nooit hangen op een
// vastgelopen mount, leest de markering van de overstap lokaal, en herstart
// het platform na een nieuwe weed mount (fixlijst 26-11, punt 10 en 5).
func TestMediaPlatformCheckFuse(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	var ee *exec.ExitError
	local := filepath.Join(n.dir, "cfp/actief")
	shared := filepath.Join(n.dir, "data/.cf-platform-active")

	// Vóór de overstap: VIP mag, niets starten.
	n.set(map[string]*string{"active-cf-platform-mount": on(""), "mounted": on(""), "vip": on("")})
	if out, err := n.run("check"); err != nil || strings.Contains(n.log(), "start") {
		t.Fatalf("check voor de overstap: %v %s\n%s", err, out, n.log())
	}
	// Na de overstap: lokale kopie, en de VIP-node start het platform.
	must(t, os.WriteFile(shared, []byte("2026-11-26T10:00:00+01:00\n"), 0o644))
	if out, err := n.run("check"); err != nil || !strings.Contains(n.log(), "systemctl start --no-block cf-platform\n") {
		t.Fatalf("check na de overstap: %v %s\n%s", err, out, n.log())
	}
	if b, err := os.ReadFile(local); err != nil || !strings.Contains(string(b), "2026-11-26") {
		t.Fatalf("geen lokale markering: %v %q", err, b)
	}
	// De gedeelde markering weg (terug naar de single): niet starten, lokale weg.
	must(t, os.Remove(shared))
	if out, err := n.run("check"); err != nil || strings.Contains(n.log(), "start") {
		t.Fatalf("check zonder gedeelde markering: %v %s\n%s", err, out, n.log())
	}
	if _, err := os.Stat(local); err == nil {
		t.Error("de lokale markering bleef staan")
	}
	must(t, os.WriteFile(shared, []byte("x\n"), 0o644))

	// Een vastgelopen mount: check stopt binnen de 10 s met 1.
	n.set(map[string]*string{"mount-hangs": on("")})
	begin := time.Now()
	if _, err := n.run("check"); !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Errorf("check met een vastgelopen mount: %v", err)
	}
	if d := time.Since(begin); d > 10*time.Second {
		t.Errorf("check wachtte %s op de mount", d)
	}
	n.set(map[string]*string{"mount-hangs": nil})

	// weed mount startte opnieuw terwijl het platform draaide: herstarten.
	n.set(map[string]*string{"active-cf-platform": on(""), "mount-start": on("900\n"), "platform-start": on("500\n")})
	if out, err := n.run("check"); err != nil || !strings.Contains(n.log(), "systemctl restart --no-block cf-platform\n") {
		t.Fatalf("check na een nieuwe mount: %v %s\n%s", err, out, n.log())
	}
	n.set(map[string]*string{"mount-start": on("400\n")})
	if out, err := n.run("check"); err != nil || strings.Contains(n.log(), "restart") {
		t.Fatalf("check met een oudere mount: %v %s\n%s", err, out, n.log())
	}

	// Een back-up van deze CT: check faalt (VIP afgeven).
	n.set(map[string]*string{"run-backup.pauze": on("")})
	if _, err := n.run("check"); !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Errorf("check tijdens een back-up: %v", err)
	}
}

// TestMediaPlatformGeo: up wacht niet op de sha256 van de plaatsnamen op de
// mount (30-11: een vast volume van SeaweedFS liet sha256sum daar voor altijd
// hangen en het platform startte niet). Up kijkt alleen de grootte na, met
// een grens; de sha256 loopt op de achtergrond, ook met een grens, en status
// toont wat die gaf.
func TestMediaPlatformGeo(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	data := []byte("plaatsnamen\n")
	sum := sha256.Sum256(data)
	n.set(map[string]*string{
		"vip": on(""), "mounted": on(""),
		"src/api/app/geo/load.py": on(""),
		"src/infra/single/install.sh": on(fmt.Sprintf("geo_bronnen() {\n  cat <<'BRONNEN'\ncities.tar.gz %d %s https://voorbeeld.invalid/cities.tar.gz\nBRONNEN\n}\n",
			len(data), hex.EncodeToString(sum[:]))),
	})
	geoFile := filepath.Join(n.dir, "data/geo/cities.tar.gz")
	stand := filepath.Join(n.dir, "cfp/geo-stand")
	up := func(want string) string {
		t.Helper()
		_ = os.Remove(filepath.Join(n.dir, "log"))
		_ = os.Remove(stand)
		cmd := n.cmd("up")
		cmd.Env = append(cmd.Env, "GEO_SNEL=1", "GEO_ACHTERGROND=1")
		begin := time.Now()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("up: %v\n%s", err, out)
		}
		if d := time.Since(begin); d > 15*time.Second {
			t.Errorf("up wachtte %s op de plaatsnamen", d)
		}
		if l := n.log(); !strings.Contains(l, " up --no-build --remove-orphans\n") {
			t.Errorf("het platform startte niet: %s", l)
		}
		n.waitFor("geo-stand "+want, func() bool {
			b, _ := os.ReadFile(stand)
			return strings.HasPrefix(string(b), want+" ")
		})
		return string(out)
	}
	status := func() map[string]any {
		t.Helper()
		cmd := n.cmd("status", "--stil")
		cmd.Env = append(cmd.Env, "GEO_SNEL=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("status: %v\n%s", err, out)
		}
		var st struct{ Checks []map[string]any }
		b, err := os.ReadFile(filepath.Join(n.dir, "varlib/app-status/media-platform.json"))
		must(t, err)
		must(t, json.Unmarshal(b, &st))
		for _, ch := range st.Checks {
			if ch["id"] == "geo" {
				return ch
			}
		}
		return nil
	}
	n.set(map[string]*string{"active-cf-platform": on(""), "app-up": on(""), "healthy": on(""), "cfp/actief": on("x\n")})

	// In orde: klaar.
	must(t, os.MkdirAll(filepath.Dir(geoFile), 0o750))
	must(t, os.WriteFile(geoFile, data, 0o640))
	up("klaar")
	if ch := status(); ch == nil || ch["ok"] != true || ch["detail"] != "klaar" {
		t.Errorf("status na een goede controle: %v", ch)
	}

	// sha256sum hangt (een vast volume): up start toch, de controle stopt.
	n.set(map[string]*string{"geo-sha-hangs": on("")})
	up("vast")
	if ch := status(); ch == nil || ch["ok"] != false || !strings.Contains(ch["detail"].(string), "liep vast") {
		t.Errorf("status na een vastgelopen controle: %v", ch)
	}
	n.set(map[string]*string{"geo-sha-hangs": nil})

	// Ook de grootte niet te lezen (de mount hangt): up meldt het en start.
	n.set(map[string]*string{"geo-stat-hangs": on("")})
	if out := up("vast"); !strings.Contains(out, "niet te lezen binnen 1 s") {
		t.Errorf("up meldde de vastgelopen mount niet:\n%s", out)
	}
	if ch := status(); ch == nil || ch["ok"] != false || !strings.Contains(ch["detail"].(string), "niet te lezen binnen 1 s") {
		t.Errorf("status met een vastgelopen mount: %v", ch)
	}
	n.set(map[string]*string{"geo-stat-hangs": nil})

	// Ontbreken ze (de eerste start): eerst ophalen; lukt dat niet, toch starten.
	must(t, os.Remove(geoFile))
	if out := up("fout"); !strings.Contains(out, "kon cities.tar.gz niet ophalen") {
		t.Errorf("up haalde de plaatsnamen niet op:\n%s", out)
	}
	if ch := status(); ch == nil || ch["ok"] != false || !strings.Contains(ch["detail"].(string), "ontbreken") {
		t.Errorf("status zonder plaatsnamen: %v", ch)
	}
}

// TestMediaPlatformBackupPauze: de mount los voor vzdump, één node tegelijk,
// en daarna terug (fixlijst 26-11, punt 3).
func TestMediaPlatformBackupPauze(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	slot := filepath.Join(n.dir, "data/.cf-backup-pauze")
	pauze := filepath.Join(n.dir, "run-backup.pauze")

	// Een andere node staat los (net begonnen): niet wachten (0 s), niets doen.
	n.set(map[string]*string{"mounted": on(""), "data/.cf-backup-pauze/van": on(fmt.Sprintf("media-03 %d\n", time.Now().Unix()))})
	out, err := n.run("backup-pauze", "0")
	if err == nil || !strings.Contains(out, "media-03") || strings.Contains(n.log(), "stop") {
		t.Fatalf("backup-pauze met een andere node los: %v\n%s\n%s", err, out, n.log())
	}
	if _, err := os.Stat(pauze); err == nil {
		t.Fatal("pauze gezet terwijl een andere node los stond")
	}
	// Het slot is ouder dan 6 uur: overnemen.
	n.set(map[string]*string{"data/.cf-backup-pauze/van": on(fmt.Sprintf("media-03 %d\n", time.Now().Unix()-7*3600))})
	if out, err := n.run("backup-pauze", "0"); err != nil {
		t.Fatalf("backup-pauze: %v\n%s\n%s", err, out, n.log())
	}
	l := n.log()
	if !strings.Contains(l, "systemctl stop cf-platform\n") || !strings.Contains(l, "systemctl stop cf-platform-mount\n") ||
		!strings.Contains(l, "systemd-run --unit=cf-platform-backup-hervat --on-active=6h") {
		t.Errorf("backup-pauze: %s", l)
	}
	if _, err := os.Stat(pauze); err != nil {
		t.Error("geen pauze")
	}
	if b, _ := os.ReadFile(filepath.Join(slot, "van")); !strings.HasPrefix(string(b), "media-02 ") {
		t.Errorf("slot: %q", b)
	}
	// Terug: de mount start, het slot gaat weg.
	if out, err := n.run("backup-hervat"); err != nil || !strings.Contains(n.log(), "systemctl start --no-block cf-platform-mount\n") {
		t.Fatalf("backup-hervat: %v\n%s\n%s", err, out, n.log())
	}
	if _, err := os.Stat(pauze); err == nil {
		t.Error("pauze bleef staan")
	}
	if _, err := os.Stat(slot); err == nil {
		t.Error("slot bleef staan")
	}
}

// TestMediaPlatformMappen: /data/arr van uid 10001, ook als hij er als root
// stond (fixlijst 26-11, punt 6).
func TestMediaPlatformMappen(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"arr": true})
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	n.set(map[string]*string{"mounted": on(""), "src/infra/single/compose.arr.yaml": on("")})
	if out, err := n.run("mappen"); err != nil {
		t.Fatalf("mappen: %v\n%s", err, out)
	}
	l := n.log()
	for _, d := range []string{"arr", "arr/qbittorrent", "arr/prowlarr"} {
		p := filepath.Join(n.dir, "data", d)
		if !strings.Contains(l, "setpriv --reuid=10001 --regid=10001 --clear-groups mkdir -p "+p+"\n") ||
			!strings.Contains(l, "chown -h 10001:10001 "+p+"\n") {
			t.Errorf("%s: %s", d, l)
		}
	}
	// Al van 10001: niets te doen.
	n.set(map[string]*string{"uid": on("10001")})
	if out, err := n.run("mappen"); err != nil || strings.Contains(n.log(), "chown -h") || strings.Contains(n.log(), "clear-groups mkdir") {
		t.Errorf("mappen opnieuw: %v %s\n%s", err, out, n.log())
	}
}

// TestMediaPlatformLidarrYoutube: Lidarr en de YouTube-module komen alleen
// mee als de versie ze heeft (PR #11 van het platform, fixlijst 26-11).
func TestMediaPlatformLidarrYoutube(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"arr": true})
	files, _ := npmFiles(t, tpl, c)
	if !strings.Contains(files["/etc/clusterforge/platform.env"], "\nYOUTUBE=aan\nYOUTUBE_KEY="+sha256hex("youtube mediasleutel1")+"\n") {
		t.Errorf("platform.env: %s", files["/etc/clusterforge/platform.env"])
	}
	if !strings.Contains(files["/etc/clusterforge/platform-lidarr.yaml"], "lidarr:\n    restart: \"no\"\n    volumes:\n      - /var/lib/cf-platform/arr/lidarr:/config\n      - /var/lib/cf-platform/torrents:/downloads\n      - /var/lib/cf-platform/lidarr-muziek:/music\n") ||
		!strings.Contains(files["/etc/clusterforge/platform-lidarr.yaml"], "  platform:\n    volumes:\n      - /var/lib/cf-platform/lidarr-muziek:/data/import/lidarr\n") ||
		!strings.Contains(files["/etc/clusterforge/platform-youtube.yaml"], "youtube:\n    image: cf-platform:local\n    restart: \"no\"\n") {
		t.Errorf("lidarr/youtube:\n%s\n%s", files["/etc/clusterforge/platform-lidarr.yaml"], files["/etc/clusterforge/platform-youtube.yaml"])
	}
	n := newMPNode(t, files)
	// Een versie zonder Lidarr en zonder YouTube: zoals voorheen.
	n.set(map[string]*string{"src/infra/single/compose.arr.yaml": on("services:\n  qbittorrent:\n    image: q\n")})
	if out, err := n.run("compose", "config"); err != nil {
		t.Fatalf("compose: %v %s", err, out)
	}
	if got := n.composeFiles(); strings.Contains(got, "lidarr") || strings.Contains(got, "youtube") {
		t.Errorf("zonder Lidarr en YouTube: %s", got)
	}
	// Met beide.
	n.set(map[string]*string{"src/infra/single/compose.arr.yaml": on("services:\n  qbittorrent:\n    image: q\n  lidarr:\n    image: l\n"),
		"src/infra/single/compose.youtube.yaml": on("services: {}\n")})
	if out, err := n.run("compose", "config"); err != nil {
		t.Fatalf("compose: %v %s", err, out)
	}
	if got := n.composeFiles(); !strings.Contains(got, "compose.arr.yaml platform-arr.yaml platform-lidarr.yaml compose.youtube.yaml platform-youtube.yaml") {
		t.Errorf("met Lidarr en YouTube: %s", got)
	}
	n.set(map[string]*string{"mounted": on("")})
	if out, err := n.run("mappen"); err != nil {
		t.Fatalf("mappen: %v %s", err, out)
	}
	for _, d := range []string{"arr/lidarr", "import/lidarr", "import/youtube"} {
		if _, err := os.Stat(filepath.Join(n.dir, "data", d)); err != nil {
			t.Errorf("geen %s", d)
		}
	}
}

// TestMediaPlatformWaakhond: check geeft het VIP af als de app hangt (maar
// niet tijdens een start, en niet als de database weg is), en herstart weed
// mount netjes als hij te veel geheugen gebruikt (storing 27-11).
func TestMediaPlatformWaakhond(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	var ee *exec.ExitError
	gezond := filepath.Join(n.dir, "run-gezond")
	n.set(map[string]*string{
		"active-cf-platform-mount": on(""), "mounted": on(""), "vip": on(""), "active-cf-platform": on(""),
		"data/.cf-platform-active": on("x\n"), "platform-start": on("500\n"), "mount-start": on("400\n"),
	})
	lees := func() string { b, _ := os.ReadFile(gezond); return strings.TrimSpace(string(b)) }

	// Nog nooit gezond sinds de start (migraties): geen fout, geen klok.
	if out, err := n.run("check"); err != nil || lees() != "" {
		t.Fatalf("check tijdens de start: %v %s %q", err, out, lees())
	}
	// Gezond.
	n.set(map[string]*string{"healthy": on(""), "app-up": on("")})
	if out, err := n.run("check"); err != nil || lees() != "500 ok" {
		t.Fatalf("check gezond: %v %s %q", err, out, lees())
	}
	// Eerste fout: de klok start, het VIP blijft.
	n.set(map[string]*string{"healthy": nil})
	if out, err := n.run("check"); err != nil || !strings.HasPrefix(lees(), "500 fout ") {
		t.Fatalf("check eerste fout: %v %s %q", err, out, lees())
	}
	// Al 2 min geen antwoord (storing 6/12): eerst hier herstarten, met een
	// kortere wachttijd daarna; pas na 2 pogingen het VIP afgeven.
	oud := fmt.Sprintf("500 fout %d\n", time.Now().Unix()-120)
	n.set(map[string]*string{"run-gezond": on(oud)})
	if out, err := n.run("check"); err != nil || !strings.Contains(out, "/health/ready") || !strings.Contains(out, "poging 1 van 2") ||
		!strings.Contains(n.log(), "systemctl restart --no-block cf-platform\n") {
		t.Fatalf("check met een hangende app: %v %s\n%s", err, out, n.log())
	}
	if _, err := os.Stat(filepath.Join(n.dir, "run-waakhond-herstart")); err != nil {
		t.Fatal("geen markering van de herstart door de waakhond")
	}
	// Na de herstart 4 min nog niet gezond: poging 2 (niet de 15 min van een nieuwe versie).
	n.set(map[string]*string{"run-start": on(fmt.Sprintf("%d\n", time.Now().Unix()-240)), "platform-start": on("510\n")})
	if out, err := n.run("check"); err != nil || !strings.Contains(out, "poging 2 van 2") {
		t.Fatalf("check na een herstart door de waakhond: %v %s\n%s", err, out, n.log())
	}
	n.set(map[string]*string{"run-start": on(fmt.Sprintf("%d\n", time.Now().Unix()-240)), "platform-start": on("520\n")})
	if out, err := n.run("check"); !errors.As(err, &ee) || ee.ExitCode() != 1 || !strings.Contains(out, "VIP afgeven") {
		t.Fatalf("check na 2 pogingen: %v %s", err, out)
	}
	n.set(map[string]*string{"run-startpogingen": nil, "run-waakhond-herstart": nil, "platform-start": on("500\n")})
	// De database is weg: verhuizen helpt niet, de klok start opnieuw.
	n.set(map[string]*string{"run-gezond": on(oud), "db-weg": on("")})
	if out, err := n.run("check"); err != nil || lees() == strings.TrimSpace(oud) {
		t.Fatalf("check zonder database: %v %s %q", err, out, lees())
	}
	n.set(map[string]*string{"db-weg": nil})
	// Een nieuwe start van het platform: de oude fout telt niet.
	n.set(map[string]*string{"run-gezond": on(oud), "platform-start": on("600\n")})
	if out, err := n.run("check"); err != nil {
		t.Fatalf("check na een nieuwe start: %v %s", err, out)
	}

	// De status toont de waakhond die telt,.
	n.set(map[string]*string{"healthy": nil, "run-gezond": on(fmt.Sprintf("600 fout %d\n", time.Now().Unix()-30))})
	if out, _ := n.run("status"); !strings.Contains(out, "/health/ready faalt al 3") {
		t.Errorf("status met een falende app:\n%s", out)
	}
	// Geheugen van de mount: veel cache is goed, veel anon niet.
	cg := "cg/system.slice/cf-platform-mount.service/"
	n.set(map[string]*string{
		"mount-cg":         on("/system.slice/cf-platform-mount.service\n"),
		cg + "memory.stat": on("anon 104857600\nfile 5000000000\n"), cg + "memory.swap.current": on("0\n"),
	})
	if out, err := n.run("check"); err != nil || strings.Contains(n.log(), "verfris") {
		t.Fatalf("check met veel cache: %v %s\n%s", err, out, n.log())
	}
	n.set(map[string]*string{cg + "memory.stat": on("anon 1073741824\nfile 0\n"), cg + "memory.swap.current": on("1073741824\n")})
	if out, err := n.run("check"); err != nil || !strings.Contains(n.log(), "systemd-run --no-block --unit=cf-platform-verfris") {
		t.Fatalf("check met te veel anon en swap: %v %s\n%s", err, out, n.log())
	}
	// Hoogstens eens per 30 min.
	if out, _ := n.run("status"); !strings.Contains(out, "Laatste verfris van de mount") {
		t.Errorf("status na een verfris:\n%s", out)
	}
	if out, err := n.run("check"); err != nil || strings.Contains(n.log(), "verfris") {
		t.Fatalf("tweede verfris binnen 30 min: %v %s\n%s", err, out, n.log())
	}
	// Tijdens de verfris: check doet niets (VIP blijft).
	n.set(map[string]*string{"active-cf-platform-verfris": on(""), "mounted": nil})
	if out, err := n.run("check"); err != nil || n.log() != "" {
		t.Fatalf("check tijdens een verfris: %v %s\n%s", err, out, n.log())
	}
	n.set(map[string]*string{"active-cf-platform-verfris": nil, "mounted": on("")})

	// verfris zelf: platform stoppen, mount herstarten, platform starten.
	out, err := n.run("verfris")
	l := n.log()
	if err != nil || !strings.Contains(l, "systemctl stop cf-platform\nsystemctl restart cf-platform-mount\nsystemctl start --no-block cf-platform\n") {
		t.Fatalf("verfris: %v %s\n%s", err, out, l)
	}
	// Zonder het platform hier: alleen de mount.
	n.set(map[string]*string{"active-cf-platform": nil})
	if out, err := n.run("verfris"); err != nil || n.log() != "systemctl restart cf-platform-mount\n" {
		t.Fatalf("verfris zonder platform: %v %s\n%s", err, out, n.log())
	}

	// De status meldt een ontbrekende geheugengrens.
	n.set(map[string]*string{cg + "memory.max": on("max\n")})
	if out, _ := n.run("status"); !strings.Contains(out, "MemoryMax werkt niet") {
		t.Errorf("status zonder geheugengrens:\n%s", out)
	}
}

// TestMediaPlatformMountDebug: pprof van weed mount alleen met de
// firewallregel, en geheugen toont dan wat de heap vasthoudt.
func TestMediaPlatformMountDebug(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	n.set(map[string]*string{"mounted": on(""), "mount-pid": on("1\n")})

	// Zonder firewallregel: niet aanzetten.
	n.set(map[string]*string{"nft-fails": on("")})
	if out, err := n.run("mount-debug", "aan"); err == nil || !strings.Contains(out, "nftables") {
		t.Fatalf("mount-debug zonder nft: %v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(n.dir, "cfp/mount-debug")); err == nil {
		t.Fatal("mount-debug aan zonder firewallregel")
	}
	n.set(map[string]*string{"nft-fails": nil})
	out, err := n.run("mount-debug", "aan")
	if err != nil || !strings.Contains(n.log(), "nft -f -") || !strings.Contains(n.log(), "systemctl restart cf-platform-mount") {
		t.Fatalf("mount-debug aan: %v %s\n%s", err, out, n.log())
	}

	// geheugen: per functie van weed, het grootste eerst.
	heap := "heap profile: 3: 300 [9: 900] @ heap/1048576\n" +
		"1: 209715200 [1: 209715200] @ 0x1 0x2\n" +
		"#\t0x1\truntime.malg+0x1\t/go/proc.go:1\n" +
		"#\t0x2\tgithub.com/seaweedfs/seaweedfs/weed/mount.(*InodeToPath).Lookup+0x2\t/w/inode.go:2\n\n" +
		"1: 1048576 [1: 1048576] @ 0x3\n" +
		"#\t0x3\tgithub.com/seaweedfs/seaweedfs/weed/filer.NewReader+0x3\t/w/reader.go:3\n\n" +
		"# runtime.MemStats\n# Alloc = 1\n"
	n.set(map[string]*string{"pprof-up": on(""), "pprof-heap": on(heap)})
	out, err = n.run("geheugen")
	if err != nil || !strings.Contains(out, "goroutines: 4321") {
		t.Fatalf("geheugen: %v\n%s", err, out)
	}
	i, j := strings.Index(out, "(*InodeToPath).Lookup"), strings.Index(out, "filer.NewReader")
	if i < 0 || j < 0 || i > j || !strings.Contains(out, "200M") {
		t.Errorf("heap per functie:\n%s", out)
	}
	if m, _ := filepath.Glob(filepath.Join(n.dir, "heaplog/heap-*.txt")); len(m) != 1 {
		t.Errorf("profielen: %v", m)
	}

	// Zolang het aanstaat, meldt de status het.
	if out, _ := n.run("status"); !strings.Contains(out, "Diagnose van de mount (pprof)") {
		t.Errorf("status met mount-debug aan:\n%s", out)
	}
	// Uit: firewallregel weg, mount herstart, en geheugen haalt geen heap meer.
	if out, err := n.run("mount-debug", "uit"); err != nil || !strings.Contains(n.log(), "nft delete table inet cf_weed_debug") {
		t.Fatalf("mount-debug uit: %v %s\n%s", err, out, n.log())
	}
	if out, _ := n.run("geheugen"); strings.Contains(out, "goroutines") || !strings.Contains(out, "mount-debug aan") {
		t.Errorf("geheugen zonder debug:\n%s", out)
	}
}

// TestMediaPlatformMountHangt: hangt weed mount (een lookup antwoordt niet),
// dan geeft check het VIP af en doodt hij na 60 s weed mount, hoogstens eens
// per 10 min (storing 29-11).
func TestMediaPlatformMountHangt(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	var ee *exec.ExitError
	hangt := filepath.Join(n.dir, "run-mount.hangt")
	n.set(map[string]*string{"active-cf-platform-mount": on(""), "mounted": on(""), "mount-hangs": on("")})
	if _, err := n.run("check"); !errors.As(err, &ee) || ee.ExitCode() != 1 || strings.Contains(n.log(), "kill") {
		t.Fatalf("eerste keer hangen: %v\n%s", err, n.log())
	}
	if _, err := os.Stat(hangt); err != nil {
		t.Fatal("geen begin van het hangen")
	}
	// 2 min later nog altijd: eerst SIGTERM (kapotte bestanden 8/12), nog
	// geen KILL.
	n.set(map[string]*string{"run-mount.hangt": on(fmt.Sprintf("%d\n", time.Now().Unix()-120))})
	out, err := n.run("check")
	if !errors.As(err, &ee) || ee.ExitCode() != 1 || !strings.Contains(n.log(), "systemctl kill -s TERM cf-platform-mount\n") ||
		strings.Contains(n.log(), "-s KILL") || !strings.Contains(out, "antwoordt al") {
		t.Fatalf("na 2 min: %v %s\n%s", err, out, n.log())
	}
	// Meteen daarna: nog wachten op de TERM.
	if _, _ = n.run("check"); strings.Contains(n.log(), "-s KILL") {
		t.Fatalf("KILL voor de wachttijd na TERM:\n%s", n.log())
	}
	// 40 s na de TERM nog altijd: doden.
	n.set(map[string]*string{"run-mount.term": on(fmt.Sprintf("%d\n", time.Now().Unix()-40))})
	out, err = n.run("check")
	if !errors.As(err, &ee) || ee.ExitCode() != 1 || !strings.Contains(n.log(), "systemctl kill -s KILL cf-platform-mount\n") {
		t.Fatalf("40 s na TERM: %v %s\n%s", err, out, n.log())
	}
	if _, err := os.Stat(filepath.Join(n.dir, "run-mount.term")); err == nil {
		t.Error("de TERM-klok bleef staan na KILL")
	}
	// Meteen weer: niet nog eens doden.
	n.set(map[string]*string{"run-mount.hangt": on(fmt.Sprintf("%d\n", time.Now().Unix()-120))})
	if _, _ = n.run("check"); strings.Contains(n.log(), "kill") {
		t.Errorf("twee keer gedood binnen 10 min:\n%s", n.log())
	}
	// Antwoordt hij weer: de klok weg.
	n.set(map[string]*string{"mount-hangs": nil})
	if out, err := n.run("check"); err != nil {
		t.Fatalf("check met een gezonde mount: %v %s", err, out)
	}
	if _, err := os.Stat(hangt); err == nil {
		t.Error("de klok van het hangen bleef staan")
	}
}

// TestMediaPlatformVerfrisWachtOpSchrijven: staat er nog geschreven data in
// het wisselbestand van weed mount (een grote import), dan wacht verfris,
// behalve dicht bij MemoryMax of na 30 min (kapotte bestanden 8/12).
func TestMediaPlatformVerfrisWachtOpSchrijven(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	cg := "cg/system.slice/cf-platform-mount.service/"
	n.set(map[string]*string{
		"active-cf-platform-mount": on(""), "mounted": on(""), "vip": on(""), "active-cf-platform": on(""),
		"data/.cf-platform-active": on("x\n"), "platform-start": on("500\n"), "mount-start": on("400\n"),
		"mount-cg":         on("/system.slice/cf-platform-mount.service\n"),
		cg + "memory.stat": on("anon 1073741824\nfile 0\n"), cg + "memory.swap.current": on("681574400\n"),
		"weedcache/write/swap-1": on("data die nog weg moet"),
	})
	out, err := n.run("check")
	if err != nil || strings.Contains(n.log(), "cf-platform-verfris") || !strings.Contains(out, "verfris uitgesteld") {
		t.Fatalf("verfris tijdens het wegschrijven: %v %s\n%s", err, out, n.log())
	}
	// Na 30 min uitstel toch.
	old := time.Now().Add(-31 * time.Minute)
	must(t, os.Chtimes(filepath.Join(n.dir, "run-verfris-uitgesteld"), old, old))
	if out, err := n.run("check"); err != nil || !strings.Contains(n.log(), "systemd-run --no-block --unit=cf-platform-verfris") {
		t.Fatalf("verfris na 30 min uitstel: %v %s\n%s", err, out, n.log())
	}
	// Dicht bij MemoryMax: meteen, ook al schrijft hij nog.
	n2 := newMPNode(t, files)
	n2.set(map[string]*string{
		"active-cf-platform-mount": on(""), "mounted": on(""), "vip": on(""), "active-cf-platform": on(""),
		"data/.cf-platform-active": on("x\n"), "platform-start": on("500\n"), "mount-start": on("400\n"),
		"mount-cg":         on("/system.slice/cf-platform-mount.service\n"),
		cg + "memory.stat": on("anon 1073741824\nfile 0\n"), cg + "memory.swap.current": on("1073741824\n"),
		"weedcache/write/swap-1": on("data die nog weg moet"),
	})
	if out, err := n2.run("check"); err != nil || !strings.Contains(n2.log(), "systemd-run --no-block --unit=cf-platform-verfris") {
		t.Fatalf("verfris dicht bij MemoryMax: %v %s\n%s", err, out, n2.log())
	}
}

// TestMediaPlatformMountGeheugen: status meldt het als het eigen geheugen van
// de mount een kwartier boven 85% van de grens van de unit blijft: dan
// krijgt de verfris het niet omlaag en doodt de kernel de mount aan de
// grens. Korter erboven is gewoon (de verfris loopt of is uitgesteld), en
// zonder draaiende mount is er niets te melden.
func TestMediaPlatformMountGeheugen(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	cg := "cg/system.slice/cf-platform-mount.service/"
	// 85% van 2 GiB is 1,7 GiB. De cache van de bestanden telt niet mee.
	laag, hoog := on("anon 536870912\nfile 4294967296\n"), on("anon 1900000000\nfile 0\n")
	n.set(map[string]*string{
		"active-cf-platform-mount": on(""), "mounted": on(""), "data/.cf-platform-active": on("x\n"),
		"mount-cg":         on("/system.slice/cf-platform-mount.service\n"),
		cg + "memory.stat": laag, cg + "memory.swap.current": on("0\n"), cg + "memory.max": on("2147483648\n"),
	})
	marker := filepath.Join(n.dir, "run-mount.geheugen-hoog")
	age := func(d time.Duration) {
		t.Helper()
		at := time.Now().Add(-d)
		must(t, os.Chtimes(marker, at, at))
	}
	ch := n.mpStatus()["mount_geheugen"]
	if ch == nil || ch["ok"] != true || ch["severity"] != "amber" || !strings.Contains(ch["detail"].(string), "85% van de grens van 2.0GB") {
		t.Fatalf("laag geheugen: %v", ch)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("laag geheugen liet de markering staan")
	}
	// Boven de grens van de verfris (1536 MiB) maar onder 85%: niets.
	n.set(map[string]*string{cg + "memory.stat": on("anon 1700000000\nfile 0\n")})
	if ch = n.mpStatus()["mount_geheugen"]; ch == nil || ch["ok"] != true {
		t.Fatalf("boven de verfris, onder 85%%: %v", ch)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("onder 85% kwam er een markering")
	}
	// Erboven: de markering komt er, de controle blijft in orde.
	n.set(map[string]*string{cg + "memory.stat": hoog})
	if ch = n.mpStatus()["mount_geheugen"]; ch == nil || ch["ok"] != true {
		t.Fatalf("net boven 85%%: %v", ch)
	}
	st, err := os.Stat(marker)
	must(t, err)
	// Een volgende run laat de markering zoals ze is: haar leeftijd telt.
	age(12 * time.Minute)
	if ch = n.mpStatus()["mount_geheugen"]; ch == nil || ch["ok"] != true {
		t.Fatalf("12 min boven 85%%: %v", ch)
	}
	if st2, err := os.Stat(marker); err != nil || !st2.ModTime().Before(st.ModTime()) {
		t.Fatalf("de markering is opnieuw gezet: %v %v", st2, err)
	}
	age(17 * time.Minute)
	ch = n.mpStatus()["mount_geheugen"]
	if ch == nil || ch["ok"] != false || ch["severity"] != "amber" || !strings.Contains(ch["detail"].(string), "staat al meer dan 15 min boven") ||
		!strings.Contains(ch["detail"].(string), "85% van de grens van 2.0GB") {
		t.Fatalf("17 min boven 85%%: %v", ch)
	}
	// Weer eronder: in orde, en de markering is weg.
	n.set(map[string]*string{cg + "memory.stat": laag})
	if ch = n.mpStatus()["mount_geheugen"]; ch == nil || ch["ok"] != true {
		t.Fatalf("weer onder de grens: %v", ch)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("weer onder de grens: de markering staat er nog")
	}
	// Een andere grens op de unit: 85% daarvan. 1,0 GiB eigen geheugen is
	// boven 85% van 1 GiB.
	n.set(map[string]*string{cg + "memory.max": on("1073741824\n"), cg + "memory.stat": on("anon 1000000000\nfile 0\n")})
	n.mpStatus()
	age(17 * time.Minute)
	if ch = n.mpStatus()["mount_geheugen"]; ch == nil || ch["ok"] != false || !strings.Contains(ch["detail"].(string), "85% van de grens van 1.0GB") {
		t.Fatalf("een grens van 1 GiB: %v", ch)
	}
	// Geen grens in deze CT: de 2 GiB die de unit vraagt telt.
	n.set(map[string]*string{cg + "memory.max": on("max\n")})
	if ch = n.mpStatus()["mount_geheugen"]; ch == nil || ch["ok"] != true || !strings.Contains(ch["detail"].(string), "85% van de grens van 2.0GB") {
		t.Fatalf("zonder grens: %v", ch)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("zonder grens: 1,0 GiB telde als te hoog")
	}
	// De mount draait niet: geen controle, en een oude markering telt niet
	// mee voor de volgende keer.
	must(t, os.WriteFile(marker, nil, 0o644))
	age(17 * time.Minute)
	n.set(map[string]*string{"mount-cg": nil})
	if ch = n.mpStatus()["mount_geheugen"]; ch != nil {
		t.Fatalf("zonder mount: %v", ch)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("zonder mount: de markering staat er nog")
	}
}

// TestMediaPlatformMediabeheerGestart: mediabeheer start op de achtergrond
// van up. Lukt dat niet, dan bestaan de containers niet en zag geen controle
// het. Twintig minuten na up meldt status op de node met het VIP wat er
// niet gestart is; eerder, zonder gezonde app of op een stand-by niet.
func TestMediaPlatformMediabeheerGestart(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"arr": true})
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	ago := func(d time.Duration) *string { return on(fmt.Sprintf("%d\n", time.Now().Add(-d).Unix())) }
	n.set(map[string]*string{
		"vip": on(""), "mounted": on(""), "active-cf-platform-mount": on(""), "active-cf-platform": on(""),
		"healthy": on(""), "app-up": on(""), "data/.cf-platform-active": on("x\n"),
		"src/infra/single/compose.arr.yaml": on(""), "run-arr.mag": on(""), "run-start": ago(30 * time.Minute),
	})
	ch := n.mpStatus()["mediabeheer"]
	if ch == nil || ch["ok"] != false || ch["severity"] != "amber" || !strings.Contains(ch["detail"].(string), "niet gestart: qbittorrent, prowlarr;") {
		t.Fatalf("mediabeheer startte niet: %v", ch)
	}
	n.set(map[string]*string{"arr-running": on("")})
	if ch = n.mpStatus()["mediabeheer"]; ch == nil || ch["ok"] != true || ch["detail"] != "qbittorrent, prowlarr" {
		t.Fatalf("mediabeheer draait: %v", ch)
	}
	n.set(map[string]*string{"arr-running": nil})
	for name, change := range map[string]map[string]*string{
		"vijf minuten na up":       {"run-start": ago(5 * time.Minute)},
		"een herstart is bezig":    {"run-start": nil},
		"de app antwoordt niet":    {"healthy": nil},
		"het platform stopt":       {"run-arr.mag": nil},
		"een stand-by":             {"vip": nil},
		"een versie zonder de map": {"src/infra/single/compose.arr.yaml": nil},
	} {
		n.set(change)
		if ch := n.mpStatus()["mediabeheer"]; ch != nil {
			t.Errorf("%s: %v", name, ch)
		}
		// Terug naar de stand waarin de controle er wel is.
		n.set(map[string]*string{
			"vip": on(""), "healthy": on(""), "run-arr.mag": on(""), "run-start": ago(30 * time.Minute),
			"src/infra/single/compose.arr.yaml": on(""),
		})
		if ch := n.mpStatus()["mediabeheer"]; ch == nil {
			t.Fatalf("na %s: de controle is weg", name)
		}
	}
	// Mediabeheer uit: nooit.
	tpl, c = mpContext(t, nil)
	files, _ = npmFiles(t, tpl, c)
	off := newMPNode(t, files)
	off.set(map[string]*string{
		"vip": on(""), "mounted": on(""), "active-cf-platform-mount": on(""), "active-cf-platform": on(""),
		"healthy": on(""), "app-up": on(""), "data/.cf-platform-active": on("x\n"),
		"src/infra/single/compose.arr.yaml": on(""), "run-arr.mag": on(""), "run-start": ago(30 * time.Minute),
	})
	if ch := off.mpStatus()["mediabeheer"]; ch != nil {
		t.Errorf("mediabeheer uit: %v", ch)
	}
}

// TestMediaPlatformMountStop: ExecStop van cf-platform-mount wacht tot het
// wisselbestand leeg is (hoogstens MOUNT_STOP_WACHT s), anders meteen
// (kapotte bestanden 8/12).
func TestMediaPlatformMountStop(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	if !strings.Contains(files["/etc/systemd/system/cf-platform-mount.service"], "ExecStop=/usr/local/lib/clusterforge/platform-ctl.sh mount-stop") {
		t.Fatal("geen ExecStop mount-stop in de unit")
	}
	n := newMPNode(t, files)
	start := time.Now()
	if out, err := n.run("mount-stop"); err != nil || strings.Contains(out, "LET OP") || time.Since(start) > 30*time.Second {
		t.Fatalf("niets weg te schrijven: meteen stoppen: %v %s", err, out)
	}
	n.set(map[string]*string{"weedcache/write/swap-1": on("data die nog weg moet")})
	cmd := n.cmd("mount-stop")
	cmd.Env = append(cmd.Env, "MOUNT_STOP_WACHT=3")
	start = time.Now()
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "pas als alles weggeschreven is") || !strings.Contains(string(out), "LET OP") || time.Since(start) < 2*time.Second {
		t.Fatalf("wisselbestand niet leeg: wachten en dan waarschuwen: %v %s", err, out)
	}
	// Wordt het leeg tijdens het wachten, dan stopt hij meteen daarna.
	go func() {
		time.Sleep(2 * time.Second)
		_ = os.Remove(filepath.Join(n.dir, "weedcache/write/swap-1"))
	}()
	cmd = n.cmd("mount-stop")
	cmd.Env = append(cmd.Env, "MOUNT_STOP_WACHT=60")
	out, err = cmd.CombinedOutput()
	if err != nil || strings.Contains(string(out), "LET OP") || !strings.Contains(string(out), "alles weggeschreven, nu stoppen") {
		t.Fatalf("leeg tijdens het wachten: %v %s", err, out)
	}
}

// TestMediaPlatformArrLokaal: de config van mediabeheer gaat de eerste keer
// van SeaweedFS naar deze node; arr-klaar laat de sync alleen op de VIP-node
// sturen (storing 29-11).
func TestMediaPlatformArrLokaal(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"arr": true})
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	n.set(map[string]*string{
		"mounted": on(""), "src/infra/single/compose.arr.yaml": on("services:\n  qbittorrent:\n    image: q\n"),
		"data/arr/prowlarr/prowlarr.db": on("db"), "data/arr/prowlarr/MediaCover/x.jpg": on("jpg"),
		"data/arr/qbittorrent/qBittorrent/qBittorrent.conf": on("conf"),
	})
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync staat niet op deze machine")
	}
	if out, err := n.run("mappen"); err != nil {
		t.Fatalf("mappen: %v %s", err, out)
	}
	local := filepath.Join(n.dir, "cfp/arr")
	if b, err := os.ReadFile(filepath.Join(local, "prowlarr/prowlarr.db")); err != nil || string(b) != "db" {
		t.Errorf("prowlarr.db niet overgezet: %v %q", err, b)
	}
	if _, err := os.Stat(filepath.Join(local, "prowlarr/MediaCover")); err == nil {
		t.Error("MediaCover mee overgezet")
	}
	if _, err := os.Stat(filepath.Join(local, "qbittorrent/qBittorrent/qBittorrent.conf")); err != nil {
		t.Error("qBittorrent.conf niet overgezet")
	}
	if _, err := os.Stat(filepath.Join(local, "prowlarr/.cf-van-seaweedfs")); err != nil {
		t.Error("geen merkteken van het overzetten")
	}
	// Een tweede keer: de lokale config blijft (geen kopie over de nieuwe).
	n.set(map[string]*string{"cfp/arr/prowlarr/prowlarr.db": on("nieuw"), "data/arr/prowlarr/prowlarr.db": on("oud")})
	if out, err := n.run("mappen"); err != nil {
		t.Fatalf("mappen: %v %s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(local, "prowlarr/prowlarr.db")); string(b) != "nieuw" {
		t.Errorf("lokale config overschreven: %q", b)
	}

	// arr-klaar: alleen de VIP-node met het platform draaiend stuurt.
	var ee *exec.ExitError
	if _, err := n.run("arr-klaar"); !errors.As(err, &ee) || ee.ExitCode() != protocol.SyncBeforeSkip {
		t.Errorf("arr-klaar zonder VIP: %v", err)
	}
	n.set(map[string]*string{"vip": on(""), "active-cf-platform": on("")})
	if out, err := n.run("arr-klaar"); err != nil {
		t.Errorf("arr-klaar op de VIP-node: %v %s", err, out)
	}
	n.set(map[string]*string{"cfp/arr/.overzetten-mislukt": on("")})
	if _, err := n.run("arr-klaar"); !errors.As(err, &ee) || ee.ExitCode() != protocol.SyncBeforeSkip {
		t.Errorf("arr-klaar na een mislukt overzetten: %v", err)
	}
}

// TestMediaPlatformStartWaakhond: na een herstart van het cluster komt de
// app vanzelf gezond op (test 30-11). Up wacht op de database; check start
// het platform opnieuw als de app na zijn start niet gezond wordt of zijn
// container stopt, en geeft pas daarna het VIP af.
func TestMediaPlatformStartWaakhond(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	var ee *exec.ExitError
	start := filepath.Join(n.dir, "run-start")
	pogingen := filepath.Join(n.dir, "run-startpogingen")
	n.set(map[string]*string{
		"active-cf-platform-mount": on(""), "mounted": on(""), "vip": on(""),
		"data/.cf-platform-active": on("x\n"), "platform-start": on("500\n"), "mount-start": on("400\n"),
		"services": on("platform\n"),
	})

	// Up zonder database: niet starten, een fout (systemd probeert opnieuw).
	t.Setenv("DB_WACHT", "0")
	n.set(map[string]*string{"db-weg": on("")})
	if out, err := n.run("up"); !errors.As(err, &ee) || ee.ExitCode() != 1 || strings.Contains(n.log(), " up --no-build") || !strings.Contains(out, "database") {
		t.Fatalf("up zonder database: %v %s\n%s", err, out, n.log())
	}
	// Met de database: compose up, en de tijd van de start.
	n.set(map[string]*string{"db-weg": nil})
	if out, err := n.run("up"); err != nil || !strings.Contains(n.log(), " up --no-build") {
		t.Fatalf("up: %v %s\n%s", err, out, n.log())
	}
	if _, err := os.Stat(start); err != nil {
		t.Fatal("up zette de tijd van de start niet")
	}

	n.set(map[string]*string{"active-cf-platform": on(""), "app-up": nil, "healthy": nil})
	oud := func(s int64) *string { return on(fmt.Sprintf("%d\n", time.Now().Unix()-s)) }
	// Net gestart: niets doen.
	if out, err := n.run("check"); err != nil || strings.Contains(n.log(), "restart") {
		t.Fatalf("check net na de start: %v %s\n%s", err, out, n.log())
	}
	// 20 min na de start nog niet gezond, de database is weg: wachten.
	n.set(map[string]*string{"run-start": oud(1200), "db-weg": on("")})
	if out, err := n.run("check"); err != nil || strings.Contains(n.log(), "restart") {
		t.Fatalf("check zonder database: %v %s\n%s", err, out, n.log())
	}
	n.set(map[string]*string{"db-weg": nil})
	// Met de database: twee keer opnieuw starten, dan het VIP afgeven.
	for i := 1; i <= 2; i++ {
		n.set(map[string]*string{"run-start": oud(1200)})
		out, err := n.run("check")
		if err != nil || !strings.Contains(n.log(), "systemctl restart --no-block cf-platform\n") || !strings.Contains(out, fmt.Sprintf("poging %d van 2", i)) {
			t.Fatalf("check %d: %v %s\n%s", i, err, out, n.log())
		}
		if _, err := os.Stat(start); err == nil {
			t.Fatal("de tijd van de start bleef staan na de herstart")
		}
	}
	n.set(map[string]*string{"run-start": oud(1200)})
	if out, err := n.run("check"); !errors.As(err, &ee) || ee.ExitCode() != 1 || !strings.Contains(out, "VIP afgeven") || strings.Contains(n.log(), "restart") {
		t.Fatalf("check na 2 pogingen: %v %s\n%s", err, out, n.log())
	}
	if out, _ := n.run("status"); !strings.Contains(out, "Start van de app") || !strings.Contains(out, "al 2 keer opnieuw gestart") {
		t.Errorf("status tijdens de start:\n%s", out)
	}
	// Het VIP kwijt: de teller terug.
	if _, err := n.run("backup"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pogingen); err == nil {
		t.Error("de teller bleef staan na backup")
	}

	// De container van de app stopte (een minuut na de start): opnieuw starten.
	n.set(map[string]*string{"run-start": oud(90), "app-state": on("exited\n")})
	if out, err := n.run("check"); err != nil || !strings.Contains(n.log(), "systemctl restart --no-block cf-platform\n") || !strings.Contains(out, "container") {
		t.Fatalf("check met een gestopte container: %v %s\n%s", err, out, n.log())
	}
	// Gezond: de teller terug.
	n.set(map[string]*string{"app-state": on("running\n"), "app-up": on(""), "healthy": on(""), "run-start": oud(90)})
	if out, err := n.run("check"); err != nil || strings.Contains(n.log(), "restart") {
		t.Fatalf("check gezond: %v %s\n%s", err, out, n.log())
	}
	if _, err := os.Stat(pogingen); err == nil {
		t.Error("de teller bleef staan na een gezonde /health")
	}
	if out, _ := n.run("status"); strings.Contains(out, "Start van de app") {
		t.Errorf("status meldt de start van een gezonde app:\n%s", out)
	}
}

// TestMediaPlatformNas: de share van de NAS (NAS-sync, bibliotheken op de
// NAS) komt alleen in de app met NAS_DIR en een versie met compose.nas.yaml;
// up start zonder /nas als de map er niet is, en status meldt dat.
func TestMediaPlatformNas(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"nas_dir": "/mnt/nas/platform"})
	files, _ := npmFiles(t, tpl, c)
	if !strings.Contains(files["/etc/clusterforge/platform.env"], "\nNAS_DIR=/mnt/nas/platform\n") {
		t.Errorf("platform.env: %s", files["/etc/clusterforge/platform.env"])
	}
	if !strings.Contains(files["/etc/clusterforge/platform-nas.yaml"], "  platform:\n    environment:\n      PLATFORM_NAS_DIR: /nas\n    volumes:\n      - /mnt/nas/platform:/nas\n") {
		t.Errorf("platform-nas.yaml:\n%s", files["/etc/clusterforge/platform-nas.yaml"])
	}
	n := newMPNode(t, files)
	// Een versie zonder compose.nas.yaml: zoals voorheen.
	if out, err := n.run("compose", "config"); err != nil || strings.Contains(n.composeFiles(), "platform-nas.yaml") {
		t.Fatalf("zonder compose.nas.yaml: %v %s %s", err, out, n.composeFiles())
	}
	if out, _ := n.run("status"); strings.Contains(out, "NAS-share") {
		t.Errorf("status zonder compose.nas.yaml:\n%s", out)
	}
	n.set(map[string]*string{"src/infra/single/compose.nas.yaml": on("services: {}\n")})
	if out, err := n.run("compose", "config"); err != nil || !strings.Contains(n.composeFiles(), "platform-nas.yaml") {
		t.Fatalf("met compose.nas.yaml: %v %s %s", err, out, n.composeFiles())
	}
	// De map van de share ontbreekt: status meldt het, up start zonder /nas.
	if out, _ := n.run("status"); !strings.Contains(out, "NAS-share (/mnt/nas/platform)") || !strings.Contains(out, "ontbreekt") {
		t.Errorf("status zonder share:\n%s", out)
	}
	t.Setenv("DB_WACHT", "0")
	n.set(map[string]*string{
		"mounted": on(""), "vip": on(""), "data/.cf-platform-active": on("x\n"), "services": on("platform\n"),
	})
	out, err := n.run("up")
	if err != nil || !strings.Contains(out, "start zonder /nas") || strings.Contains(n.composeFiles(), "platform-nas.yaml") {
		t.Fatalf("up zonder share: %v %s\n%s", err, out, n.log())
	}

	// Zonder NAS_DIR: nooit.
	tpl, c = mpContext(t, nil)
	files, _ = npmFiles(t, tpl, c)
	if !strings.Contains(files["/etc/clusterforge/platform.env"], "\nNAS_DIR=\n") {
		t.Errorf("platform.env zonder NAS: %s", files["/etc/clusterforge/platform.env"])
	}
	n = newMPNode(t, files)
	n.set(map[string]*string{"src/infra/single/compose.nas.yaml": on("services: {}\n")})
	if out, err := n.run("compose", "config"); err != nil || strings.Contains(n.composeFiles(), "platform-nas.yaml") {
		t.Fatalf("zonder NAS_DIR: %v %s %s", err, out, n.composeFiles())
	}
}

// TestMediaPlatformSysteemstatus: de app krijgt de instellingen voor
// /beheer → Systeemstatus (geen rand, de app op poort 80 op één node, de commit).
func TestMediaPlatformSysteemstatus(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	cl := files["/etc/clusterforge/platform-cluster.yaml"]
	for _, want := range []string{"PLATFORM_CLUSTER_EDGE_PORT: \"0\"\n", "PLATFORM_CLUSTER_API_PORT: \"80\"\n", "PLATFORM_CLUSTER_APP_ONE_NODE: \"true\"\n", "PLATFORM_COMMIT: ${PLATFORM_COMMIT:-}\n"} {
		if !strings.Contains(cl, want) {
			t.Errorf("platform-cluster.yaml mist %q:\n%s", want, cl)
		}
	}
	if !regexp.MustCompile(`\nPLATFORM_COMMIT=\S+\n`).MatchString(files["/etc/clusterforge/platform.env"]) {
		t.Errorf("platform.env zonder PLATFORM_COMMIT:\n%s", files["/etc/clusterforge/platform.env"])
	}
}

// TestMediaPlatformVirusscan: clamd (plugin virusscan) alleen met de parameter; de app vindt
// hem altijd als clamav (host-gateway), en uit stopt clamd zonder iets te wissen.
func TestMediaPlatformVirusscan(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"virusscan": true})
	files, _ := npmFiles(t, tpl, c)
	if !strings.Contains(files["/etc/clusterforge/platform.env"], "\nVIRUSSCAN=aan\n") {
		t.Errorf("platform.env: %s", files["/etc/clusterforge/platform.env"])
	}
	if !strings.Contains(files["/etc/clusterforge/platform-cluster.yaml"], "    extra_hosts:\n      - \"clamav:host-gateway\"\n") {
		t.Errorf("platform-cluster.yaml:\n%s", files["/etc/clusterforge/platform-cluster.yaml"])
	}
	ctl := files["/usr/local/lib/clusterforge/platform-ctl.sh"]
	for _, want := range []string{"MemoryMax=3G", "Restart=on-failure", "StreamMaxLength 110M", "TCPSocket 3310", "apt-get install -y clamav-daemon clamav-freshclam"} {
		if !strings.Contains(ctl, want) {
			t.Errorf("platform-ctl.sh mist %q", want)
		}
	}
	if !strings.Contains(files["/etc/systemd/system/cf-clamd-volg.timer"], "OnUnitActiveSec=5min") ||
		!strings.Contains(files["/etc/systemd/system/cf-clamd-volg.service"], "platform-ctl.sh virusscan --volg") {
		t.Errorf("timer cf-clamd-volg ontbreekt")
	}
	testVirusscanAan(t, files)

	tpl, c = mpContext(t, nil)
	files, _ = npmFiles(t, tpl, c)
	if !strings.Contains(files["/etc/clusterforge/platform.env"], "\nVIRUSSCAN=uit\n") {
		t.Errorf("platform.env zonder virusscan: %s", files["/etc/clusterforge/platform.env"])
	}
	n := newMPNode(t, files)
	out, err := n.run("virusscan")
	if err != nil || !strings.Contains(out, "Virusscan: uit") || !strings.Contains(n.log(), "systemctl disable --now clamav-daemon\n") ||
		strings.Contains(n.log(), "apt-get") {
		t.Fatalf("virusscan uit: %v %s\n%s", err, out, n.log())
	}
}

// testVirusscanAan: on a node with virusscan on, clamd gets 3 GB with a
// restart on failure, listens on the address docker0 really has (and
// follows it when it changes), the manual drop-ins go only once the own
// settings stand, and status reports a clamd that does not answer.
func testVirusscanAan(t *testing.T, files map[string]string) {
	t.Helper()
	n := newMPNode(t, files)
	must(t, os.MkdirAll(filepath.Join(n.dir, "clamav"), 0o755))
	must(t, os.MkdirAll(filepath.Join(n.dir, "clamavdb"), 0o755))
	must(t, os.MkdirAll(filepath.Join(n.dir, "systemd/clamav-daemon.service.d"), 0o755))
	must(t, os.MkdirAll(filepath.Join(n.dir, "systemd/clamav-daemon.socket.d"), 0o755))
	for name, body := range map[string]string{
		"clamd":   "exit 0",
		"apt-get": `echo "apt-get $*" >> "$CF_TEST_DIR/log"`,
		"bash":    `[ -f "$CF_TEST_DIR/clamd-pong" ] && case "$*" in *"$(cat "$CF_TEST_DIR/clamd-pong")"*) exit 0;; esac; exit 1`,
	} {
		must(t, os.WriteFile(filepath.Join(n.dir, "bin", name), []byte("#!/bin/sh\n"+body+"\n"), 0o755))
	}
	read := func(p string) string { b, _ := os.ReadFile(filepath.Join(n.dir, p)); return string(b) }
	exists := func(p string) bool { _, err := os.Stat(filepath.Join(n.dir, p)); return err == nil }
	n.set(map[string]*string{
		"docker0":           on("10.42.0.1"),
		"clamav/clamd.conf": on("LocalSocket /run/clamav/clamd.ctl\nTCPAddr 10.42.9.9\n"),
		"clamavdb/main.cvd": on(""),
		"systemd/clamav-daemon.service.d/zz-geheugen-herladen.conf": on("[Service]\nMemoryMax=3G\n"),
		"systemd/clamav-daemon.socket.d/zz-docker-adres.conf":       on("[Socket]\nListenStream=10.42.0.1:3310\n"),
	})
	env := filepath.Join(n.dir, "etc/platform.env")
	envb, _ := os.ReadFile(env)
	must(t, os.WriteFile(env, []byte(strings.Replace(string(envb), "VIRUSSCAN=uit", "VIRUSSCAN=aan", 1)), 0o600))

	if _, err := n.cmd("virusscan", "--check").CombinedOutput(); err == nil {
		t.Fatal("--check ok before apply")
	}
	out, err := n.run("virusscan")
	if err != nil || !strings.Contains(out, "Virusscan: aan") {
		t.Fatalf("virusscan aan: %v %s\n%s", err, out, n.log())
	}
	unit, sock, conf := read("systemd/clamav-daemon.service.d/clusterforge.conf"), read("systemd/clamav-daemon.socket.d/clusterforge-tcp.conf"), read("clamav/clamd.conf")
	if !strings.Contains(unit, "MemoryMax=3G\n") || !strings.Contains(unit, "Restart=on-failure\n") || strings.Contains(unit, "1536M") {
		t.Errorf("memory drop-in:\n%s", unit)
	}
	if !strings.Contains(sock, "ListenStream=127.0.0.1:3310\nListenStream=10.42.0.1:3310\n") || strings.Contains(sock, "10.42.9.9") ||
		!strings.Contains(sock, "ListenStream=/run/clamav/clamd.ctl\n") {
		t.Errorf("socket drop-in:\n%s", sock)
	}
	if !strings.Contains(conf, "TCPAddr 10.42.0.1\n") || strings.Contains(conf, "10.42.9.9") || !strings.Contains(conf, "LocalSocket /run/clamav/clamd.ctl\n") {
		t.Errorf("clamd.conf:\n%s", conf)
	}
	if exists("systemd/clamav-daemon.service.d/zz-geheugen-herladen.conf") || exists("systemd/clamav-daemon.socket.d/zz-docker-adres.conf") {
		t.Error("manual drop-ins still there")
	}
	log := n.log()
	if !strings.Contains(log, "systemctl enable --now cf-clamd-volg.timer\n") || !strings.Contains(log, "systemctl restart clamav-daemon.socket\n") ||
		strings.Index(log, "systemctl stop clamav-daemon.service") > strings.Index(log, "systemctl restart clamav-daemon.socket") {
		t.Errorf("units:\n%s", log)
	}
	// Nothing changed: the timer restarts nothing.
	if out, err := n.run("virusscan", "--volg"); err != nil || strings.Contains(n.log(), "restart") {
		t.Errorf("volg without change: %v %s\n%s", err, out, n.log())
	}
	// docker0 moves: the timer follows.
	n.set(map[string]*string{"docker0": on("10.42.1.1")})
	if out, err := n.run("virusscan", "--volg"); err != nil || !strings.Contains(n.log(), "systemctl restart clamav-daemon.socket\n") {
		t.Errorf("volg after docker0 change: %v %s\n%s", err, out, n.log())
	}
	if sock := read("systemd/clamav-daemon.socket.d/clusterforge-tcp.conf"); !strings.Contains(sock, "ListenStream=10.42.1.1:3310\n") || strings.Contains(sock, "10.42.0.1") {
		t.Errorf("socket after change:\n%s", sock)
	}
	if !strings.Contains(read("clamav/clamd.conf"), "TCPAddr 10.42.1.1\n") {
		t.Errorf("clamd.conf after change:\n%s", read("clamav/clamd.conf"))
	}
	// A manual drop-in that comes back while the own settings stand goes again.
	n.set(map[string]*string{"systemd/clamav-daemon.socket.d/zz-docker-adres.conf": on("[Socket]\n")})
	if _, err := n.cmd("virusscan", "--check").CombinedOutput(); err == nil {
		t.Error("--check ok with a manual drop-in")
	}
	// Status: a clamd that does not answer is a red check, also on docker0.
	status := func() string {
		t.Helper()
		if _, err := n.run("status", "--stil"); err != nil {
			t.Fatal(err)
		}
		return read("varlib/app-status/media-platform.json")
	}
	if st := status(); !strings.Contains(st, `"id":"clamd","label":"Virusscan (clamd)","ok":false,"severity":"red"`) {
		t.Errorf("clamd down not reported:\n%s", st)
	}
	n.set(map[string]*string{"clamd-pong": on("127.0.0.1")})
	if st := status(); !strings.Contains(st, `"id":"clamd","label":"Virusscan (clamd)","ok":false`) || !strings.Contains(st, "docker0 (10.42.1.1:3310)") {
		t.Errorf("clamd not on docker0 not reported:\n%s", st)
	}
	n.set(map[string]*string{"clamd-pong": on("/dev/tcp")})
	if st := status(); !strings.Contains(st, `"id":"clamd","label":"Virusscan (clamd)","ok":true`) {
		t.Errorf("clamd ok:\n%s", st)
	}
}

// TestMediaPlatformSchrijf001: met replicatie 002 schrijven master en filer met 001, zodat
// schrijven ook lukt als één node uit staat (storing 2-12). Een volume op 001 gaat pas naar
// 002 als het vol of een week stil is, en alleen als alle volume servers er zijn.
func TestMediaPlatformSchrijf001(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"replication": "002"})
	files, _ := npmFiles(t, tpl, c)
	sw := files["/etc/clusterforge/seaweedfs.yaml"]
	if !strings.Contains(sw, "-defaultReplication=001 ") || !strings.Contains(sw, "-defaultReplicaPlacement=001") {
		t.Errorf("seaweedfs.yaml schrijft niet met 001:\n%s", sw)
	}
	for _, f := range []string{"/etc/systemd/system/cf-platform-bijrepliceren.service", "/etc/systemd/system/cf-platform-bijrepliceren.timer"} {
		if files[f] == "" {
			t.Errorf("%s ontbreekt", f)
		}
	}
	n := newMPNode(t, files)
	nu := int(time.Now().Unix())
	v := func(id, size, mod int) map[string]any {
		return map[string]any{"Id": id, "Collection": "", "Size": size, "ModifiedAtSecond": mod,
			"ReplicaPlacement": map[string]int{"node": 1}, "Ttl": nil}
	}
	vols := func() []any {
		return []any{v(11, 10<<20, nu-60), v(12, 1020<<20, nu-60), v(13, 10<<20, nu-8*24*3600)}
	}
	drie := map[string][]any{"192.168.10.146:8081": vols(), "192.168.10.147:8081": vols(), "192.168.10.148:8081": vols()}
	n.set(map[string]*string{"leader": on(""), "vol-status": on(volStatus(t, false, drie)), "weed-in": nil})
	if _, err := n.run("replicatie", "--nu"); err != nil {
		t.Fatal(err)
	}
	in, _ := os.ReadFile(filepath.Join(n.dir, "weed-in"))
	if want := "lock\nvolume.configure.replication -volumeId 12 -replication 002\n" +
		"volume.configure.replication -volumeId 13 -replication 002\nvolume.fix.replication -force -doDelete=false\nunlock\n"; string(in) != want {
		t.Errorf("weed shell met drie nodes:\n%s", in)
	}
	// Een node weg: niets omzetten, en --check blijft groen.
	twee := map[string][]any{"192.168.10.146:8081": vols(), "192.168.10.147:8081": vols()}
	n.set(map[string]*string{"vol-status": on(volStatus(t, false, twee)), "weed-in": nil})
	if out, err := n.run("replicatie", "--check"); err != nil {
		t.Errorf("--check met een node weg: %v %s", err, out)
	}

	// Met 001 verandert er niets.
	tpl, c = mpContext(t, map[string]any{"replication": "001"})
	files, _ = npmFiles(t, tpl, c)
	if sw := files["/etc/clusterforge/seaweedfs.yaml"]; !strings.Contains(sw, "-defaultReplication=001 ") {
		t.Errorf("seaweedfs.yaml met 001:\n%s", sw)
	}
}

// TestMediaPlatformOvername: een stand-by meldt in de status of hij het
// platform kan overnemen (storing 6/12: na een failover lagen functies plat).
func TestMediaPlatformOvername(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	n.set(map[string]*string{
		"active-cf-platform-mount": on(""), "mounted": on(""), "data/.cf-platform-active": on("x\n"),
	})
	out, _ := n.run("status")
	if !strings.Contains(out, "Klaar om het platform over te nemen") || !strings.Contains(out, "image van het platform ontbreekt") ||
		!strings.Contains(out, "keepalived draait niet") {
		t.Fatalf("status van een stand-by zonder image:\n%s", out)
	}
	n.set(map[string]*string{"varlib/platform-image.rev": on("abc\n"), "active-keepalived": on("")})
	out, _ = n.run("status")
	if strings.Contains(out, "image van het platform ontbreekt") || strings.Contains(out, "keepalived draait niet") {
		t.Fatalf("status van een klare stand-by:\n%s", out)
	}
	// De actieve node meldt dit niet.
	n.set(map[string]*string{"vip": on("")})
	if out, _ := n.run("status"); strings.Contains(out, "Klaar om het platform over te nemen") {
		t.Fatalf("status van de actieve node:\n%s", out)
	}
}

// TestMediaPlatformQbitStandby (bug 2 van 6/12): qBittorrent draait op elke
// node met mediabeheer, op een stand-by gepauzeerd en met de login van de
// actieve node; de node die het VIP krijgt, haalt de pauze eraf.
func TestMediaPlatformQbitStandby(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"arr": true})
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	conf := filepath.Join(n.dir, "cfp/arr/qbittorrent/qBittorrent/qBittorrent.conf")
	must(t, os.MkdirAll(filepath.Dir(conf), 0o755))
	must(t, os.WriteFile(conf, []byte("[BitTorrent]\nSession\\DefaultSavePath=/downloads\n\n[Preferences]\nWebUI\\Username=Morgan\n"), 0o644))
	n.set(map[string]*string{
		"active-cf-platform-mount": on(""), "mounted": on(""), "data/.cf-platform-active": on("x\n"),
		"src/infra/single/compose.arr.yaml": on(""),
	})
	lees := func() string { b, _ := os.ReadFile(conf); return string(b) }
	if out, err := n.run("check"); err != nil {
		t.Fatalf("check: %v %s", err, out)
	}
	n.waitFor("qBittorrent start op de stand-by", func() bool { return strings.Contains(n.log(), " up -d --no-deps qbittorrent\n") })
	n.waitFor("login bewaard", func() bool { _, err := os.Stat(filepath.Join(n.dir, "run-arr.qbit-login")); return err == nil })
	if c := lees(); !strings.Contains(c, "[BitTorrent]\nSession\\StartPaused=true\nSession\\DefaultSavePath=/downloads\n") {
		t.Fatalf("pauze niet gezet:\n%s", c)
	}
	// Draait al met dezelfde login: niets.
	n.set(map[string]*string{"arr-running": on("")})
	_ = os.Remove(filepath.Join(n.dir, "log"))
	if _, err := n.run("check"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if l := n.log(); strings.Contains(l, "up -d") || strings.Contains(l, "docker stop") {
		t.Fatalf("herstart zonder reden:\n%s", n.log())
	}
	// Een nieuwe login via de sync: stoppen (zonder de config te verliezen) en opnieuw starten.
	must(t, os.WriteFile(conf, []byte(strings.Replace(lees(), "Username=Morgan", "Username=Ander", 1)), 0o644))
	if _, err := n.run("check"); err != nil {
		t.Fatal(err)
	}
	n.waitFor("herstart na een nieuwe login", func() bool {
		l := n.log()
		return strings.Contains(l, "docker stop qbit1") && strings.Contains(l, " up -d --no-deps qbittorrent\n")
	})
	if !strings.Contains(lees(), "Username=Ander") {
		t.Fatalf("de gesyncte login ging verloren:\n%s", lees())
	}
	// De node krijgt het VIP: stoppen, pauze eraf, koppelen, starten.
	time.Sleep(200 * time.Millisecond)
	n.set(map[string]*string{"vip": on(""), "healthy": on(""),
		"services": on("platform\nqbittorrent\nprowlarr\n"), "cli-arr-koppel": on("qBittorrent: al gekoppeld\n")})
	out, err := n.upArr()
	if err != nil {
		t.Fatalf("up: %v %s", err, out)
	}
	l := n.log()
	stop, koppel := strings.Index(l, "docker stop qbit1"), strings.Index(l, "arr-koppel")
	if stop < 0 || koppel < stop || !strings.Contains(lees(), "Session\\StartPaused=false\n") {
		t.Fatalf("VIP-start: stop %d koppel %d\n%s\n%s", stop, koppel, l, lees())
	}
}

// TestMediaPlatformGpu (bug 3 van 6/12): de GPU-helpers draaien alleen op een
// node met de toegelaten kaart, met de sleutels en het VIP van het cluster.
func TestMediaPlatformGpu(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	env := files["/etc/clusterforge/platform.env"]
	if !strings.Contains(env, "\nGPU_NAAM=3060 Ti\n") || !strings.Contains(env, "\nWHISPER_WORKER_KEY=") {
		t.Fatalf("platform.env: %s", env)
	}
	if !strings.Contains(files["/etc/clusterforge/platform-cluster.yaml"], "PLATFORM_WHISPER_WORKER_KEY: ${WHISPER_WORKER_KEY:-}") {
		t.Fatal("platform-cluster.yaml zonder de sleutel van de ondertitelaar")
	}
	n := newMPNode(t, files)
	smi := filepath.Join(n.dir, "bin/nvidia-smi")
	n.set(map[string]*string{"src/infra/upscaler/compose.yaml": on("services: {}\n"), "src/infra/ondertitelaar/compose.yaml": on("services: {}\n")})

	// Geen nvidia-smi: niets te doen, check in orde.
	if out, err := n.run("gpu", "--check"); err != nil {
		t.Fatalf("gpu --check zonder kaart: %v %s", err, out)
	}
	// Een andere kaart (3080 Ti): nooit gebruiken.
	must(t, os.WriteFile(smi, []byte("#!/bin/sh\necho '0, NVIDIA GeForce RTX 3080 Ti'\n"), 0o755))
	if out, err := n.run("gpu"); err != nil || strings.Contains(n.log(), "docker compose") {
		t.Fatalf("gpu met een 3080 Ti: %v %s\n%s", err, out, n.log())
	}
	// De 3060 Ti als tweede kaart: beide helpers op kaart 1, naar het VIP.
	must(t, os.WriteFile(smi, []byte("#!/bin/sh\necho '0, NVIDIA GeForce RTX 3080 Ti'\necho '1, NVIDIA GeForce RTX 3060 Ti'\n"), 0o755))
	if _, err := n.run("gpu", "--check"); err == nil {
		t.Fatal("gpu --check zonder draaiende helpers")
	}
	out, err := n.run("gpu")
	l := n.log()
	if err != nil || !strings.Contains(l, "docker compose -p cf-upscaler") || !strings.Contains(l, "docker compose -p cf-ondertitelaar") ||
		!strings.Contains(out, "op kaart 1") {
		t.Fatalf("gpu: %v %s\n%s", err, out, l)
	}
	b, _ := os.ReadFile(filepath.Join(n.dir, "etc/platform-gpu.env"))
	if g := string(b); !strings.Contains(g, "PLATFORM_URL=http://192.168.10.150\n") || !strings.Contains(g, "WHISPER_GPU=1\n") ||
		!strings.Contains(g, "UPSCALER_TOKEN="+envValue(env, "UPSCALE_WORKER_KEY")+"\n") {
		t.Fatalf("platform-gpu.env:\n%s", g)
	}
	// Bug 8/12: elke helper een vast subnet buiten 192.168.
	for h, sub := range map[string]string{"ondertitelaar": "10.203.16.0/24", "upscaler": "10.203.17.0/24"} {
		b, _ := os.ReadFile(filepath.Join(n.dir, "etc/platform-gpu-net-"+h+".yaml"))
		if !strings.Contains(string(b), "        - subnet: "+sub+"\n") || !strings.Contains(l, "-f "+filepath.Join(n.dir, "etc/platform-gpu-net-"+h+".yaml")) {
			t.Fatalf("vast subnet %s: %s\n%s", h, b, l)
		}
	}
	n.set(map[string]*string{"gpu-running": on(""), "net-cf-ondertitelaar_default": on("10.203.16.0/24 |cf-ondertitelaar"),
		"net-cf-upscaler_default": on("10.203.17.0/24 |cf-upscaler")})
	if out, err := n.run("gpu", "--check"); err != nil {
		t.Fatalf("gpu --check na de start: %v %s", err, out)
	}
	// Het netwerk kreeg van Docker 192.168.16.0/20 (jbogaertmedia 8/12):
	// check faalt, gpu zet de helper neer en maakt het netwerk opnieuw.
	n.set(map[string]*string{"net-cf-ondertitelaar_default": on("192.168.16.0/20 |cf-ondertitelaar")})
	if _, err := n.run("gpu", "--check"); err == nil {
		t.Fatal("gpu --check met het netwerk in 192.168")
	}
	_ = os.Remove(filepath.Join(n.dir, "log"))
	if out, err := n.run("gpu"); err != nil || !strings.Contains(n.log(), "-p cf-ondertitelaar") || !strings.Contains(n.log(), " down\n") ||
		!strings.Contains(n.log(), "docker network rm cf-ondertitelaar_default") || strings.Contains(n.log(), "network rm cf-upscaler_default") {
		t.Fatalf("netwerk opnieuw: %v %s\n%s", err, out, n.log())
	}
	// Met de hand gemaakt (geen compose-label): ook opnieuw.
	n.set(map[string]*string{"net-cf-ondertitelaar_default": on("10.203.16.0/24 |")})
	if _, err := n.run("gpu", "--check"); err == nil {
		t.Fatal("gpu --check met een netwerk zonder compose-label")
	}
	n.set(map[string]*string{"net-cf-ondertitelaar_default": on("10.203.16.0/24 |cf-ondertitelaar")})
	// De kaart weg (of GPU_NAAM leeg): stoppen.
	must(t, os.Remove(smi))
	if _, err := n.run("gpu", "--check"); err == nil {
		t.Fatal("gpu --check met helpers zonder kaart")
	}
	if out, err := n.run("gpu"); err != nil || !strings.Contains(n.log(), "docker stop gpu1") {
		t.Fatalf("gpu zonder kaart: %v %s\n%s", err, out, n.log())
	}
}

func envValue(env, key string) string {
	for _, line := range strings.Split(env, "\n") {
		if v, ok := strings.CutPrefix(line, key+"="); ok {
			return v
		}
	}
	return ""
}

// TestMediaPlatformGpuAanUit (7/12): upscaler en ondertitelaar elk apart aan
// of uit; een helper die uit staat, wordt gestopt en niet gestart.
func TestMediaPlatformGpuAanUit(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"upscaler": false})
	files, _ := npmFiles(t, tpl, c)
	env := files["/etc/clusterforge/platform.env"]
	if !strings.Contains(env, "\nUPSCALER=uit\n") || !strings.Contains(env, "\nONDERTITELAAR=aan\n") {
		t.Fatalf("platform.env: %s", env)
	}
	n := newMPNode(t, files)
	n.set(map[string]*string{"src/infra/upscaler/compose.yaml": on("services: {}\n"), "src/infra/ondertitelaar/compose.yaml": on("services: {}\n"),
		"gpu-running": on("")})
	must(t, os.WriteFile(filepath.Join(n.dir, "bin/nvidia-smi"), []byte("#!/bin/sh\necho '0, NVIDIA GeForce RTX 3060 Ti'\n"), 0o755))
	// De upscaler draait nog (oude stand): check faalt.
	if _, err := n.run("gpu", "--check"); err == nil {
		t.Fatal("gpu --check met een draaiende helper die uit staat")
	}
	n.set(map[string]*string{"gpu-running": nil})
	out, err := n.run("gpu")
	l := n.log()
	if err != nil || strings.Contains(l, "-p cf-upscaler") || !strings.Contains(l, "docker compose -p cf-ondertitelaar") ||
		!strings.Contains(out, "upscaler: uit in ClusterForge") {
		t.Fatalf("gpu: %v %s\n%s", err, out, l)
	}
}

// TestMediaPlatformCamera (7/12): de rol camera draait alleen de opnemer,
// telt niet mee in SeaweedFS of het platform, en de opnemer start pas met de
// SSD als mountpoint.
func TestMediaPlatformCamera(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"camera_nodes": 1})
	c.Nodes = append(c.Nodes, NodeInfo{Hostname: "media-camera-01", Role: "camera", Index: 1, Address: "192.168.30.60", Prefix: 24, Interface: "eth0"})
	c.Node = &c.Nodes[1]
	files, _ := npmFiles(t, tpl, c)
	peers := "192.168.10.146:9333,192.168.10.147:9333,192.168.10.148:9333"
	if sw := files["/etc/clusterforge/seaweedfs.yaml"]; !strings.Contains(sw, "-peers="+peers+"\n") || strings.Contains(sw, "192.168.30.60") {
		t.Fatalf("seaweedfs.yaml met de camera-node:\n%s", sw)
	}
	if env := files["/etc/clusterforge/platform.env"]; !strings.Contains(env, "PLATFORM_CLUSTER_NODES=media-01=192.168.10.146,media-02=192.168.10.147,media-03=192.168.10.148\n") ||
		!strings.Contains(env, "CAMERA_WORKER_KEY="+sha256hex("camera mediasleutel1")+"\n") {
		t.Fatalf("platform.env:\n%s", env)
	}
	if pc := files["/etc/clusterforge/platform-camera.env"]; !strings.Contains(pc, "\nCAMERA_URL=http://192.168.30.60:8640\n") ||
		!strings.Contains(pc, "\nCAMERA_TOKEN="+sha256hex("camera mediasleutel1")+"\n") {
		t.Fatalf("platform-camera.env:\n%s", pc)
	}
	if kc := files["/etc/keepalived/keepalived.conf"]; strings.Contains(kc, "192.168.30.60") {
		t.Fatal("keepalived met de camera-node")
	}

	c.Node = &c.Nodes[3]
	steps, err := tpl.Steps("camera", c)
	if err != nil {
		t.Fatal(err)
	}
	cam := map[string]string{}
	var cmds []string
	for _, s := range steps {
		if s.File != nil {
			cam[s.File.Path] = s.File.Content
		}
		if s.Command != nil {
			cmds = append(cmds, s.Command.Run)
		}
		if s.Service != nil {
			t.Errorf("camera-node met service %s", s.Service.Name)
		}
	}
	for _, f := range []string{"/etc/clusterforge/platform.env", "/etc/clusterforge/seaweedfs.yaml", "/etc/keepalived/keepalived.conf"} {
		if _, ok := cam[f]; ok {
			t.Errorf("camera-node krijgt %s", f)
		}
	}
	env := cam["/etc/clusterforge/camera.env"]
	if !strings.Contains(env, "\nCAMERA_TOKEN="+sha256hex("camera mediasleutel1")+"\n") || !strings.Contains(env, "\nCAMERA_PORT=8640\n") ||
		!strings.Contains(env, "\nCAMERA_DATA_DIR=/srv/camera\n") || !strings.Contains(env, "\nCAMERA_ENV_FILE=/etc/clusterforge/camera.env\n") {
		t.Fatalf("camera.env:\n%s", env)
	}
	if !strings.Contains(strings.Join(cmds, "\n"), "camera-ctl.sh up") {
		t.Fatalf("stappen: %v", cmds)
	}
	script := cam["/usr/local/lib/clusterforge/camera-ctl.sh"]
	cmd := exec.Command("sh", "-n")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sh -n camera-ctl.sh: %v %s", err, out)
	}
	if _, err := exec.LookPath("shellcheck"); err == nil {
		p := filepath.Join(t.TempDir(), "camera-ctl.sh")
		must(t, os.WriteFile(p, []byte(script), 0o755))
		if out, err := exec.Command("shellcheck", "-s", "sh", "-S", "warning", p).CombinedOutput(); err != nil {
			t.Errorf("shellcheck camera-ctl.sh:\n%s", out)
		}
	}

	// Uitvoeren met nep-docker en nep-mountpoint.
	dir := t.TempDir()
	r := strings.NewReplacer("/opt/cf-platform/src", dir+"/src", "/etc/clusterforge/camera.env", dir+"/camera.env",
		"/var/lib/cf-platform/camera", dir+"/stand", "'/srv/camera'", "'"+dir+"/ssd'")
	must(t, os.WriteFile(filepath.Join(dir, "camera-ctl.sh"), []byte(r.Replace(script)), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "camera.env"), []byte(env), 0o600))
	must(t, os.MkdirAll(filepath.Join(dir, "bin"), 0o755))
	must(t, os.MkdirAll(filepath.Join(dir, "src/infra/camera"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/docker"), []byte("#!/bin/sh\necho \"docker $*\" >> \"$D/log\"\ncase \"$1\" in ps) [ -f \"$D/up\" ] && echo cam1;; compose) : > \"$D/up\";; esac\nexit 0\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/mountpoint"), []byte("#!/bin/sh\n[ -f \"$D/ssd-mounted\" ]\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/git"), []byte("#!/bin/sh\necho 0123456789abcdef0123456789abcdef01234567\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/stat"), []byte("#!/bin/sh\n[ -f \"$D/owned\" ] && echo 10001 || echo 0\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/chown"), []byte("#!/bin/sh\n[ \"$1\" = 10001:10001 ] && : > \"$D/owned\"\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/curl"), []byte("#!/bin/sh\n[ -f \"$D/up\" ]\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/sleep"), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	run := func(args ...string) (string, error) {
		cmd := exec.Command(filepath.Join(dir, "camera-ctl.sh"), args...)
		cmd.Env = append(os.Environ(), "D="+dir, "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// Een versie zonder opnemer: niets te doen, geen fout.
	if out, err := run("up"); err != nil || !strings.Contains(out, "nog geen camera-opnemer") {
		t.Fatalf("up zonder compose: %v %s", err, out)
	}
	if _, err := run("up", "--check"); err != nil {
		t.Fatal("up --check zonder compose")
	}
	must(t, os.WriteFile(filepath.Join(dir, "src/infra/camera/compose.yaml"), []byte("services: {}\n"), 0o644))
	// Zonder SSD: niet starten, met uitleg.
	if out, err := run("up"); err == nil || !strings.Contains(out, "geen mountpoint") || !strings.Contains(out, "pct set") {
		t.Fatalf("up zonder SSD: %v %s", err, out)
	}
	must(t, os.WriteFile(filepath.Join(dir, "ssd-mounted"), nil, 0o644))
	if _, err := run("up", "--check"); err == nil {
		t.Fatal("up --check voor de start")
	}
	if out, err := run("up"); err != nil || !strings.Contains(out, "Opnemer draait") || !strings.Contains(out, "poort 8640") {
		t.Fatalf("up: %v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "owned")); err != nil {
		t.Fatal("opslag niet van uid 10001 gemaakt")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "log")); !strings.Contains(string(b), "compose -p cf-camera") || !strings.Contains(string(b), "up -d --build") {
		t.Fatalf("docker: %s", b)
	}
	if out, err := run("up", "--check"); err != nil {
		t.Fatalf("up --check na de start: %s", out)
	}
}

// TestMediaPlatformCameraHost (7/12): de rol camera vraagt zijn Proxmox-host
// (vm.host); leeg laat ClusterForge kiezen, en de rol node vraagt er geen.
func TestMediaPlatformCameraHost(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"camera_nodes": 1, "camera_host": "DomoticaPI"})
	vm, err := tpl.VM("camera", c)
	if err != nil || vm.Host != "DomoticaPI" || vm.CPU != 2 || vm.MemoryMiB != 2048 || vm.DiskGiB != 16 {
		t.Fatalf("camera: %+v %v", vm, err)
	}
	if vm, err := tpl.VM("node", c); err != nil || vm.Host != "" {
		t.Fatalf("node: %+v %v", vm, err)
	}
	counts, err := tpl.Counts(c)
	if err != nil || len(counts) != 2 || counts[0] != 3 || counts[1] != 1 {
		t.Fatalf("aantallen %v %v", counts, err)
	}
	_, c = mpContext(t, nil)
	if vm, err := tpl.VM("camera", c); err != nil || vm.Host != "" {
		t.Fatalf("camera zonder host: %+v %v", vm, err)
	}
	if counts, _ := tpl.Counts(c); counts[1] != 0 {
		t.Fatalf("standaard geen camera-node: %v", counts)
	}
}

// TestMediaPlatformAI (7/12): de plugin assistent van het platform volgt de
// parameter ai_assistent. Aan: installed en enabled, met het adres van
// Ollama, het model en de pauzevensters (de andere instellingen blijven);
// uit: alleen enabled op false. De waarden gaan als psql-variabelen, nooit
// in de SQL zelf. De stand toont of Ollama vanaf de node bereikbaar is.
func TestMediaPlatformAI(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"ollama_model": "qwen3.5:9b", "ollama_url": "http://10.42.10.151:11434"})
	files, _ := npmFiles(t, tpl, c)
	env := files["/etc/clusterforge/platform-ai.env"]
	for _, want := range []string{"\nAI_ASSISTENT=aan\n", "\nOLLAMA_URL=http://10.42.10.151:11434\n", "\nOLLAMA_MODEL=qwen3.5:9b\n", "\nAI_PAUZE=20-35,45-60\n"} {
		if !strings.Contains(env, want) {
			t.Fatalf("platform-ai.env mist %q:\n%s", want, env)
		}
	}
	steps, err := tpl.Steps("node", c)
	must(t, err)
	found := false
	for _, st := range steps {
		if st.Command != nil && st.Command.Run == "/usr/local/lib/clusterforge/platform-ctl.sh ai-koppel" &&
			st.Command.Unless == "/usr/local/lib/clusterforge/platform-ctl.sh ai-koppel --check" {
			found = true
		}
	}
	if !found {
		t.Fatal("geen stap ai-koppel voor de rol node")
	}
	if _, err := tpl.Validate(map[string]any{"vip": "192.168.10.150", "db_vip": "192.168.10.144", "platform_ref": "main",
		"seaweedfs_image": "chrislusf/seaweedfs:3.97", "ollama_url": "http://x;reboot"}); err == nil {
		t.Fatal("ollama_url met een puntkomma aanvaard")
	}

	n := newMPNode(t, files)
	must(t, os.WriteFile(filepath.Join(n.dir, "bin/psql"), []byte(`#!/bin/sh
echo "psql $*" >> "$CF_TEST_DIR/log"
case "$*" in *to_regclass*) [ -f "$CF_TEST_DIR/no-setting" ] && echo f || echo t; exit 0;; esac
sql=$(cat); printf '%s\n--\n' "$sql" >> "$CF_TEST_DIR/sql"
case "$sql" in SELECT*) cat "$CF_TEST_DIR/ai-check" 2>/dev/null;; esac
exit 0
`), 0o755))
	sql := func() string {
		b, _ := os.ReadFile(filepath.Join(n.dir, "sql"))
		_ = os.Remove(filepath.Join(n.dir, "sql"))
		return string(b)
	}

	// Nog geen stand: --check niet in orde, dan aanzetten met de instellingen.
	if _, err := n.run("ai-koppel", "--check"); err == nil {
		t.Fatal("ai-koppel --check zonder stand")
	}
	_ = sql()
	out, err := n.run("ai-koppel")
	l, q := n.log(), sql()
	if err != nil || !strings.Contains(out, "heeft de plugin assistent nog niet") {
		t.Fatalf("ai-koppel: %v %s", err, out)
	}
	for _, want := range []string{"-v url=http://10.42.10.151:11434", "-v model=qwen3.5:9b", "-v pauze=20-35,45-60", "-h 192.168.10.144", "-U platform", "-d platform"} {
		if !strings.Contains(l, want) {
			t.Errorf("psql mist %q:\n%s", want, l)
		}
	}
	for _, want := range []string{"INSERT INTO setting", "'installed', true, 'enabled', true", "'url', :'url'::text", "'model', :'model'::text",
		"'pauzevensters', :'pauze'::text", "WHERE setting.key = 'plugins'"} {
		if !strings.Contains(q, want) {
			t.Errorf("SQL mist %q:\n%s", want, q)
		}
	}
	if strings.Contains(q, "10.42.10.151") || strings.Contains(q, "qwen") {
		t.Errorf("waarden in de SQL zelf:\n%s", q)
	}
	// Een versie met de plugin.
	n.set(map[string]*string{"src/api/app/plugins/catalog.py": on(`Plugin(id="assistent")`)})
	if out, err := n.run("ai-koppel"); err != nil || !strings.Contains(out, "aan in het platform, Ollama http://10.42.10.151:11434, model qwen3.5:9b, pauze 20-35,45-60") {
		t.Fatalf("ai-koppel met de plugin: %v %s", err, out)
	}
	n.set(map[string]*string{"ai-check": on("t\n")})
	if out, err := n.run("ai-koppel", "--check"); err != nil {
		t.Fatalf("ai-koppel --check na het zetten: %v %s", err, out)
	}

	// De stand: Ollama bereikbaar of niet.
	if st := n.mpStatus()["ollama"]; st == nil || st["ok"] != false || st["severity"] != "amber" || !strings.Contains(st["detail"].(string), "niet bereikbaar") {
		t.Fatalf("stand zonder Ollama: %v", st)
	}
	n.set(map[string]*string{"ollama-up": on("")})
	if st := n.mpStatus()["ollama"]; st == nil || st["ok"] != true || !strings.Contains(st["detail"].(string), "versie 0.12.3") {
		t.Fatalf("stand met Ollama: %v", st)
	}

	// Uit: alleen enabled op false, en geen controle van Ollama meer.
	tpl, c = mpContext(t, map[string]any{"ai_assistent": false})
	off, _ := npmFiles(t, tpl, c)
	must(t, os.WriteFile(filepath.Join(n.dir, "etc/platform-ai.env"), []byte(off["/etc/clusterforge/platform-ai.env"]), 0o600))
	n.set(map[string]*string{"ai-check": on("f\n")})
	if _, err := n.run("ai-koppel", "--check"); err == nil {
		t.Fatal("ai-koppel --check uit terwijl hij aan staat")
	}
	_ = sql()
	out, err = n.run("ai-koppel")
	q = sql()
	if err != nil || !strings.Contains(out, "uitgezet") || !strings.Contains(q, "jsonb_build_object('enabled', false)") || strings.Contains(q, "INSERT") ||
		strings.Contains(q, "'installed', true") {
		t.Fatalf("ai-koppel uit: %v %s\n%s", err, out, q)
	}
	n.set(map[string]*string{"ai-check": on("t\n")})
	if out, err := n.run("ai-koppel", "--check"); err != nil {
		t.Fatalf("ai-koppel --check uit: %v %s", err, out)
	}
	if out, err := n.run("ai-koppel"); err != nil || !strings.Contains(out, "staat uit") || strings.Contains(sql(), "UPDATE") {
		t.Fatalf("ai-koppel uit, al uit: %v %s", err, out)
	}
	if _, ok := n.mpStatus()["ollama"]; ok {
		t.Fatal("controle van Ollama zonder de AI-assistent")
	}

	// Een versie zonder tabel setting: niets te doen.
	n.set(map[string]*string{"no-setting": on("")})
	if out, err := n.run("ai-koppel"); err != nil || !strings.Contains(out, "geen tabel setting") {
		t.Fatalf("ai-koppel zonder setting: %v %s", err, out)
	}
	if _, err := n.run("ai-koppel", "--check"); err != nil {
		t.Fatal("ai-koppel --check zonder setting")
	}
}

// TestMediaPlatformCameraEigenNetwerk (8/12): met camera_ip krijgt de
// camera-node een eigen netwerk (VLAN 30 van de Pi, bridge zonder
// VLAN-awareness = geen tag) en de SSD als koppeling.
func TestMediaPlatformCameraEigenNetwerk(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"camera_nodes": 1, "camera_host": "DomoticaPI", "camera_ip": "192.168.30.204/24"})
	vm, err := tpl.VM("camera", c)
	if err != nil || vm.Own == nil {
		t.Fatalf("camera: %+v %v", vm, err)
	}
	o := vm.Own
	if o.Address != "192.168.30.204/24" || o.Gateway != "192.168.30.1" || o.Bridge != "vmbr0" || o.VLAN != 0 ||
		len(o.DNS) != 1 || o.DNS[0] != "192.168.30.1" || o.OSTemplate != "" || o.Storage != "" {
		t.Fatalf("eigen netwerk: %+v", o)
	}
	if len(o.Mounts) != 1 || o.Mounts[0] != (protocol.PVEMount{Host: "/mnt/camera", Path: "/srv/camera", UID: 10001, Mode: "750"}) {
		t.Fatalf("koppeling: %+v", o.Mounts)
	}
	if a, bits := o.Addr(); a != "192.168.30.204" || bits != 24 {
		t.Fatalf("adres %s/%d", a, bits)
	}
	// De rol node houdt het netwerk van het cluster.
	if vm, err := tpl.VM("node", c); err != nil || vm.Own != nil {
		t.Fatalf("node: %+v %v", vm, err)
	}

	_, c = mpContext(t, map[string]any{"camera_nodes": 1, "camera_host": "DomoticaPI", "camera_ip": "192.168.30.204/24",
		"camera_gw": "192.168.30.254", "camera_dns": "192.168.30.1, 1.1.1.1", "camera_vlan": 30, "camera_bridge": "vmbr1",
		"camera_storage": "local", "camera_ostemplate": "local:vztmpl/debian-13-standard_13.6-1_arm64.tar.zst", "camera_hostmap": "geen"})
	vm, err = tpl.VM("camera", c)
	if err != nil || vm.Own == nil {
		t.Fatalf("camera: %+v %v", vm, err)
	}
	o = vm.Own
	if o.Gateway != "192.168.30.254" || o.VLAN != 30 || o.Bridge != "vmbr1" || len(o.DNS) != 2 || o.DNS[1] != "1.1.1.1" ||
		o.Storage != "local" || o.OSTemplate != "local:vztmpl/debian-13-standard_13.6-1_arm64.tar.zst" || len(o.Mounts) != 0 {
		t.Fatalf("eigen netwerk met keuzes: %+v", o)
	}

	// Een eigen adres zonder host kan niet; een gateway buiten het net ook niet.
	_, c = mpContext(t, map[string]any{"camera_nodes": 1, "camera_ip": "192.168.30.204/24"})
	if _, err := tpl.VM("camera", c); err == nil || !strings.Contains(err.Error(), "Proxmox-host") {
		t.Fatalf("zonder host: %v", err)
	}
	_, c = mpContext(t, map[string]any{"camera_nodes": 1, "camera_host": "pi", "camera_ip": "192.168.30.204/24", "camera_gw": "192.168.10.1"})
	if _, err := tpl.VM("camera", c); err == nil || !strings.Contains(err.Error(), "gateway") {
		t.Fatalf("gateway buiten het net: %v", err)
	}
	if _, err := tpl.Validate(map[string]any{"camera_ip": "192.168.30.204"}); err == nil {
		t.Fatal("adres zonder prefix aanvaard")
	}
}

// Bug 8/12 (punt 4): CAMERA_URL en het token stonden in platform-camera.env,
// maar niemand riep camera-koppel aan. De timer cf-platform-status doet het
// nu vanzelf op de node met het VIP, één keer per inhoud van het bestand.
func TestMediaPlatformCameraZelf(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"camera_nodes": 1})
	c.Nodes = append(c.Nodes, NodeInfo{Hostname: "media-camera-01", Role: "camera", Index: 1, Address: "192.168.30.60", Prefix: 24, Interface: "eth0"})
	c.Node = &c.Nodes[0]
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	must(t, os.WriteFile(filepath.Join(n.dir, "bin/psql"), []byte(`#!/bin/sh
case "$*" in *to_regclass*) echo t; exit 0;; esac
sql=$(cat); printf '%s\n--\n' "$sql" >> "$CF_TEST_DIR/sql"
case "$sql" in *recorder_url*=*) cat "$CF_TEST_DIR/cam-check" 2>/dev/null;; esac
exit 0
`), 0o755))
	sql := func() string {
		b, _ := os.ReadFile(filepath.Join(n.dir, "sql"))
		_ = os.Remove(filepath.Join(n.dir, "sql"))
		return string(b)
	}
	// Zonder VIP: niets.
	n.set(map[string]*string{"vip": nil})
	n.mpStatus()
	if strings.Contains(sql(), "recorder_url") {
		t.Fatal("camera gekoppeld zonder VIP")
	}
	n.set(map[string]*string{"vip": on("")})
	n.mpStatus()
	if q := sql(); !strings.Contains(q, "UPDATE setting") || !strings.Contains(q, "'recorder_url', :'url'::text") {
		t.Fatalf("niet gekoppeld:\n%s", q)
	}
	if b, err := os.ReadFile(filepath.Join(n.dir, "varlib/platform-camera.koppel")); err != nil || len(strings.TrimSpace(string(b))) != 64 {
		t.Fatalf("geen vingerafdruk: %v %q", err, b)
	}
	// Zelfde bestand: niet opnieuw.
	n.mpStatus()
	if strings.Contains(sql(), "recorder_url") {
		t.Fatal("opnieuw gekoppeld zonder wijziging")
	}
	// Ander adres: opnieuw.
	pc := filepath.Join(n.dir, "etc/platform-camera.env")
	b, _ := os.ReadFile(pc)
	must(t, os.WriteFile(pc, []byte(strings.ReplaceAll(string(b), "192.168.30.60", "192.168.30.204")), 0o600))
	n.mpStatus()
	if q := sql(); !strings.Contains(q, "UPDATE setting") {
		t.Fatalf("na een nieuw adres niet gekoppeld:\n%s", q)
	}
}

// 8/12: PLATFORM_LAN_ADDRESS, standaard het VIP.
func TestMediaPlatformLanAdres(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	if env := files["/etc/clusterforge/platform.env"]; !strings.Contains(env, "\nPLATFORM_LAN_ADDRESS="+c.Params["vip"].(string)+"\n") {
		t.Fatalf("platform.env zonder lan_adres:\n%s", env)
	}
	tpl, c = mpContext(t, map[string]any{"lan_adres": "media.lan"})
	files, _ = npmFiles(t, tpl, c)
	if env := files["/etc/clusterforge/platform.env"]; !strings.Contains(env, "\nPLATFORM_LAN_ADDRESS=media.lan\n") {
		t.Fatalf("platform.env met lan_adres:\n%s", env)
	}
}

// TestMediaPlatformPrintserver (plugin printserver, 13/12): het image op elke
// node alleen met de parameter en een versie die infra/printserver heeft, en
// opnieuw bouwen alleen als die bestanden veranderen (of met --opnieuw). De
// container komt pas mee met de app als het image er is, en niet als een poort
// op de node al van een andere dienst is; status zet een gestopte printserver
// terug. Het poortfilter krijgt een deel print.
func TestMediaPlatformPrintserver(t *testing.T) {
	versie := map[string]*string{"src/infra/single/compose.printserver.yaml": on("services: {}\n"),
		"src/infra/printserver/Dockerfile": on("FROM ubuntu:24.04\n")}

	// Uit (standaard): niets bouwen, niet in compose.
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	if env := files["/etc/clusterforge/platform.env"]; !strings.Contains(env, "\nPRINTSERVER=uit\n") || !strings.Contains(env, "\nPRINT_ALLEEN_VAN=\n") {
		t.Errorf("platform.env: %s", env)
	}
	n := newMPNode(t, files)
	n.set(versie)
	n.set(map[string]*string{"print-image": on("")})
	if out, err := n.run("printserver", "--check"); err != nil {
		t.Errorf("uit: --check %v %s", err, out)
	}
	if out, err := n.run("printserver"); err != nil || !strings.Contains(out, "Printserver: uit") || strings.Contains(n.log(), "docker build") {
		t.Errorf("uit: %v %s\n%s", err, out, n.log())
	}
	if out, err := n.run("compose", "config"); err != nil || strings.Contains(n.composeFiles(), "printserver") {
		t.Errorf("uit in compose: %v %s %s", err, out, n.composeFiles())
	}

	// Aan, met printerpoorten alleen vanaf twee bronnen.
	tpl, c = mpContext(t, map[string]any{"printserver": true, "print_alleen_van": "192.168.10.0/24,192.168.20.5"})
	files, _ = npmFiles(t, tpl, c)
	if env := files["/etc/clusterforge/platform.env"]; !strings.Contains(env, "\nPRINTSERVER=aan\n") ||
		!strings.Contains(env, "\nPRINT_ALLEEN_VAN=192.168.10.0/24,192.168.20.5\n") {
		t.Errorf("platform.env: %s", env)
	}
	if got := files["/etc/clusterforge/platform-printserver.yaml"]; !strings.Contains(got, "  printserver:\n    image: cf-printserver:local\n    restart: \"no\"\n") {
		t.Errorf("platform-printserver.yaml:\n%s", got)
	}
	n = newMPNode(t, files)
	// Een versie zonder printserver: niets te doen.
	if out, err := n.run("printserver", "--check"); err != nil {
		t.Errorf("versie zonder printserver: --check %v %s", err, out)
	}
	n.set(versie)
	// Nog geen image: niet in compose; --check faalt.
	if out, err := n.run("compose", "config"); err != nil || strings.Contains(n.composeFiles(), "printserver") {
		t.Errorf("zonder image in compose: %v %s %s", err, out, n.composeFiles())
	}
	if _, err := n.run("printserver", "--check"); err == nil {
		t.Error("--check zonder image")
	}
	// Bouwen mislukt: geen fout (de app start zonder), en de volgende keer opnieuw.
	n.set(map[string]*string{"print-build-fails": on("")})
	if out, err := n.run("printserver"); err != nil || !strings.Contains(out, "bouwen lukte niet") {
		t.Errorf("bouwen mislukt: %v %s", err, out)
	}
	if _, err := n.run("printserver", "--check"); err == nil {
		t.Error("--check na een mislukte bouw")
	}
	n.set(map[string]*string{"print-build-fails": nil})
	if out, err := n.run("printserver"); err != nil || !strings.Contains(n.log(), "docker build -t cf-printserver:local "+n.dir+"/src/infra/single/../printserver") {
		t.Fatalf("bouwen: %v %s\n%s", err, out, n.log())
	}
	if out, err := n.run("printserver", "--check"); err != nil {
		t.Errorf("--check na bouwen: %v %s", err, out)
	}
	// Ongewijzigd: niet opnieuw bouwen; een gewijzigd bestand in infra/printserver wel.
	if out, err := n.run("printserver"); err != nil || strings.Contains(n.log(), "docker build") || !strings.Contains(out, "image is bij") {
		t.Errorf("zonder wijziging: %v %s\n%s", err, out, n.log())
	}
	n.set(map[string]*string{"src/infra/printserver/cupsd.conf": on("Listen /run/cups/cups.sock\n")})
	if _, err := n.run("printserver", "--check"); err == nil {
		t.Error("--check na een wijziging in infra/printserver")
	}
	// --opnieuw: zonder cache met de nieuwste basis; draait de container hier
	// (het VIP), dan alleen hem opnieuw, niet de app.
	n.set(map[string]*string{"vip": on(""), "print-state": on("running\n")})
	if out, err := n.run("printserver", "--opnieuw"); err != nil || !strings.Contains(n.log(), "docker build --pull --no-cache -t cf-printserver:local") ||
		!strings.Contains(n.log(), " up -d --no-build --no-deps printserver") || strings.Contains(n.log(), "systemctl restart cf-platform") {
		t.Errorf("--opnieuw: %v %s\n%s", err, out, n.log())
	}
	// Met het image: in compose.
	if out, err := n.run("compose", "config"); err != nil || !strings.Contains(n.composeFiles(), "compose.printserver.yaml platform-printserver.yaml") {
		t.Errorf("met image in compose: %v %s %s", err, out, n.composeFiles())
	}
	// Up met een poort die al van een andere dienst is (docker-proxy telt niet):
	// de app start zonder printserver, en de vingerafdruk blijft dezelfde.
	t.Setenv("DB_WACHT", "0")
	must(t, os.WriteFile(filepath.Join(n.dir, "data/.cf-platform-active"), []byte("x\n"), 0o644))
	n.set(map[string]*string{"mounted": on(""), "services": on("platform\nprintserver\n"),
		"ss": on("LISTEN 0 128 0.0.0.0:631 0.0.0.0:* users:((\"cupsd\",pid=99,fd=7))\n" +
			"LISTEN 0 4096 0.0.0.0:9100 0.0.0.0:* users:((\"docker-proxy\",pid=12,fd=4))\n")})
	out, err := n.run("up")
	if err != nil || !strings.Contains(out, "poort 631 is op deze node al van een andere dienst") || strings.Contains(n.composeFiles(), "printserver") {
		t.Fatalf("up met 631 bezet: %v %s\n%s", err, out, n.log())
	}
	if out, err := n.run("unchanged"); err != nil {
		t.Errorf("unchanged na up zonder printserver: %v %s", err, out)
	}
	n.set(map[string]*string{"ss": nil})
	out, err = n.run("up")
	if err != nil || strings.Contains(out, "andere dienst") || !strings.Contains(n.composeFiles(), "compose.printserver.yaml platform-printserver.yaml") {
		t.Fatalf("up: %v %s\n%s", err, out, n.log())
	}
	// Status: gestopt wordt opnieuw gestart (status --stil), geel, niet rood.
	n.set(map[string]*string{"active-cf-platform": on(""), "print-state": on("exited\n")})
	st := n.mpStatus()
	if p := st["printserver"]; p == nil || p["ok"] != true || p["severity"] != "amber" || p["detail"] != "opnieuw gestart" ||
		!strings.Contains(n.log(), " up -d --no-build --no-deps printserver") {
		t.Errorf("status met een gestopte printserver: %v\n%s", p, n.log())
	}
	if c := st["containers"]; c != nil && strings.Contains(fmt.Sprint(c["detail"]), "printserver") {
		t.Errorf("de printserver telt bij de rode check: %v", c)
	}
	// Het poortfilter: een deel print met de printerpoorten, de andere delen uit.
	if out, err := n.run("webfilter"); err != nil || !strings.Contains(out, "print: alleen vanaf") {
		t.Errorf("webfilter: %v %s", err, out)
	}
	nft, err := os.ReadFile(filepath.Join(n.dir, "nft-in"))
	must(t, err)
	for _, w := range []string{"set print_bronnen {", "chain print {", "192.168.10.0/24", "192.168.20.5",
		"ct original proto-dst { 515, 631, 9100-9109 } goto print", "tcp dport { 515, 631, 9100-9109 } goto print"} {
		if !strings.Contains(string(nft), w) {
			t.Errorf("nftables mist %q:\n%s", w, nft)
		}
	}
	if strings.Contains(string(nft), "chain nas {") || strings.Contains(string(nft), "chain web {") {
		t.Errorf("alleen het deel print:\n%s", nft)
	}
}

// TestMediaPlatformCPUGrens: vanaf 14/12 staan de grenzen als
// cpus: ${MEDIA_CPUS:-3} in de compose-bestanden. Op een node met 2 cores
// weigert Docker 3, dus krijgt compose nooit meer dan Docker ziet.
func TestMediaPlatformCPUGrens(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	src := filepath.Join(n.dir, "src/infra/single")
	for name, content := range map[string]string{
		"compose.office-limits.yaml": "services:\n  office:\n    cpus: ${OFFICE_CPUS:-2}\n",
		"compose.media-limits.yaml":  "services:\n  media:\n    cpus: ${MEDIA_CPUS:-3}\n",
	} {
		must(t, os.WriteFile(filepath.Join(src, name), []byte(content), 0o644))
	}
	for _, tc := range []struct {
		naam  string
		state map[string]*string
		want  string
	}{
		{"1 core", map[string]*string{"docker-info": on("true true\n"), "docker-ncpu": on("1\n")}, "cpus 1 1 1"},
		{"2 cores", map[string]*string{"docker-ncpu": on("2\n")}, "cpus 2 2 1"},
		{"4 cores", map[string]*string{"docker-ncpu": on("4\n")}, "cpus 3 2 1"},
		{"Docker zegt niets, nproc 2", map[string]*string{"docker-ncpu": nil, "nproc": on("2\n")}, "cpus 2 2 1"},
	} {
		t.Run(tc.naam, func(t *testing.T) {
			n.set(tc.state)
			if out, err := n.run("compose", "config"); err != nil {
				t.Fatalf("compose: %v %s", err, out)
			}
			b, _ := os.ReadFile(filepath.Join(n.dir, "cpus"))
			if got := strings.TrimSpace(string(b)); got != tc.want {
				t.Errorf("grenzen %q, verwacht %q", got, tc.want)
			}
			if f := n.composeFiles(); !strings.Contains(f, "compose.office-limits.yaml compose.media-limits.yaml") {
				t.Errorf("bestanden: %s", f)
			}
		})
	}
}

// TestMediaPlatformEersteStart: een verse uitrol start het platform zelf en
// is pas klaar als het antwoordt; niet als er een single overgenomen moet
// worden.
func TestMediaPlatformEersteStart(t *testing.T) {
	tpl, c := mpContext(t, nil)
	if f := tpl.FirstStart; f == nil || f.Role != "node" {
		t.Fatalf("first_start: %+v", f)
	}
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	marker := filepath.Join(n.dir, "data/.cf-platform-active")

	if out, err := n.run("eerste-start", "mag"); err != nil || out != "" {
		t.Fatalf("mag zonder single: %v %q", err, out)
	}
	if out, err := n.run("eerste-start"); err == nil || !strings.Contains(out, "nog niet gemount") {
		t.Fatalf("zonder mount: %v %s", err, out)
	}
	n.set(map[string]*string{"mounted": on(""), "vip": on("")})
	if out, err := n.run("eerste-start"); err != nil || !strings.Contains(n.log(), "systemctl start cf-platform") {
		t.Fatalf("eerste start: %v %s\n%s", err, out, n.log())
	}
	first, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	// Een hervatte uitrol: niets opnieuw.
	if out, err := n.run("eerste-start"); err != nil || !strings.Contains(out, "al gestart") {
		t.Fatalf("tweede keer: %v %s", err, out)
	}
	if b, _ := os.ReadFile(marker); string(b) != string(first) {
		t.Error("de markering werd opnieuw gezet")
	}
	if out, err := n.run("eerste-start", "klaar"); err == nil || !strings.Contains(out, "antwoordt nog niet (http 503)") {
		t.Fatalf("klaar zonder app: %v %s", err, out)
	}
	n.set(map[string]*string{"healthy": on(""), "app-up": on("")})
	if out, err := n.run("eerste-start", "klaar"); err != nil {
		t.Fatalf("klaar: %v %s", err, out)
	}
	// Een single op deze machine: eerst overnemen.
	n = newMPNode(t, files)
	must(t, os.MkdirAll(filepath.Join(n.dir, "single/platform"), 0o755))
	must(t, os.WriteFile(filepath.Join(n.dir, "single/platform/platform.db"), nil, 0o644))
	if out, err := n.run("eerste-start", "mag"); err != nil || !strings.Contains(out, "overstap proef") {
		t.Fatalf("mag met single: %v %s", err, out)
	}
}

// TestMediaPlatformEigenaarDatamap: SeaweedFS geeft de wortel na elke mount
// aan root; up zet hem op het platform, vóór de mappen erin.
func TestMediaPlatformEigenaarDatamap(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newMPNode(t, files)
	n.set(map[string]*string{"mounted": on("")})
	if out, err := n.run("mappen"); err != nil {
		t.Fatalf("mappen: %v %s", err, out)
	}
	l, data := n.log(), filepath.Join(n.dir, "data")
	i, j := strings.Index(l, "chown 10001:10001 "+data+"\n"), strings.Index(l, "mkdir -p "+data+"/arr")
	if i < 0 || j < i {
		t.Errorf("eigenaar van de datamap:\n%s", l)
	}
}
