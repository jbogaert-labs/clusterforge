package templates

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// seaweedNode is een nep-volume-server die tokens echt nakijkt, zoals
// SeaweedFS met security.toml. Een lege sleutel weigert niets.
type seaweedNode struct {
	addr, write, read string
	mu                sync.Mutex
	files             map[string][]byte
	deleted           int
}

func jwt(key, fid string) string {
	b64 := base64.RawURLEncoding
	m := b64.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`)) + "." +
		b64.EncodeToString([]byte(fmt.Sprintf(`{"fid":%q,"exp":%d}`, fid, time.Now().Add(time.Minute).Unix())))
	h := hmac.New(sha256.New, []byte(key))
	h.Write([]byte(m))
	return m + "." + b64.EncodeToString(h.Sum(nil))
}

func jwtOK(r *http.Request, key, fid string) bool {
	if key == "" {
		return true
	}
	p := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "BEARER "), ".")
	if len(p) != 3 {
		return false
	}
	h := hmac.New(sha256.New, []byte(key))
	h.Write([]byte(p[0] + "." + p[1]))
	if p[2] != base64.RawURLEncoding.EncodeToString(h.Sum(nil)) {
		return false
	}
	body, err := base64.RawURLEncoding.DecodeString(p[1])
	var c struct {
		Fid string
		Exp int64
	}
	return err == nil && json.Unmarshal(body, &c) == nil && c.Fid == fid && c.Exp > time.Now().Unix()
}

func (n *seaweedNode) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n.mu.Lock()
	defer n.mu.Unlock()
	fid := strings.TrimPrefix(r.URL.Path, "/")
	key := n.write
	if r.Method == http.MethodGet {
		key = n.read
	}
	if !jwtOK(r, key, fid) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"wrong jwt"}`)
		return
	}
	switch r.Method {
	case http.MethodPost:
		f, _, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		n.files[fid], _ = io.ReadAll(f)
		w.WriteHeader(http.StatusCreated)
	case http.MethodDelete:
		delete(n.files, fid)
		n.deleted++
		w.WriteHeader(http.StatusAccepted)
	default:
		b, ok := n.files[fid]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(b)
	}
}

func seaweedScript(t *testing.T) (script, security string) {
	t.Helper()
	for _, prog := range []string{"curl", "sha256sum", "base64", "awk"} {
		if _, err := exec.LookPath(prog); err != nil {
			t.Skip(prog + " staat niet op deze machine")
		}
	}
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	dir := t.TempDir()
	script, security = filepath.Join(dir, "platform-seaweed.sh"), filepath.Join(dir, "security.toml")
	must(t, os.WriteFile(script, []byte(files["/usr/local/lib/clusterforge/platform-seaweed.sh"]), 0o755))
	must(t, os.WriteFile(security, []byte(files["/etc/seaweedfs/security.toml"]), 0o600))
	if _, err := exec.LookPath("shellcheck"); err == nil {
		if out, err := exec.Command("shellcheck", "-s", "sh", "-S", "warning", script).CombinedOutput(); err != nil {
			t.Errorf("shellcheck: %s", out)
		}
	}
	return script, security
}

func tomlKey(t *testing.T, security, section string) string {
	t.Helper()
	b, err := os.ReadFile(security)
	must(t, err)
	_, rest, ok := strings.Cut(string(b), "["+section+"]\nkey = \"")
	key, _, ok2 := strings.Cut(rest, `"`)
	if !ok || !ok2 || len(key) != 64 {
		t.Fatalf("geen sleutel %s", section)
	}
	return key
}

// TestSeaweedTour (storing 22/12): een node bleef zonder of met een oude
// sleutel draaien en de andere weigerden hem met 401 "wrong jwt", terwijl
// alles op healthy stond. De rondgang schrijft, leest en wist echt en noemt de
// node waarop het misgaat.
func TestSeaweedTour(t *testing.T) {
	script, security := seaweedScript(t)
	write, read := tomlKey(t, security, "jwt.signing"), tomlKey(t, security, "jwt.signing.read")

	// Drie nodes op dezelfde poort, elk op een eigen adres van localhost.
	var nodes []*seaweedNode
	port := ""
	for i := 1; i <= 3; i++ {
		n := &seaweedNode{addr: fmt.Sprintf("127.0.0.%d", 10+i), files: map[string][]byte{}}
		l, err := net.Listen("tcp", net.JoinHostPort(n.addr, port))
		if err != nil && port == "" {
			l, err = net.Listen("tcp", n.addr+":0")
		}
		if err != nil {
			t.Skipf("geen tweede adres op localhost: %v", err)
		}
		_, port, _ = net.SplitHostPort(l.Addr().String())
		srv := &http.Server{Handler: n, ReadHeaderTimeout: time.Second}
		go func() { _ = srv.Serve(l) }()
		t.Cleanup(func() { _ = srv.Close() })
		nodes = append(nodes, n)
	}
	leader, assignErr := write, ""
	registered := map[string]bool{}
	// The handlers run on goroutines of the HTTP servers; the test changes
	// their state between runs. masterMu guards the master's state, n.mu
	// that of a volume server; locked takes all of them.
	var masterMu sync.Mutex
	locked := func(f func()) {
		masterMu.Lock()
		defer masterMu.Unlock()
		for _, n := range nodes {
			n.mu.Lock()
			defer n.mu.Unlock()
		}
		f()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/dir/status", func(w http.ResponseWriter, _ *http.Request) {
		masterMu.Lock()
		defer masterMu.Unlock()
		for _, n := range nodes {
			if registered[n.addr] {
				_, _ = fmt.Fprintf(w, `{"Url":"%s:%s"}`, n.addr, port)
			}
		}
	})
	mux.HandleFunc("/dir/assign", func(w http.ResponseWriter, r *http.Request) {
		masterMu.Lock()
		defer masterMu.Unlock()
		if assignErr != "" {
			w.WriteHeader(http.StatusNotAcceptable)
			_, _ = fmt.Fprintf(w, `{"error":%q}`, assignErr)
			return
		}
		fid := "3,01" + strings.ReplaceAll(strings.Split(r.URL.Query().Get("dataNode"), ":")[0], ".", "")
		if leader != "" {
			w.Header().Set("Authorization", "BEARER "+jwt(leader, fid))
		}
		_, _ = fmt.Fprintf(w, `{"fid":%q,"url":"x","count":1}`, fid)
	})
	ml, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	ms := &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}
	go func() { _ = ms.Serve(ml) }()
	t.Cleanup(func() { _ = ms.Close() })

	reset := func() {
		locked(func() {
			leader, assignErr = write, ""
			for _, n := range nodes {
				n.write, n.read, n.files, n.deleted = write, read, map[string][]byte{}, 0
				registered[n.addr] = true
			}
		})
	}
	run := func() (string, error) {
		cmd := exec.Command("/bin/sh", script, "rondgang")
		cmd.Env = append(os.Environ(), "CF_WACHT=0", "CF_SECURITY="+security, "CF_MASTER="+ml.Addr().String(), "CF_FILER=127.0.0.1:1",
			"CF_ACTIEF="+filepath.Join(t.TempDir(), "nee"), "CF_VOLUME_POORT="+port,
			"CF_NODES="+nodes[0].addr+" "+nodes[1].addr+" "+nodes[2].addr)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	reset()
	if out, err := run(); err != nil || strings.Count(out, "schrijven, lezen en opruimen gelukt") != 3 {
		t.Fatalf("gezond cluster: %v\n%s", err, out)
	}
	locked(func() {
		for _, n := range nodes {
			if len(n.files) != 0 || n.deleted != 1 {
				t.Errorf("%s: niet opgeruimd: %d bestanden, %d gewist", n.addr, len(n.files), n.deleted)
			}
		}
	})
	bad := nodes[2]
	for name, tc := range map[string]struct {
		set  func()
		want []string
	}{
		"oude sleutel":          {func() { bad.write, bad.read = "oud", "oud" }, []string{bad.addr, "401", "wrong jwt"}},
		"zonder sleutel":        {func() { bad.write, bad.read = "", "" }, []string{bad.addr, "zonder de sleutel"}},
		"alleen lezen weigert":  {func() { bad.read = "oud" }, []string{"lezen op " + bad.addr + " mislukt", "401"}},
		"leider zonder sleutel": {func() { leader = "" }, []string{"de leider van de masters geeft geen token"}},
		"niet aangemeld":        {func() { delete(registered, bad.addr) }, []string{bad.addr + " is niet aangemeld"}},
		"vol en oude sleutel": {func() { assignErr = "No writable volumes"; bad.read = "oud" },
			[]string{"lezen op " + bad.addr + " mislukt", "401"}},
	} {
		reset()
		locked(tc.set)
		out, err := run()
		if err == nil {
			t.Errorf("%s: de controle slaagt\n%s", name, out)
		}
		for _, w := range tc.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: mist %q in\n%s", name, w, out)
			}
		}
	}
	// Een volle schijf is geen storing tussen de nodes.
	reset()
	locked(func() { assignErr = "failed to find writable volumes for collection" })
	if out, err := run(); err != nil || strings.Count(out, "alleen de toegang is gecontroleerd") != 3 {
		t.Errorf("volle schijf: %v\n%s", err, out)
	}
}

// TestSeaweedCurrent (storing 22/12): na een nieuwe security.toml draaide
// SeaweedFS op één node door met de oude. actueel herstart hem, en faalt als
// de herstart niet komt.
func TestSeaweedCurrent(t *testing.T) {
	script, security := seaweedScript(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	must(t, os.MkdirAll(bin, 0o755))
	at := func(name string, ago time.Duration) {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(time.Now().Add(-ago).UTC().Format("2006-01-02 15:04:05")+" UTC\n"), 0o644))
	}
	for name, body := range map[string]string{
		// show -p ExecMainStartTimestamp --value <unit>, is-active, restart.
		"systemctl": `case "$1" in
is-active) [ -f "$D/$3" ];;
show) case "$*" in *ExecMainStart*) cat "$D/$5";; esac;;
restart) echo "$3" >> "$D/log"; [ -f "$D/kapot" ] && exit 0
  for u in cf-seaweedfs cf-platform-mount master volume filer; do
    [ "$3" = cf-platform-mount ] && [ "$u" != cf-platform-mount ] && continue
    [ -f "$D/$u" ] && date -u '+%F %T UTC' > "$D/$u"
  done; exit 0;;
esac`,
		"docker": `case "$1" in
ps) for s in master volume filer; do case "$*" in *service=$s*) [ -f "$D/$s" ] && echo "$s";; esac; done; exit 0;;
inspect) cat "$D/$4";;
esac`,
		"curl": `case "$*" in *http_code*) printf 200;; *) echo '{"Leader":"10.0.0.1:9333"}';; esac`,
	} {
		must(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755))
	}
	run := func(args ...string) (string, string, error) {
		_ = os.Remove(filepath.Join(dir, "log"))
		cmd := exec.Command("/bin/sh", append([]string{script, "actueel"}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "D="+dir, "CF_WACHT=1", "CF_SECURITY="+security, "CF_CONFIG="+security,
			"CF_MOUNT_CONFIG="+security, "CF_WEED="+filepath.Join(dir, "geen"), "CF_ACTIEF="+dir)
		out, err := cmd.CombinedOutput()
		log, _ := os.ReadFile(filepath.Join(dir, "log"))
		return string(out), string(log), err
	}
	all := func(ago time.Duration) {
		for _, u := range []string{"cf-seaweedfs", "cf-platform-mount", "master", "volume", "filer"} {
			at(u, ago)
		}
	}
	old := time.Now().Add(-time.Hour)
	must(t, os.Chtimes(security, old, old))

	all(30 * time.Minute)
	if out, log, err := run("--check"); err != nil || log != "" {
		t.Fatalf("al herstart: %v %s %s", err, out, log)
	}
	// De unit, één container of alleen de mount draait van voor de wijziging.
	for _, stale := range []string{"cf-seaweedfs", "volume", "cf-platform-mount"} {
		all(30 * time.Minute)
		at(stale, 2*time.Hour)
		if _, _, err := run("--check"); err == nil {
			t.Errorf("%s draait nog op de oude configuratie en de controle slaagt", stale)
		}
		want := "cf-seaweedfs\n"
		if stale == "cf-platform-mount" {
			want = "cf-platform-mount\n"
		}
		if out, log, err := run(); err != nil || log != want {
			t.Errorf("%s: %v herstart %q\n%s", stale, err, log, out)
		}
	}
	// De herstart komt niet: rood, met wat er mis is.
	all(2 * time.Hour)
	must(t, os.WriteFile(filepath.Join(dir, "kapot"), nil, 0o644))
	if out, _, err := run(); err == nil || !strings.Contains(out, "cf-seaweedfs is niet herstart") {
		t.Errorf("zonder herstart: %v\n%s", err, out)
	}
	// Een container die niet draait telt ook.
	all(30 * time.Minute)
	must(t, os.Remove(filepath.Join(dir, "master")))
	if out, _, err := run(); err == nil || !strings.Contains(out, "draait niet: master") {
		t.Errorf("zonder master: %v\n%s", err, out)
	}
}

// TestSeaweedVerifySteps: de template neemt de controles op, op de juiste
// plaats.
func TestSeaweedVerifySteps(t *testing.T) {
	tpl, c := mpContext(t, nil)
	steps, err := tpl.Steps("node", c)
	must(t, err)
	var verifies []string
	tour := false
	for _, s := range steps {
		verifies = append(verifies, s.Verifies...)
		if s.Command != nil && strings.HasSuffix(s.Command.Run, "platform-seaweed.sh rondgang") {
			tour = s.AfterAll
		}
	}
	if strings.Join(verifies, ",") != "cf-seaweedfs,cf-platform-mount" || !tour {
		t.Fatalf("verifies %v, rondgang na alle nodes %v", verifies, tour)
	}
}
