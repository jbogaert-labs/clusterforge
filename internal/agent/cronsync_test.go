package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestMain laat het testprogramma ook sync-receive spelen: het nep-ssh van
// een test start het met CF_TEST_SYNC_RECEIVE, zoals sshd de forced
// command van authorized_keys start.
func TestMain(m *testing.M) {
	if root := os.Getenv("CF_TEST_SYNC_RECEIVE"); root != "" {
		addrs := strings.Split(os.Getenv("CF_TEST_ADDRS"), ",")
		os.Exit((&SyncReceiver{Root: root, Addresses: func() []string { return addrs }}).Main(os.Getenv("CF_TEST_FROM"), os.Getenv("SSH_ORIGINAL_COMMAND")))
	}
	os.Exit(m.Run())
}

// FakeSyncSSH schrijft een ssh voor rsync -e dat sync-receive van het
// testprogramma start in de plaats van sshd op het doel.
func FakeSyncSSH(t *testing.T, targetRoot, from string, addrs ...string) string {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "ssh")
	script := fmt.Sprintf(`#!/bin/sh
# rsync start: ssh -l root <adres> rsync --server ...
[ "$1" = "-l" ] && shift 2
shift
SSH_ORIGINAL_COMMAND="$*" CF_TEST_SYNC_RECEIVE=%q CF_TEST_FROM=%q CF_TEST_ADDRS=%q exec %q -test.run='^$'
`, targetRoot, from, strings.Join(addrs, ","), bin)
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

const (
	nodeSrc = "6a1f0000-0000-4000-8000-0000000000a1"
	nodeDst = "6a1f0000-0000-4000-8000-0000000000b2"
)

// TestSync kopieert met echte rsync van een bron naar een doel via
// sync-receive: een gewone sync, een doel met het VIP dat weigert, --delete
// zonder toestemming, en een proefrun.
func TestSync(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync staat niet op deze machine")
	}
	ctx := context.Background()
	src, dst := t.TempDir()+"/data/", t.TempDir()+"/kopie met spatie/"
	writeTree(t, "/", map[string]string{src + "a.txt": "hallo", src + "map/b.txt": "wereld", src + "c.part": "half"}, 0o644)
	srcRoot, dstRoot := t.TempDir(), t.TempDir()
	source := &Agent{Root: srcRoot, Exec: func(context.Context, string, ...string) ([]byte, error) { return nil, nil }}
	target := &Agent{Root: dstRoot, Exec: source.Exec}
	writeTree(t, dstRoot, map[string]string{"/etc/ssh/ssh_host_ed25519_key.pub": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOTe root@doel\n",
		"/root/.ssh/authorized_keys": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEigen morgan@pc\n"}, 0o600)

	// De sleutels: de bron maakt de zijne, het doel geeft zijn hostsleutel.
	keys := source.cronKeys(ctx, []string{src})
	if keys.Error != "" || !strings.HasPrefix(keys.Keys.PublicKey, "ssh-ed25519 ") {
		t.Fatalf("sleutel: %+v", keys)
	}
	if again := source.cronKeys(ctx, nil); again.Keys.PublicKey != keys.Keys.PublicKey {
		t.Error("een tweede keer een andere sleutel")
	}
	if keys.Keys.Free[src] <= 0 {
		t.Errorf("vrije ruimte: %v", keys.Keys.Free)
	}
	hostKeys := target.cronKeys(ctx, nil).Keys.HostKeys
	if len(hostKeys) != 1 {
		t.Fatalf("hostsleutels: %v", hostKeys)
	}

	job := testJob(jobA, "")
	job.User, job.Kind, job.RunOn, job.VIPs = "root", protocol.CronKindSync, protocol.CronOnNode, nil
	job.Sync = &protocol.SyncSpec{Source: src, Target: dst, Exclude: []string{"*.part"},
		Targets: []protocol.SyncTarget{{NodeID: nodeDst, Hostname: "nc2", Address: "127.0.0.1", HostKeys: hostKeys}}}
	if res := source.cronApply(ctx, []protocol.ManagedCron{job}, nil); res.Error != "" {
		t.Fatalf("bron: %+v", res)
	}
	known, _ := os.ReadFile(filepath.Join(srcRoot, protocol.SyncDir, "known_hosts"))
	if string(known) != "127.0.0.1 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOTe\n" {
		t.Errorf("known_hosts: %q", known)
	}
	recv := protocol.SyncReceive{JobID: jobA, From: nodeSrc, FromHost: "nc1", Addresses: []string{"192.0.2.1", "10.0.0.185"},
		PublicKey: keys.Keys.PublicKey, Path: dst, VIPs: []string{"10.0.0.185"}}
	if res := target.cronApply(ctx, nil, []protocol.SyncReceive{recv}); res.Error != "" || res.Hash != protocol.CronApplyHash(nil, []protocol.SyncReceive{recv}) {
		t.Fatalf("doel: %+v", res)
	}
	auth, _ := os.ReadFile(filepath.Join(dstRoot, protocol.SyncAuthorizedKeys))
	want := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEigen morgan@pc\n" + protocol.SyncBlockBegin + "\n" +
		`restrict,from="10.0.0.185,192.0.2.1",command="/usr/local/bin/cf-agent sync-receive --from ` + nodeSrc + `" ` +
		keys.Keys.PublicKey + " cf-sync-nc1\n" + protocol.SyncBlockEnd + "\n"
	if string(auth) != want {
		t.Errorf("authorized_keys:\n%s\nwil:\n%s", auth, want)
	}

	// De sync: twee bestanden, de .part niet.
	writeJob(t, srcRoot, job)
	r := &CronRunner{Root: srcRoot, SSH: FakeSyncSSH(t, dstRoot, nodeSrc, "192.0.2.2")}
	if code := r.Main(ctx, jobA); code != 0 {
		t.Fatalf("sync: %d %+v", code, spooled(t, srcRoot))
	}
	runs := spooled(t, srcRoot)
	if len(runs) != 1 || runs[0].Result != protocol.CronOK || len(runs[0].Sync) != 1 {
		t.Fatalf("run: %+v", runs)
	}
	if s := runs[0].Sync[0]; s.Result != protocol.SyncOK || s.Files != 2 || s.Bytes != 11 || s.Hostname != "nc2" {
		t.Errorf("uitkomst: %+v", s)
	}
	if b, _ := os.ReadFile(dst + "map/b.txt"); string(b) != "wereld" {
		t.Errorf("b.txt: %q", b)
	}
	if _, err := os.Stat(dst + "c.part"); !os.IsNotExist(err) {
		t.Error("c.part is meegekopieerd")
	}
	(cronSpool{filepath.Join(srcRoot, protocol.CronStateDir, "spool")}).sent(runs)

	// Een proefrun zegt wat er zou veranderen.
	writeTree(t, "/", map[string]string{src + "nieuw.txt": "nieuw"}, 0o644)
	source.SyncSSH = r.SSH
	dry := source.cronDryRun(ctx, jobA, nodeDst)
	if dry.Error != "" || !slices.ContainsFunc(dry.Output, func(l string) bool { return strings.HasSuffix(l, " nieuw.txt") }) {
		t.Errorf("proefrun: %+v", dry)
	}
	if _, err := os.Stat(dst + "nieuw.txt"); !os.IsNotExist(err) {
		t.Error("de proefrun kopieerde")
	}

	// --delete zonder toestemming op het doel: geweigerd.
	job.Sync.Delete = true
	writeJob(t, srcRoot, job)
	if code := r.Main(ctx, jobA); code == 0 {
		t.Error("--delete zonder toestemming lukte")
	}
	runs = spooled(t, srcRoot)
	if len(runs) != 1 || runs[0].Result != protocol.CronFailed || runs[0].Sync[0].Result != protocol.SyncRefusal ||
		!strings.Contains(runs[0].Sync[0].Error, "niets weghalen") {
		t.Fatalf("delete: %+v", runs)
	}
	(cronSpool{filepath.Join(srcRoot, protocol.CronStateDir, "spool")}).sent(runs)

	// Het doel heeft het VIP: geweigerd.
	job.Sync.Delete = false
	writeJob(t, srcRoot, job)
	r.SSH = FakeSyncSSH(t, dstRoot, nodeSrc, "192.0.2.2", "10.0.0.185")
	r.Main(ctx, jobA)
	runs = spooled(t, srcRoot)
	if len(runs) != 1 || runs[0].Sync[0].Result != protocol.SyncRefusal || !strings.Contains(runs[0].Sync[0].Error, "VIP") {
		t.Fatalf("VIP: %+v", runs)
	}

	(cronSpool{filepath.Join(srcRoot, protocol.CronStateDir, "spool")}).sent(runs)

	// Een voorbereiding (zoals een kopie van een SQLite-database) draait
	// vóór rsync; wat ze schrijft, gaat mee.
	r.SSH = FakeSyncSSH(t, dstRoot, nodeSrc, "192.0.2.2")
	job.Sync.Before = "echo kopie > '" + src + "momentopname.txt'"
	writeJob(t, srcRoot, job)
	if code := r.Main(ctx, jobA); code != 0 {
		t.Fatalf("met voorbereiding: %d %+v", code, spooled(t, srcRoot))
	}
	runs = spooled(t, srcRoot)
	if b, _ := os.ReadFile(dst + "momentopname.txt"); string(b) != "kopie\n" || len(runs) != 1 || runs[0].Result != protocol.CronOK {
		t.Errorf("voorbereiding: %q %+v", b, runs)
	}
	(cronSpool{filepath.Join(srcRoot, protocol.CronStateDir, "spool")}).sent(runs)

	// Faalt de voorbereiding, dan kopieert rsync niets.
	job.Sync.Before = "echo kapot > '" + src + "half.txt'; exit 2"
	writeJob(t, srcRoot, job)
	if code := r.Main(ctx, jobA); code == 0 {
		t.Error("een mislukte voorbereiding gaf 0")
	}
	runs = spooled(t, srcRoot)
	if len(runs) != 1 || runs[0].Result != protocol.CronFailed || len(runs[0].Sync) != 0 || !strings.Contains(runs[0].Output, "Niets gekopieerd") {
		t.Errorf("mislukte voorbereiding: %+v", runs)
	}
	if _, err := os.Stat(dst + "half.txt"); !os.IsNotExist(err) {
		t.Error("na een mislukte voorbereiding toch gekopieerd")
	}
	source.SyncSSH = r.SSH
	if dry := source.cronDryRun(ctx, jobA, nodeDst); !strings.Contains(dry.Error, "voorbereiding") {
		t.Errorf("proefrun met mislukte voorbereiding: %+v", dry)
	}

	// Zonder syncs gaat het blok weg; de eigen sleutel van Morgan blijft.
	if res := target.cronApply(ctx, nil, nil); res.Error != "" {
		t.Fatal(res.Error)
	}
	auth, _ = os.ReadFile(filepath.Join(dstRoot, protocol.SyncAuthorizedKeys))
	if string(auth) != "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEigen morgan@pc\n" {
		t.Errorf("na het weghalen:\n%s", auth)
	}
}

// fakeRsync zet een rsync in PATH dat alleen opschrijft dat het draaide, en
// geeft het bestand met zijn aanroepen.
func fakeRsync(t *testing.T) string {
	t.Helper()
	bin, calls := t.TempDir(), filepath.Join(t.TempDir(), "rsync.log")
	script := "#!/bin/sh\necho \"$*\" >> '" + calls + "'\necho 'Number of regular files transferred: 1'\n"
	if err := os.WriteFile(filepath.Join(bin, "rsync"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return calls
}

// TestSyncBefore: de voorbereiding beslist of rsync draait. Met 0 wel; met
// protocol.SyncBeforeSkip stuurt deze node niet en slaat de run over (exit
// 0, geen herhaling, niets gekopieerd); met elke andere code mislukt de run
// zonder rsync.
func TestSyncBefore(t *testing.T) {
	ctx := context.Background()
	skip := fmt.Sprintf("echo geen VIP >&2; exit %d", protocol.SyncBeforeSkip)
	skipLine := fmt.Sprintf("Voorbereiding: deze node stuurt niet (code %d). Overgeslagen, niets gekopieerd.\n", protocol.SyncBeforeSkip)

	for _, tc := range []struct {
		before string
		code   int
		want   beforeResult
		out    string
	}{
		{"", 0, beforeOK, ""},
		{"true", 0, beforeOK, "== voorbereiding: true ==\n\n"},
		{protocol.SyncPausePrefix + "web", 0, beforeOK, ""},
		{skip, protocol.SyncBeforeSkip, beforeSkipped, "== voorbereiding: " + skip + " ==\ngeen VIP\n" + skipLine},
		{"exit 1", 1, beforeFailed, "Voorbereiding stopte met code 1. Niets gekopieerd.\n"},
		{"exit 2", 2, beforeFailed, "Voorbereiding stopte met code 2. Niets gekopieerd.\n"},
	} {
		var out strings.Builder
		code, got := syncBefore(ctx, &protocol.SyncSpec{Before: tc.before}, &out)
		if code != tc.code || got != tc.want || !strings.HasSuffix(out.String(), tc.out) || tc.out == "" && out.Len() != 0 {
			t.Errorf("%q: %d %d %q", tc.before, code, got, out.String())
		}
	}

	// De run van cron-run: rsync alleen na een gelukte voorbereiding.
	calls := fakeRsync(t)
	rsyncRan := func() bool {
		_, err := os.Stat(calls)
		return err == nil
	}
	root := t.TempDir()
	r := &CronRunner{Root: root, Addresses: func() []string { return nil }, Stderr: &strings.Builder{}, SSH: "ssh"}
	sp := cronSpool{filepath.Join(root, protocol.CronStateDir, "spool")}
	job := testJob(jobA, "")
	job.User, job.Kind, job.RunOn, job.VIPs = "root", protocol.CronKindSync, protocol.CronOnNode, nil
	job.Retries, job.RetryDelaySeconds = 1, 1
	job.Sync = &protocol.SyncSpec{Source: "/var/lib/bron/", Target: "/var/lib/bron/", Delete: true, Before: skip,
		Targets: []protocol.SyncTarget{{NodeID: nodeDst, Hostname: "nc2", Address: "127.0.0.1"}}}

	// Deze node stuurt niet: overgeslagen, exit 0, één run zonder herhaling.
	writeJob(t, root, job)
	if code := r.Main(ctx, jobA); code != 0 {
		t.Fatalf("overgeslagen gaf %d: %+v", code, sp.next())
	}
	runs := sp.next()
	if len(runs) != 1 || runs[0].Result != protocol.CronSkipped || runs[0].Exit == nil || *runs[0].Exit != 0 ||
		runs[0].Reason != protocol.CronReasonSchedule || len(runs[0].Sync) != 0 || !strings.Contains(runs[0].Output, skipLine) {
		t.Fatalf("overgeslagen: %+v", runs)
	}
	if rsyncRan() {
		t.Fatal("rsync draaide na een overgeslagen voorbereiding")
	}
	sp.sent(runs)

	// Met de hand (Nu draaien) ook overgeslagen, niet mislukt.
	writeTree(t, root, map[string]string{"/var/lib/clusterforge/cron/manual/" + jobA: "nu"}, 0o600)
	if code := r.Main(ctx, jobA); code != 0 {
		t.Fatalf("met de hand gaf %d", code)
	}
	runs = sp.next()
	if len(runs) != 1 || runs[0].Result != protocol.CronSkipped || runs[0].Reason != protocol.CronReasonManual || rsyncRan() {
		t.Fatalf("met de hand: %+v", runs)
	}
	sp.sent(runs)

	// De proefrun zegt het ook, zonder rsync.
	a := &Agent{Root: root, SyncSSH: "ssh"}
	if dry := a.cronDryRun(ctx, jobA, nodeDst); !strings.Contains(dry.Error, "deze node niet stuurt") ||
		!slices.Contains(dry.Output, "geen VIP") || rsyncRan() {
		t.Errorf("proefrun: %+v", dry)
	}

	// Een echte fout: mislukt, herhaald, en ook dan geen rsync.
	job.Sync.Before = "echo kapot >&2; exit 1"
	writeJob(t, root, job)
	if code := r.Main(ctx, jobA); code != 1 {
		t.Fatalf("mislukt gaf %d", code)
	}
	runs = sp.next()
	if len(runs) != 2 || runs[1].Reason != protocol.CronReasonRetry || rsyncRan() {
		t.Fatalf("mislukt: %+v", runs)
	}
	for _, run := range runs {
		if run.Result != protocol.CronFailed || run.Exit == nil || *run.Exit != 1 || !strings.Contains(run.Output, "Voorbereiding stopte met code 1. Niets gekopieerd.") {
			t.Errorf("mislukt: %+v", run)
		}
	}
	sp.sent(runs)

	// Gelukt: rsync draait.
	job.Sync.Before = "true"
	writeJob(t, root, job)
	if code := r.Main(ctx, jobA); code != 0 {
		t.Fatalf("gelukt gaf %d: %+v", code, sp.next())
	}
	runs = sp.next()
	if len(runs) != 1 || runs[0].Result != protocol.CronOK || len(runs[0].Sync) != 1 || runs[0].Sync[0].Result != protocol.SyncOK {
		t.Fatalf("gelukt: %+v", runs)
	}
	if b, _ := os.ReadFile(calls); !strings.Contains(string(b), "--stats --delete /var/lib/bron/ root@127.0.0.1:/var/lib/bron/") {
		t.Errorf("rsync: %q", b)
	}
}

// TestSyncReceiveRefuses: wat sync-receive niet toelaat.
func TestSyncReceiveRefuses(t *testing.T) {
	root := t.TempDir()
	// De doelmap maakt sync-receive zelf; in CI draait de test niet als root.
	data := t.TempDir() + "/data/"
	recv := []protocol.SyncReceive{{JobID: jobA, From: nodeSrc, Path: data, Addresses: []string{"192.0.2.1"}}}
	js, _ := json.Marshal(recv)
	writeTree(t, root, map[string]string{protocol.SyncDir + "/receive.json": string(js)}, 0o600)
	var ran []string
	r := &SyncReceiver{Root: root, Addresses: func() []string { return nil }, Stderr: &strings.Builder{}, Exec: func(argv []string) error {
		ran = argv
		return nil
	}}
	for name, tc := range map[string]struct{ from, cmd string }{
		"andere bron":   {nodeDst, "rsync --server -logDtpre.iLsfxCIvu . " + data},
		"andere map":    {nodeSrc, "rsync --server -logDtpre.iLsfxCIvu . /etc/"},
		"omweg":         {nodeSrc, "rsync --server -logDtpre.iLsfxCIvu . " + data + "../../etc/"},
		"lezen":         {nodeSrc, "rsync --server --sender -logDtpre.iLsfxCIvu . " + data},
		"delete":        {nodeSrc, "rsync --server -logDtpre.iLsfxCIvu --delete . " + data},
		"optie":         {nodeSrc, "rsync --server --rsync-path=/bin/sh . " + data},
		"shell":         {nodeSrc, "rsync --server . " + data + "; rm -rf /"},
		"ander program": {nodeSrc, "sh -c id"},
		// Security review CF-02: options that rrsync refuses for a
		// restricted directory, and letters rsync does not know.
		"protect-args":  {nodeSrc, "rsync --server -slogDtpre.iLsfxCIvu . " + data},
		"protect-args2": {nodeSrc, "rsync --server -logDtpre.iLsfxCIvu -s . " + data},
		"keep-dirlinks": {nodeSrc, "rsync --server -logDtprKe.iLsfxCIvu . " + data},
		"copy-links":    {nodeSrc, "rsync --server -Llogtpre.iLsfxCIvu . " + data},
		"copy-dirlinks": {nodeSrc, "rsync --server -klogDtpre.iLsfxCIvu . " + data},
		"onbekend":      {nodeSrc, "rsync --server -logDtpZe.iLsfxCIvu . " + data},
		"lege groep":    {nodeSrc, "rsync --server - . " + data},
	} {
		ran = nil
		if code := r.Main(tc.from, tc.cmd); code != 3 || ran != nil {
			t.Errorf("%s: %d %v", name, code, ran)
		}
	}
	if code := r.Main(nodeSrc, "rsync --server -logDtpre.iLsfxCIvu --partial --bwlimit=100 . "+data); code != 0 || len(ran) != 7 {
		t.Errorf("toegestaan: %d %v", code, ran)
	}
	// What rsync 3.2 and 3.4 send for ClusterForge's own option sets
	// (-a, --no-human-readable, --bwlimit, -B with a number).
	for _, cmd := range []string{
		"rsync --server -logDtpre.iLsfxCIvu --bwlimit=100 . " + data,
		"rsync --server -logDtpre.iLsfxCIvu . " + data,
		"rsync --server -logDtpr --numeric-ids . " + data,
		"rsync --server -e.LsfxC . " + data,
		"rsync --server -B1024 -logDtpre.iLsfxCIvu . " + data,
	} {
		ran = nil
		if code := r.Main(nodeSrc, cmd); code != 0 || ran == nil {
			t.Errorf("toegestaan %q: %d", cmd, code)
		}
	}
}

// TestSyncMajority: staat een minderheid van de nodes uit (ssh bereikt ze
// niet), dan slaagt de sync zolang de meerderheid de kopie heeft (HA 6/12,
// punt 1). Twee van de drie weg, of een echte fout op een doel: mislukt.
func TestSyncMajority(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
for a in "$@"; do last=$a; done
case "$last" in
  root@10.0.0.3:*|root@10.0.0.4:*) echo "ssh: connect to host ${last%%:*} port 22: No route to host" >&2
    echo "rsync: connection unexpectedly closed (0 bytes received so far) [sender]" >&2; exit 255 ;;
  root@10.0.0.7:*) echo "ssh: connect to host 10.0.0.7 port 22: Connection timed out" >&2
    echo "rsync error: error in rsync protocol data stream (code 12) at io.c(232) [sender=3.4.1]" >&2; exit 12 ;;
  root@10.0.0.5:*) echo "rsync: [receiver] mkstemp failed: Permission denied (13)" >&2; exit 23 ;;
esac
echo 'Number of regular files transferred: 1'
`
	if err := os.WriteFile(filepath.Join(bin, "rsync"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	target := func(addr string) protocol.SyncTarget {
		return protocol.SyncTarget{NodeID: nodeDst, Hostname: "n" + addr[len(addr)-1:], Address: addr}
	}
	r := &CronRunner{Root: t.TempDir(), SSH: "ssh"}
	for _, c := range []struct {
		name    string
		targets []string
		exit    bool
		skipped bool
	}{
		{"alle doelen bereikbaar", []string{"10.0.0.2", "10.0.0.6"}, false, false},
		{"één van drie uit", []string{"10.0.0.2", "10.0.0.3"}, false, false},
		// Bug 13/12: meer doelen uit dan de meerderheid toelaat, verder
		// niets mis: overslaan met een waarschuwing, niet falen.
		{"twee van drie uit", []string{"10.0.0.3", "10.0.0.4"}, false, true},
		{"één van twee uit", []string{"10.0.0.3"}, false, true},
		{"rsync code 12 bij een node die uit staat", []string{"10.0.0.7"}, false, true},
		{"echte fout plus één uit", []string{"10.0.0.5", "10.0.0.3", "10.0.0.2", "10.0.0.6"}, true, false},
	} {
		var ts []protocol.SyncTarget
		for _, a := range c.targets {
			ts = append(ts, target(a))
		}
		job := protocol.ManagedCron{ID: jobA, Kind: protocol.CronKindSync, Sync: &protocol.SyncSpec{Source: "/data/", Target: "/data/", Targets: ts}}
		var out strings.Builder
		code, res, skipped, err := r.runSync(context.Background(), job, &out)
		if err != nil {
			t.Fatal(err)
		}
		if skipped != c.skipped {
			t.Errorf("%s: overgeslagen %v, wil %v\n%s", c.name, skipped, c.skipped, out.String())
		}
		if (code != 0) != c.exit {
			t.Errorf("%s: exit %d, wil fout=%v\n%s", c.name, code, c.exit, out.String())
		}
		if len(res) != len(c.targets) {
			t.Errorf("%s: %d uitkomsten", c.name, len(res))
		}
		for _, r := range res {
			if r.Hostname == "n3" && (r.Result != protocol.SyncFailed || !strings.HasPrefix(r.Error, "onbereikbaar: ")) {
				t.Errorf("%s: n3 %+v", c.name, r)
			}
		}
	}
}
