package drp

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// a copy as an administrator would set it up.
func goodCopy() Copy {
	return Copy{Host: "10.42.0.10", Fingerprint: strings.TrimSuffix(strings.Repeat("ab:", 32), ":"), Datastore: "backups",
		AuthID: "cf-offsite@pbs!pull", TargetDatastore: "offsite", TargetNamespace: "clusterforge", SyncAt: "05:00",
		KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6}
}

// What was typed is tidied, and nothing passes that is not a plain name,
// address or number: every value ends up in a script that runs as root.
func TestCopyCheck(t *testing.T) {
	c := goodCopy()
	c.Host, c.Fingerprint, c.Namespace, c.AuthID = " pbs.example.com ", " "+strings.ToUpper(c.Fingerprint)+" ", "/home/lab/", " cf-offsite@pbs!pull "
	c.Datastore, c.TargetDatastore, c.TargetNamespace, c.SyncAt = " backups ", " offsite ", " clusterforge ", " 23:59 "
	if err := c.check(); err != nil {
		t.Fatal(err)
	}
	want := goodCopy()
	want.Host, want.Namespace, want.SyncAt = "pbs.example.com", "home/lab", "23:59"
	if c != want {
		t.Fatalf("tidied:\n%+v\nwant\n%+v", c, want)
	}
	for _, host := range []string{"10.42.0.10", "fd00::10", "pbs", "pbs-1.example.com"} {
		c := goodCopy()
		c.Host = host
		if err := c.check(); err != nil {
			t.Errorf("host %q: %v", host, err)
		}
	}
	ok := goodCopy()
	ok.Fingerprint, ok.Port, ok.KeepDaily, ok.KeepWeekly, ok.RateKbit = "", 8007, 0, 0, MinUploadKbit
	if err := ok.check(); err != nil {
		t.Fatalf("without a fingerprint, with a port and a limit: %v", err)
	}

	for name, change := range map[string]func(c *Copy){
		"no host":                func(c *Copy) { c.Host = "" },
		"host with a scheme":     func(c *Copy) { c.Host = "https://pbs.example.com" },
		"host with a port":       func(c *Copy) { c.Host = "pbs.example.com:8007" },
		"host with a path":       func(c *Copy) { c.Host = "pbs.example.com/x" },
		"host with a command":    func(c *Copy) { c.Host = "pbs.example.com; reboot" },
		"host with a quote":      func(c *Copy) { c.Host = "pbs'x" },
		"host with a dollar":     func(c *Copy) { c.Host = "$(id)" },
		"host with a newline":    func(c *Copy) { c.Host = "pbs\nreboot" },
		"host with an option":    func(c *Copy) { c.Host = "-pbs" },
		"host too long":          func(c *Copy) { c.Host = strings.Repeat("a.", 127) + "a" },
		"port below zero":        func(c *Copy) { c.Port = -1 },
		"port too high":          func(c *Copy) { c.Port = 65536 },
		"fingerprint too short":  func(c *Copy) { c.Fingerprint = "ab:cd" },
		"fingerprint no hex":     func(c *Copy) { c.Fingerprint = strings.TrimSuffix(strings.Repeat("zz:", 32), ":") },
		"no datastore":           func(c *Copy) { c.Datastore = "" },
		"datastore too short":    func(c *Copy) { c.Datastore = "ab" },
		"datastore with a space": func(c *Copy) { c.Datastore = "my store" },
		"datastore with a quote": func(c *Copy) { c.Datastore = "a'b'c" },
		"namespace with dots":    func(c *Copy) { c.Namespace = "../etc" },
		"namespace too deep":     func(c *Copy) { c.Namespace = "a/b/c/d/e/f/g/h" },
		"namespace with a space": func(c *Copy) { c.Namespace = "a b" },
		"no token":               func(c *Copy) { c.AuthID = "" },
		"a user, not a token":    func(c *Copy) { c.AuthID = "cf-offsite@pbs" },
		"token with a command":   func(c *Copy) { c.AuthID = "cf@pbs!pull;id" },
		"no target datastore":    func(c *Copy) { c.TargetDatastore = "" },
		"no target namespace":    func(c *Copy) { c.TargetNamespace = "" },
		"target namespace deep":  func(c *Copy) { c.TargetNamespace = "a/b" },
		"target namespace quote": func(c *Copy) { c.TargetNamespace = `a"b` },
		"no time":                func(c *Copy) { c.SyncAt = "" },
		"time without minutes":   func(c *Copy) { c.SyncAt = "5" },
		"time past midnight":     func(c *Copy) { c.SyncAt = "24:00" },
		"time as a schedule":     func(c *Copy) { c.SyncAt = "mon..fri 05:00" },
		"keep below zero":        func(c *Copy) { c.KeepDaily = -1 },
		"keep too many":          func(c *Copy) { c.KeepMonthly = MaxCopyKeep + 1 },
		"keep nothing":           func(c *Copy) { c.KeepDaily, c.KeepWeekly, c.KeepMonthly = 0, 0, 0 },
		"limit too low":          func(c *Copy) { c.RateKbit = MinUploadKbit - 1 },
		"limit too high":         func(c *Copy) { c.RateKbit = MaxUploadKbit + 1 },
	} {
		c := goodCopy()
		change(&c)
		var fe *FieldError
		if err := c.check(); !errors.As(err, &fe) || fe.Msg == "" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Which guests the sync job names follows from the choice: who stays behind
// when the guests outside the plan go along, and who goes when they stay.
func TestCopyFilter(t *testing.T) {
	node := func() AppNode { return AppNode{ID: uuid.New()} }
	shop, db, wiki, loose := App{Key: "cluster:shop", Nodes: []AppNode{node(), node()}}, App{Key: "cluster:db", Nodes: []AppNode{node()}},
		App{Key: "cluster:wiki", Nodes: []AppNode{node()}}, App{Key: "node:loose", Nodes: []AppNode{node()}}
	apps := []App{shop, db, wiki, loose}
	groups := map[uuid.UUID][]string{
		shop.Nodes[0].ID: {"ct/120"}, shop.Nodes[1].ID: {"ct/99"},
		// A number that was a container once and is a VM now has two groups.
		db.Nodes[0].ID: {"ct/101", "vm/101"},
		// The wiki has no backup on a backup server yet: both kinds.
		wiki.Nodes[0].ID: {"ct/1000", "vm/1000"},
		// The loose node is no guest of this connection: it has no group.
	}
	for _, c := range []struct {
		name    string
		leftOut []string
		others  bool
		mode    string
		want    string
	}{
		{"everything goes", nil, true, CopyAll, ""},
		{"an app stays behind", []string{"cluster:shop"}, true, CopyExcept, "ct/99 ct/120"},
		{"two stay behind", []string{"cluster:db", "cluster:wiki"}, true, CopyExcept, "ct/101 vm/101 ct/1000 vm/1000"},
		{"one that is no guest here stays behind", []string{"node:loose"}, true, CopyAll, ""},
		{"only the apps", nil, false, CopyOnly, "ct/99 ct/101 vm/101 ct/120 ct/1000 vm/1000"},
		{"only the apps that go along", []string{"cluster:shop", "cluster:wiki"}, false, CopyOnly, "ct/101 vm/101"},
		{"only the apps, and none goes", []string{"cluster:shop", "cluster:db", "cluster:wiki"}, false, CopyOnly, ""},
	} {
		left := map[string]bool{}
		for _, k := range c.leftOut {
			left[k] = true
		}
		mode, got := copyFilter(apps, left, c.others, groups)
		if mode != c.mode || strings.Join(got, " ") != c.want {
			t.Errorf("%s: %s %v, want %s [%s]", c.name, mode, got, c.mode, c.want)
		}
	}
}

// The name of a copy on the server elsewhere stays the same and fits what a
// backup server takes as a name, also with the suffix of a job.
func TestCopyName(t *testing.T) {
	conn := uuid.MustParse("00000000-0000-0000-0000-0000000000aa")
	a, b := copyName(conn, "pbs"), copyName(uuid.MustParse("00000000-0000-0000-0000-0000000000ab"), "pbs")
	if a != copyName(conn, "pbs") || a == b || !strings.HasPrefix(a, "cf-pbs-") || len(a) != len("cf-pbs-")+6 {
		t.Fatalf("names: %s %s", a, b)
	}
	if long := copyName(conn, "a-storage-with-a-very-long-name.of-its-own"); !strings.HasPrefix(long, "cf-a-storage-with-") || len(long+"-verify") > 32 {
		t.Fatalf("long name: %s", long)
	}
	if copyName(conn, "pbs") == copyName(conn, "pbs2") {
		t.Fatal("two storages with one name")
	}
}

func TestCopyRate(t *testing.T) {
	for kbit, want := range map[int]string{0: "", -5: "", 100: "12KB", 20000: "2500KB", 7: "1KB", 1_000_000: "125000KB"} {
		if got := copyRate(kbit); got != want {
			t.Errorf("%d kbit/s: %q, want %q", kbit, got, want)
		}
	}
}

func testSource() CopySource {
	conn := uuid.MustParse("00000000-0000-0000-0000-0000000000aa")
	return CopySource{ConnectionID: conn, Connection: "home", Storage: "pbs", Name: copyName(conn, "pbs")}
}

// The script carries the settings as plain words and nothing else that
// changes, and it holds no secret.
func TestBuildCopyScript(t *testing.T) {
	src := testSource()
	c := goodCopy()
	c.Port, c.Namespace, c.RateKbit, c.KeepWeekly = 8017, "home/lab", 20000, 0
	s := BuildCopyScript(src, c, CopyExcept, []string{"ct/115", "vm/123"})
	if s.File != "cf-offsite-pbs.sh" {
		t.Fatalf("file: %s", s.File)
	}
	settings := `# The storage here, and the name of the remote on this server.
storage='pbs'
remote='` + src.Name + `'
# Where this server finds the backup server it fetches from.
host='10.42.0.10'
port='8017'
fingerprint='` + c.Fingerprint + `'
auth_id='cf-offsite@pbs!pull'
source_store='backups'
source_ns='home/lab'
# Where this server keeps the copy, when it fetches and how fast at most.
store='offsite'
ns='clusterforge'
schedule='05:00'
rate_in='2500KB'
# How many daily, weekly and monthly backups of a guest the copy keeps.
keep_daily='7'
keep_weekly='0'
keep_monthly='6'
# Everything in the namespace goes along, but not these guests.
groups=('exclude:group:ct/115'
    'exclude:group:vm/123')
`
	if !strings.Contains(s.Text, "\n"+settings+"\nsync_job=") {
		t.Fatalf("settings:\n%s", s.Text)
	}
	if !strings.HasPrefix(s.Text, "#!/bin/bash\n") || strings.Contains(s.Text, "@SETTINGS@") || strings.Contains(s.Text, "@FILE@") ||
		!strings.Contains(s.Text, "bash cf-offsite-pbs.sh\n") {
		t.Fatalf("the frame of the script:\n%s", s.Text[:600])
	}
	// What the job is to do stands in the script in so many words.
	for _, must := range []string{"--remove-vanished false", "--encrypted-only true", "--max-depth 0", `--ns "$ns"`, "dpkg --compare-versions"} {
		if !strings.Contains(s.Text, must) {
			t.Errorf("the script misses %q", must)
		}
	}

	c = goodCopy()
	all := BuildCopyScript(src, c, CopyAll, nil).Text
	if !strings.Contains(all, "# Everything in the namespace goes along.\ngroups=()\n") || !strings.Contains(all, "\nport=''\n") ||
		!strings.Contains(all, "\nrate_in=''\n") || !strings.Contains(all, "\nsource_ns=''\n") {
		t.Fatalf("everything goes:\n%s", all)
	}
	only := BuildCopyScript(src, c, CopyOnly, []string{"ct/101"}).Text
	if !strings.Contains(only, "# Only these guests go along.\ngroups=('group:ct/101')\n") {
		t.Fatalf("only the apps:\n%s", only)
	}
	// A quote cannot end a word: what check lets through has none, and the
	// script does not count on that.
	c.Host = "a'b"
	if quoted := BuildCopyScript(src, c, CopyAll, nil).Text; !strings.Contains(quoted, `host='a'\''b'`+"\n") {
		t.Fatalf("a quote in a value:\n%s", quoted)
	}
}

// fakeServer plays the commands of a Proxmox Backup Server: it writes down
// how it was called and remembers what was made.
type fakeServer struct {
	t   *testing.T
	dir string
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(filepath.Join(dir, "made"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/bash\n"+text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Every call is one line; an argument with a space keeps its quotes.
	logLine := `{ printf '%s' "$(basename "$0")"; for a in "$@"; do case "$a" in *" "*|"") printf " '%s'" "$a";; *) printf ' %s' "$a";; esac; done; echo; } >> "$FAKE/calls"` + "\n"
	// What is made is kept as the server would show it: with the datastore
	// and the namespace it works in.
	write("proxmox-backup-manager", logLine+`kind=$1; verb=$2; name=$3
keep() {
    local store='' ns='' prev=''
    for a in "$@"; do
        case "$prev" in --store) store=$a ;; --ns) ns=$a ;; esac
        prev=$a
    done
    printf '{"id":"%s","store":"%s","ns":"%s"}\n' "$name" "$store" "$ns" > "$FAKE/made/$kind-$name"
}
case "$kind $verb" in
"datastore show") [ "$name" = offsite ] || { echo "no such datastore" >&2; exit 1; } ;;
*" show") [ -e "$FAKE/made/$kind-$name" ] || { echo "no such $kind" >&2; exit 1; }; cat "$FAKE/made/$kind-$name" ;;
*" create") [ ! -e "$FAKE/made/$kind-$name" ] || { echo "$kind $name exists" >&2; exit 1; }; keep "$@" ;;
*" update") [ -e "$FAKE/made/$kind-$name" ] || { echo "no such $kind" >&2; exit 1; }; keep "$@" ;;
*) echo "unexpected: $*" >&2; exit 2 ;;
esac
`)
	write("proxmox-backup-debug", logLine+`case "$2 $3" in
"get /config/remote/"*"/scan") [ -z "${FAKE_UNREACHABLE:-}" ] || { echo "error: connection refused" >&2; exit 1; }; echo "${FAKE_STORES:-[{\"store\":\"backups\"},{\"store\":\"other\"}]}" ;;
"get /admin/datastore/offsite/groups") [ "${FAKE_GROUPS:-}" != missing ] || { echo "error: namespace not found" >&2; exit 1; }; echo "${FAKE_GROUPS:-[]}" ;;
"create /admin/datastore/offsite/namespace") [ ! -e "$FAKE/made/ns" ] || exit 1; : > "$FAKE/made/ns" ;;
*) echo "unexpected: $*" >&2; exit 2 ;;
esac
`)
	write("dpkg-query", `[ -n "${FAKE_VERSION-4.1.1-1}" ] || exit 1; printf '%s' "${FAKE_VERSION-4.1.1-1}"`+"\n")
	// dpkg --compare-versions A ge B.
	write("dpkg", `[ "$(printf '%s\n%s\n' "$4" "$2" | sort -V | head -n 1)" = "$4" ]`+"\n")
	write("id", "echo \"${FAKE_UID:-0}\"\n")
	return &fakeServer{t: t, dir: dir}
}

// run runs a script with what is typed, and gives what it printed and
// whether it stopped.
func (f *fakeServer) run(script, typed string, env ...string) (string, error) {
	f.t.Helper()
	path := filepath.Join(f.dir, "copy.sh")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		f.t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(f.dir, "calls"))
	cmd := exec.Command("bash", path)
	cmd.Env = append(os.Environ(), append(env, "FAKE="+f.dir, "PATH="+filepath.Join(f.dir, "bin")+":"+os.Getenv("PATH"))...)
	cmd.Stdin = strings.NewReader(typed)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// calls gives how the commands of the backup server were called.
func (f *fakeServer) calls() string {
	b, _ := os.ReadFile(filepath.Join(f.dir, "calls"))
	return strings.TrimSpace(string(b))
}

// The script on a backup server: the first time it makes the remote and the
// three jobs, and after that it updates them and drops what no longer
// holds. It asks for the secret and passes it on to nothing but the remote.
func TestCopyScriptRuns(t *testing.T) {
	f := newFakeServer(t)
	src := testSource()
	name := src.Name
	c := goodCopy()
	c.Port, c.Namespace, c.RateKbit = 8017, "home", 20000
	first := BuildCopyScript(src, c, CopyExcept, []string{"ct/115", "vm/123"}).Text
	comment := "'ClusterForge: copy off-site of storage pbs'"

	out, err := f.run(first, "s3cret-of-the-token\n", "CF_COPY_STDIN=1")
	if err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	same(t, "first run", f.calls(), `proxmox-backup-manager datastore show offsite
proxmox-backup-manager sync-job show `+name+`-sync --output-format json
proxmox-backup-debug api get /admin/datastore/offsite/groups --ns clusterforge --output-format json
proxmox-backup-manager remote show `+name+`
proxmox-backup-manager remote create `+name+` --host 10.42.0.10 --auth-id cf-offsite@pbs!pull --port 8017 --fingerprint `+c.Fingerprint+` --password s3cret-of-the-token --comment `+comment+`
proxmox-backup-debug api get /config/remote/`+name+`/scan --output-format json
proxmox-backup-debug api create /admin/datastore/offsite/namespace --name clusterforge
proxmox-backup-manager sync-job show `+name+`-sync
proxmox-backup-manager sync-job create `+name+`-sync --store offsite --ns clusterforge --remote `+name+` --remote-store backups --schedule 05:00 --remove-vanished false --encrypted-only true --max-depth 0 --comment `+comment+` --remote-ns home --rate-in 2500KB --group-filter exclude:group:ct/115 --group-filter exclude:group:vm/123
proxmox-backup-manager prune-job show `+name+`-prune
proxmox-backup-manager prune-job create `+name+`-prune --store offsite --ns clusterforge --max-depth 0 --schedule daily --comment `+comment+` --keep-daily 7 --keep-weekly 4 --keep-monthly 6
proxmox-backup-manager verify-job show `+name+`-verify
proxmox-backup-manager verify-job create `+name+`-verify --store offsite --ns clusterforge --max-depth 0 --schedule daily --ignore-verified true --outdated-after 30 --comment `+comment)
	for _, said := range []string{"Remote " + name + " made.", "It may read datastore backups.", "Sync job " + name + "-sync made.", "Prune job " + name + "-prune made.",
		"Verify job " + name + "-verify made.", "every day at 05:00", "proxmox-backup-manager sync-job run " + name + "-sync"} {
		if !strings.Contains(out, said) {
			t.Errorf("first run does not say %q:\n%s", said, out)
		}
	}
	if strings.Contains(out, "s3cret") {
		t.Fatalf("the secret is printed:\n%s", out)
	}

	// Again, with less: no port, no fingerprint, no namespace, no limit,
	// nobody left out and no weekly rule. Enter keeps the secret.
	c = goodCopy()
	c.Fingerprint, c.KeepWeekly = "", 0
	again := BuildCopyScript(src, c, CopyAll, nil).Text
	out, err = f.run(again, "\n", "CF_COPY_STDIN=1")
	if err != nil {
		t.Fatalf("second run: %v\n%s", err, out)
	}
	same(t, "second run", f.calls(), `proxmox-backup-manager datastore show offsite
proxmox-backup-manager sync-job show `+name+`-sync --output-format json
proxmox-backup-manager remote show `+name+`
proxmox-backup-manager remote update `+name+` --host 10.42.0.10 --auth-id cf-offsite@pbs!pull --delete port --delete fingerprint
proxmox-backup-debug api get /config/remote/`+name+`/scan --output-format json
proxmox-backup-debug api create /admin/datastore/offsite/namespace --name clusterforge
proxmox-backup-manager sync-job show `+name+`-sync
proxmox-backup-manager sync-job update `+name+`-sync --store offsite --ns clusterforge --remote `+name+` --remote-store backups --schedule 05:00 --remove-vanished false --encrypted-only true --max-depth 0 --comment `+comment+` --delete remote-ns --delete rate-in --delete group-filter
proxmox-backup-manager prune-job show `+name+`-prune
proxmox-backup-manager prune-job update `+name+`-prune --store offsite --ns clusterforge --max-depth 0 --schedule daily --comment `+comment+` --keep-daily 7 --keep-monthly 6 --delete keep-weekly
proxmox-backup-manager verify-job show `+name+`-verify
proxmox-backup-manager verify-job update `+name+`-verify --store offsite --ns clusterforge --max-depth 0 --schedule daily --ignore-verified true --outdated-after 30 --comment `+comment)
	if !strings.Contains(out, "Remote "+name+" updated.") || !strings.Contains(out, "Sync job "+name+"-sync updated.") {
		t.Fatalf("second run:\n%s", out)
	}
	// A new secret for a remote that exists goes to the remote.
	if out, err = f.run(again, "another-secret\n", "CF_COPY_STDIN=1"); err != nil || !strings.Contains(f.calls(), "remote update "+name+" --host 10.42.0.10 --auth-id cf-offsite@pbs!pull --password another-secret --delete port") {
		t.Fatalf("a new secret: %v\n%s\n%s", err, out, f.calls())
	}
}

// The script stops before it changes anything when it cannot do its work,
// and makes no job while the server elsewhere cannot read here, unless the
// administrator says to go on.
func TestCopyScriptStops(t *testing.T) {
	src := testSource()
	name := src.Name
	script := BuildCopyScript(src, goodCopy(), CopyAll, nil).Text
	stops := func(f *fakeServer, what, typed, says string, env ...string) {
		t.Helper()
		out, err := f.run(script, typed, env...)
		if err == nil || !strings.Contains(out, "Stopped: "+says) {
			t.Fatalf("%s: %v\n%s", what, err, out)
		}
	}
	nothingMade := func(f *fakeServer, what string) {
		t.Helper()
		if calls := f.calls(); strings.Contains(calls, " create ") || strings.Contains(calls, " update ") {
			t.Fatalf("%s: something was made or changed:\n%s", what, calls)
		}
	}
	// jobs says whether a job or the namespace was made or changed.
	jobs := func(f *fakeServer) bool {
		calls := f.calls()
		return strings.Contains(calls, "-job create") || strings.Contains(calls, "-job update") || strings.Contains(calls, "api create")
	}

	f := newFakeServer(t)
	stops(f, "not root", "x\n", "run this as root.", "CF_COPY_STDIN=1", "FAKE_UID=1000")
	nothingMade(f, "not root")
	stops(f, "no backup server", "x\n", "the package proxmox-backup-server is not installed here.", "CF_COPY_STDIN=1", "FAKE_VERSION=")
	nothingMade(f, "no backup server")
	for _, old := range []string{"3.3.2-1", "2.4.7-1", "3.3.99-9"} {
		stops(f, old, "x\n", "Proxmox Backup Server "+old+" is too old", "CF_COPY_STDIN=1", "FAKE_VERSION="+old)
		nothingMade(f, old)
	}
	// Without a terminal nothing can be asked.
	stops(f, "no terminal", "x\n", "run this in a terminal")
	nothingMade(f, "no terminal")
	stops(f, "no secret", "\n", "no secret given.", "CF_COPY_STDIN=1")
	nothingMade(f, "no secret")
	stops(f, "nothing typed at all", "", "no secret given.", "CF_COPY_STDIN=1")
	nothingMade(f, "nothing typed at all")
	// 3.4 itself is new enough.
	if out, err := f.run(script, "x\n", "CF_COPY_STDIN=1", "FAKE_VERSION=3.4.0-1"); err != nil {
		t.Fatalf("3.4: %v\n%s", err, out)
	}

	// A datastore that is not there.
	other := goodCopy()
	other.TargetDatastore = "nowhere"
	f = newFakeServer(t)
	if out, err := f.run(BuildCopyScript(src, other, CopyAll, nil).Text, "x\n", "CF_COPY_STDIN=1"); err == nil || !strings.Contains(out, "Stopped: datastore nowhere does not exist on this server.") {
		t.Fatalf("no datastore: %v\n%s", err, out)
	}
	nothingMade(f, "no datastore")

	// The other side cannot be reached: the remote is kept, no job is made.
	f = newFakeServer(t)
	stops(f, "unreachable", "x\n", "the remote is kept, and no job was made or changed.", "CF_COPY_STDIN=1", "FAKE_UNREACHABLE=1")
	if calls := f.calls(); !strings.Contains(calls, "remote create "+name) || jobs(f) {
		t.Fatalf("unreachable:\n%s", calls)
	}
	stops(f, "unreachable, and no", "\nn\n", "the remote is kept", "CF_COPY_STDIN=1", "FAKE_UNREACHABLE=1")
	// The token reads, but not the datastore of the storage.
	out, err := f.run(script, "\nno\n", "CF_COPY_STDIN=1", `FAKE_STORES=[{"store":"other"}]`)
	if err == nil || !strings.Contains(out, "Warning: the token does not see datastore backups on 10.42.0.10.") || jobs(f) {
		t.Fatalf("a token that does not see the datastore: %v\n%s\n%s", err, out, f.calls())
	}
	// Its name in another place of the answer is not the datastore, and
	// neither is a name that only looks like it.
	for what, stores := range map[string]string{
		"a comment":     `[{"store":"other","comment":"backups"}]`,
		"a longer name": `[{"store":"backups2"},{"store":"my-backups"}]`,
		"a point":       `[{"store":"store"}]`,
	} {
		out, err = f.run(script, "\n\n", "CF_COPY_STDIN=1", "FAKE_STORES="+stores)
		if err == nil || !strings.Contains(out, "Warning: the token does not see datastore backups") || jobs(f) {
			t.Fatalf("%s: %v\n%s\n%s", what, err, out, f.calls())
		}
	}
	// Spaces in the answer do not hide it.
	spaced := newFakeServer(t)
	if out, err = spaced.run(script, "x\n", "CF_COPY_STDIN=1", `FAKE_STORES=[ { "store" : "backups" } ]`); err != nil || !strings.Contains(out, "It may read datastore backups.") {
		t.Fatalf("an answer with spaces: %v\n%s", err, out)
	}
	// A point in the name of a datastore is a point.
	pointed := goodCopy()
	pointed.Datastore = "back.ups"
	for stores, sees := range map[string]bool{`[{"store":"back.ups"}]`: true, `[{"store":"backXups"}]`: false} {
		p := newFakeServer(t)
		out, err = p.run(BuildCopyScript(src, pointed, CopyAll, nil).Text, "x\n\n", "CF_COPY_STDIN=1", "FAKE_STORES="+stores)
		if (err == nil) != sees || strings.Contains(out, "It may read datastore back.ups.") != sees {
			t.Fatalf("a point in the name, %s: %v\n%s", stores, err, out)
		}
	}
	// The administrator knows better and goes on.
	out, err = f.run(script, "\ny\n", "CF_COPY_STDIN=1", "FAKE_UNREACHABLE=1")
	if err != nil || !strings.Contains(out, "error: connection refused") || !strings.Contains(f.calls(), "sync-job create "+name+"-sync") {
		t.Fatalf("go on anyway: %v\n%s\n%s", err, out, f.calls())
	}
}

// The prune job of a copy prunes everything in its namespace. So the script
// asks before it uses a namespace that holds backups this copy did not put
// there, and makes nothing when the answer is no.
func TestCopyScriptAsksForAUsedNamespace(t *testing.T) {
	src := testSource()
	name := src.Name
	script := BuildCopyScript(src, goodCopy(), CopyAll, nil).Text
	held := `FAKE_GROUPS=[{"backup-type":"ct","backup-id":"900","backup-count":12}]`
	const warning = "Warning: namespace clusterforge in datastore offsite holds backups already, and this copy did not put them there."
	const rules = "keeps 7 daily, 4 weekly and 6 monthly backups of a guest in that namespace and removes the rest"

	// No is the default: Enter, nothing typed at all and any other word.
	for what, typed := range map[string]string{"Enter": "\n", "nothing": "", "no": "n\n", "a secret by mistake": "s3cret\n"} {
		f := newFakeServer(t)
		out, err := f.run(script, typed, "CF_COPY_STDIN=1", held)
		if err == nil || !strings.Contains(out, warning) || !strings.Contains(out, rules) ||
			!strings.Contains(out, "Stopped: nothing was made or changed. Give the copy a namespace of its own in ClusterForge") {
			t.Fatalf("%s: %v\n%s", what, err, out)
		}
		if calls := f.calls(); strings.Contains(calls, " create ") || strings.Contains(calls, " update ") || strings.Contains(calls, "remote") {
			t.Fatalf("%s: something was made, changed or asked after the no:\n%s", what, calls)
		}
		if strings.Contains(out, "s3cret") {
			t.Fatalf("%s: what was typed is printed:\n%s", what, out)
		}
	}

	// Yes goes on, and then asks for the secret.
	f := newFakeServer(t)
	out, err := f.run(script, "y\ns3cret\n", "CF_COPY_STDIN=1", held)
	if err != nil || !strings.Contains(out, warning) || !strings.Contains(f.calls(), "remote create "+name+" ") ||
		!strings.Contains(f.calls(), "--password s3cret ") || !strings.Contains(f.calls(), "prune-job create "+name+"-prune") {
		t.Fatalf("yes: %v\n%s\n%s", err, out, f.calls())
	}
	// From then on the backups in it are those of the copy: no question.
	if out, err = f.run(script, "\n", "CF_COPY_STDIN=1", held); err != nil || strings.Contains(out, "Warning:") || strings.Contains(f.calls(), "/groups") {
		t.Fatalf("again: %v\n%s\n%s", err, out, f.calls())
	}
	// Another namespace for the same copy is not its own yet.
	moved := goodCopy()
	moved.TargetNamespace = "home"
	elsewhere := BuildCopyScript(src, moved, CopyAll, nil).Text
	out, err = f.run(elsewhere, "\n", "CF_COPY_STDIN=1", held)
	if err == nil || !strings.Contains(out, "Warning: namespace home in datastore offsite holds backups already") ||
		strings.Contains(f.calls(), " update ") || strings.Contains(f.calls(), " create ") {
		t.Fatalf("another namespace: %v\n%s\n%s", err, out, f.calls())
	}
	// A name that only looks like the namespace of the job is another one.
	for _, ns := range []string{"clusterforge2", "xclusterforge", "cluster.orge"} {
		moved.TargetNamespace = ns
		if out, err = f.run(BuildCopyScript(src, moved, CopyAll, nil).Text, "\n", "CF_COPY_STDIN=1", held); err == nil || !strings.Contains(out, "Warning: namespace "+ns+" ") {
			t.Fatalf("namespace %s: %v\n%s", ns, err, out)
		}
	}

	// An empty namespace and one that is not there yet ask nothing.
	for what, groups := range map[string]string{"empty": "FAKE_GROUPS=[]", "empty with spaces": "FAKE_GROUPS=[ ]\n", "not there": "FAKE_GROUPS=missing"} {
		f := newFakeServer(t)
		if out, err := f.run(script, "s3cret\n", "CF_COPY_STDIN=1", groups); err != nil || strings.Contains(out, "Warning:") || !strings.Contains(f.calls(), "sync-job create") {
			t.Fatalf("%s: %v\n%s\n%s", what, err, out, f.calls())
		}
	}
}
