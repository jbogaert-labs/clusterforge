package configbackup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// fakeBus is een node met bestanden.
type fakeBus struct {
	files        map[string]string
	paths        []string
	restored     []protocol.ConfigFile
	writes       []protocol.ConfigBackupRequest
	failValidate bool
}

func (b *fakeBus) ConfigBackup(_ context.Context, _ uuid.UUID, req protocol.ConfigBackupRequest) (protocol.ConfigBackupResponse, error) {
	switch req.Op {
	case protocol.ConfigBackupOpCollect:
		b.paths = req.Paths
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		var names []string
		for p := range b.files {
			names = append(names, p)
		}
		slices.Sort(names)
		for _, p := range names {
			d := b.files[p]
			_ = tw.WriteHeader(&tar.Header{Name: strings.TrimPrefix(p, "/"), Mode: 0o644, Size: int64(len(d)), Typeflag: tar.TypeReg, ModTime: time.Now()})
			_, _ = tw.Write([]byte(d))
		}
		_ = tw.Close()
		_ = gz.Close()
		return protocol.ConfigBackupResponse{Archive: buf.Bytes(), Files: len(names)}, nil
	case protocol.ConfigBackupOpRestore:
		b.restored = append(b.restored, req.Files...)
		var out protocol.ConfigBackupResponse
		for _, f := range req.Files {
			b.files[f.Path] = string(f.Data)
			out.Restored = append(out.Restored, protocol.ConfigRestored{Path: f.Path, Saved: "/var/lib/clusterforge/configbackup/x" + f.Path})
		}
		return out, nil
	case protocol.ConfigOpRead:
		d, ok := b.files[req.Paths[0]]
		st := protocol.ConfigFileState{Path: req.Paths[0], Exists: ok}
		if ok {
			st.Data, st.SHA256, st.Mode = []byte(d), shaHex(d), 0o644
		}
		return protocol.ConfigBackupResponse{File: &st}, nil
	case protocol.ConfigOpWrite:
		f := req.Files[0]
		cur, ok := b.files[f.Path]
		if (req.Expect == "none" && ok) || (req.Expect != "none" && req.Expect != shaHex(cur)) {
			return protocol.ConfigBackupResponse{Error: "intussen veranderd"}, nil
		}
		b.writes = append(b.writes, req)
		if b.failValidate {
			return protocol.ConfigBackupResponse{Error: "controle faalde; de vorige inhoud staat terug", RolledBack: true, Output: "nginx: [emerg]"}, nil
		}
		b.files[f.Path] = string(f.Data)
		return protocol.ConfigBackupResponse{Reloaded: req.Reload != "", Output: "syntax is ok",
			Restored: []protocol.ConfigRestored{{Path: f.Path, Saved: "/var/lib/clusterforge/configbackup/x" + f.Path}}}, nil
	}
	return protocol.ConfigBackupResponse{Error: "onbekend"}, nil
}

func shaHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func newTestService(t *testing.T, bus Bus) (*Service, uuid.UUID) {
	t.Helper()
	pool := storetest.DB(t)
	log := slog.New(slog.DiscardHandler)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, events.NewWriter(store.New(pool), log), bus, box, log)
	var id uuid.UUID
	ctx := context.Background()
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('pve1') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', '{"proxmox":{"node":"pve1"}}', now())`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO agents (id, node_id, nkey_public, protocol_version) VALUES (gen_random_uuid(), $1, 'UPVE1', $2)`, id, protocol.ConfigEditSince); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, id); err != nil {
		t.Fatal(err)
	}
	return s, id
}

func TestNodeBackupDiffRestore(t *testing.T) {
	bus := &fakeBus{files: map[string]string{
		"/etc/network/interfaces":   "auto vmbr0\niface vmbr0 inet static\n\taddress 192.168.10.5/24\n",
		"/etc/pve/storage.cfg":      "pbs: backup\n\tpassword hunter2\n",
		"/etc/pve/priv/authkey.key": "-----BEGIN PRIVATE KEY-----\ngeheim\n",
	}}
	s, id := newTestService(t, bus)
	ctx := context.Background()
	actor := events.System()

	v1, isNew, err := s.BackupNode(ctx, actor, id, "met de hand")
	if err != nil || !isNew || v1.Files != 3 {
		t.Fatalf("eerste back-up: %v %v %+v", err, isNew, v1)
	}
	if !slices.Contains(bus.paths, "/etc/pve") || !slices.Contains(bus.paths, "/etc/network/interfaces") {
		t.Fatalf("paden van een Proxmox-host: %v", bus.paths)
	}
	// Ongewijzigd: geen nieuwe versie.
	if _, isNew, err := s.BackupNode(ctx, actor, id, "gepland"); err != nil || isNew {
		t.Fatalf("ongewijzigd gaf een nieuwe versie (%v)", err)
	}
	bus.files["/etc/network/interfaces"] = "auto vmbr0\niface vmbr0 inet static\n\taddress 192.168.10.6/24\n"
	bus.files["/etc/pve/storage.cfg"] = "pbs: backup\n\tpassword nieuwgeheim\n"
	bus.files["/etc/pve/priv/authkey.key"] = "-----BEGIN PRIVATE KEY-----\nanders\n"
	v2, isNew, err := s.BackupNode(ctx, actor, id, "gepland")
	if err != nil || !isNew {
		t.Fatalf("gewijzigd: %v %v", err, isNew)
	}
	d, err := s.Diff(ctx, v2.ID, nil)
	if err != nil || d.From == nil || d.From.ID != v1.ID || len(d.Files) != 3 {
		t.Fatalf("diff: %v %+v", err, d)
	}
	for _, f := range d.Files {
		switch f.Path {
		case "/etc/network/interfaces":
			if !strings.Contains(f.Diff, "+\taddress 192.168.10.6/24") || f.Changed != 1 {
				t.Errorf("interfaces-diff %q", f.Diff)
			}
		case "/etc/pve/storage.cfg":
			if strings.Contains(f.Diff, "hunter2") || strings.Contains(f.Diff, "nieuwgeheim") || f.Status != "meta" && f.Status != "changed" {
				t.Errorf("wachtwoord niet gemaskeerd: %q (%s)", f.Diff, f.Status)
			}
		case "/etc/pve/priv/authkey.key":
			if !f.Secret || f.Diff != "" {
				t.Errorf("sleutel getoond: %+v", f)
			}
		}
	}
	fv, err := s.File(ctx, v1.ID, "/etc/pve/storage.cfg")
	if err != nil || strings.Contains(fv.Text, "hunter2") || !strings.Contains(fv.Text, "password ***") {
		t.Fatalf("bestand bekijken: %v %q", err, fv.Text)
	}

	// Terugzetten: eerst een vastgezette versie van nu, dan het bestand.
	res, err := s.RestoreNode(ctx, actor, v1.ID, []string{"/etc/network/interfaces"})
	if err != nil || res.Before == nil || !res.Before.Pinned || len(res.Restored) != 1 || !strings.Contains(res.Message, "ifreload") {
		t.Fatalf("terugzetten: %v %+v", err, res)
	}
	if len(bus.restored) != 1 || !strings.Contains(string(bus.restored[0].Data), "192.168.10.5") {
		t.Fatalf("teruggezet: %+v", bus.restored)
	}
	if _, err := s.RestoreNode(ctx, actor, v1.ID, []string{"/etc/niet-er"}); err == nil {
		t.Fatal("onbekend pad niet geweigerd")
	}

	// Bewaren: Keep 1 laat de vastgezette staan.
	st := DefaultSettings()
	st.Keep = 1
	if _, err := s.SetSettings(ctx, actor, nil, st); err != nil {
		t.Fatal(err)
	}
	bus.files["/etc/hosts"] = "127.0.0.1 localhost\n"
	if _, _, err := s.BackupNode(ctx, actor, id, "gepland"); err != nil {
		t.Fatal(err)
	}
	vs, err := s.Versions(ctx, &id, nil)
	if err != nil {
		t.Fatal(err)
	}
	pinned := 0
	for _, v := range vs {
		if v.Pinned {
			pinned++
		}
	}
	if len(vs) != 2 || pinned != 1 {
		t.Fatalf("na opruimen %d versies, %d vast", len(vs), pinned)
	}

	// Download geeft de tar.gz.
	name, _, data, err := s.Download(ctx, actor, vs[0].ID, "")
	if err != nil || !strings.HasPrefix(name, "config-pve1-") || !strings.HasSuffix(name, ".tar.gz") || len(data) == 0 {
		t.Fatalf("download %q %v", name, err)
	}
}

func TestSettingsValidate(t *testing.T) {
	st := DefaultSettings()
	if err := st.validate(); err != nil {
		t.Fatal(err)
	}
	st.LinuxPaths = append(st.LinuxPaths, "/var/lib/mysql")
	if err := st.validate(); err == nil {
		t.Fatal("pad buiten /etc niet geweigerd")
	}
	st = DefaultSettings()
	st.ProxmoxPaths = []string{"/etc/shadow"}
	if err := st.validate(); err == nil {
		t.Fatal("/etc/shadow niet geweigerd")
	}
}

func TestDue(t *testing.T) {
	st := DefaultSettings()
	now := time.Now()
	ago := func(h float64) *time.Time { t := now.Add(-time.Duration(h * float64(time.Hour))); return &t }
	cases := []struct {
		last, tried *time.Time
		failing     bool
		want        bool
	}{
		{nil, nil, false, true},
		{ago(2), ago(2), false, false},
		{ago(25), ago(25), false, true},
		{ago(30), ago(0.5), true, false},
		{ago(30), ago(1.5), true, true},
	}
	for i, c := range cases {
		if got := due(st, c.last, c.tried, c.failing, now); got != c.want {
			t.Errorf("geval %d: %v, wil %v", i, got, c.want)
		}
	}
	st.EveryHours = 0
	if due(st, nil, nil, false, now) {
		t.Error("0 = alleen met de hand")
	}
}

const opnXML = `<?xml version="1.0"?>
<opnsense>
  <system><hostname>fw1</hostname><domain>lan</domain>
    <user><name>root</name><password>$2y$10$abc</password></user>
  </system>
  <revision><username>root@192.168.90.10</username><time>1765180000.1234</time><description>test</description></revision>
</opnsense>
`

type fakeOPN struct {
	config   string
	history  []OPNHistoryItem
	reverted string
	rebooted bool
}

func (f *fakeOPN) Test(context.Context) error                        { return nil }
func (f *fakeOPN) Download(context.Context) ([]byte, error)          { return []byte(f.config), nil }
func (f *fakeOPN) History(context.Context) ([]OPNHistoryItem, error) { return f.history, nil }
func (f *fakeOPN) Revert(_ context.Context, id string) error         { f.reverted = id; return nil }
func (f *fakeOPN) Reboot(context.Context) error                      { f.rebooted = true; return nil }

func TestOPNsenseAPI(t *testing.T) {
	s, _ := newTestService(t, &fakeBus{})
	opn := &fakeOPN{config: opnXML}
	var gotKey, gotSecret string
	s.NewOPN = func(_ string, _ bool, k, sec string) (OPNClient, error) { gotKey, gotSecret = k, sec; return opn, nil }
	ctx := context.Background()
	actor := events.System()
	f, err := s.SaveFirewall(ctx, actor, nil, FirewallInput{Name: "fw1", URL: "https://192.168.10.1/", Key: "k1", Secret: "s1", Enabled: true})
	if err != nil || f.URL != "https://192.168.10.1" {
		t.Fatalf("toevoegen: %v %+v", err, f)
	}
	// Wijzigen zonder sleutel houdt de oude.
	if _, err := s.SaveFirewall(ctx, actor, &f.ID, FirewallInput{Name: "fw1", URL: "https://192.168.10.1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	v1, isNew, err := s.BackupOPN(ctx, actor, f.ID, "met de hand")
	if err != nil || !isNew || gotKey != "k1" || gotSecret != "s1" || v1.Manifest.OPNsense == nil || v1.Manifest.OPNsense.Hostname != "fw1.lan" {
		t.Fatalf("back-up: %v %v %q %+v", err, isNew, gotKey, v1.Manifest.OPNsense)
	}
	if _, isNew, _ := s.BackupOPN(ctx, actor, f.ID, "gepland"); isNew {
		t.Fatal("zelfde config.xml gaf een nieuwe versie")
	}
	opn.config = strings.Replace(opnXML, "1765180000.1234", "1765190000.5", 1)
	v2, isNew, err := s.BackupOPN(ctx, actor, f.ID, "gepland")
	if err != nil || !isNew {
		t.Fatal("nieuwe revisie gaf geen versie")
	}
	d, err := s.Diff(ctx, v2.ID, nil)
	if err != nil || len(d.Files) != 1 || strings.Contains(d.Files[0].Diff, "$2y$") {
		t.Fatalf("diff %v %+v", err, d.Files)
	}

	// Terugzetten via de API: zoek de versie in de geschiedenis.
	opn.history = []OPNHistoryItem{{ID: "config-1765180000.1234.xml", Time: "1765180000.1234"}}
	res, err := s.RestoreOPNHistory(ctx, actor, v1.ID, true)
	if err != nil || opn.reverted != "config-1765180000.1234.xml" || !opn.rebooted || res.Before == nil {
		t.Fatalf("revert: %v %q %+v", err, opn.reverted, res)
	}
	opn.history = nil
	if _, err := s.RestoreOPNHistory(ctx, actor, v1.ID, false); err == nil {
		t.Fatal("versie buiten de geschiedenis niet geweigerd")
	}

	// Versleutelde export: downloaden en weer inlezen.
	_, _, enc, err := s.Download(ctx, actor, v1.ID, "een-lang-wachtwoord")
	if err != nil || !bytes.Contains(enc, []byte(opnEncBegin)) || bytes.Contains(enc, []byte("<opnsense>")) {
		t.Fatalf("versleuteld downloaden: %v", err)
	}
	if _, _, err := s.ImportOPN(ctx, actor, f.ID, enc, "fout-wachtwoord"); err == nil {
		t.Fatal("fout wachtwoord niet geweigerd")
	}
	if _, isNew, err := s.ImportOPN(ctx, actor, f.ID, enc, "een-lang-wachtwoord"); err != nil || !isNew {
		t.Fatalf("inlezen: %v %v", err, isNew)
	}
	if err := s.DeleteFirewall(ctx, actor, f.ID); err != nil {
		t.Fatal(err)
	}
}

func TestOPNConfigChecks(t *testing.T) {
	if _, err := ParseOPNConfig([]byte(`<?xml version="1.0"?><!DOCTYPE x [<!ENTITY a "b">]><opnsense/>`)); err == nil {
		t.Error("DOCTYPE niet geweigerd")
	}
	if _, err := ParseOPNConfig([]byte(`<pfsense></pfsense>`)); err == nil {
		t.Error("andere wortel niet geweigerd")
	}
	info, err := ParseOPNConfig([]byte(opnXML))
	if err != nil || info.RevisionTime != "1765180000.1234" || info.RevisionUser != "root@192.168.90.10" || info.RevisionAt == "" {
		t.Fatalf("%v %+v", err, info)
	}
	enc, err := EncryptOPN([]byte(opnXML), "wachtwoord1")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := DecryptOPN(enc, "wachtwoord1")
	if err != nil || string(plain) != opnXML {
		t.Fatalf("rond: %v", err)
	}
	if m := Mask(opnXML); strings.Contains(m, "$2y$10$abc") || !strings.Contains(m, "<password>***</password>") {
		t.Fatalf("masker: %s", m)
	}
}

// TestWebRestore speelt de webinterface van OPNsense na.
func TestWebRestore(t *testing.T) {
	var got []byte
	loggedIn := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/" && r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `<form><input type="hidden" name="abcdefTOKEN" value="tok123456789"/><input name="usernamefld"></form>`)
		case r.URL.Path == "/" && r.Method == http.MethodPost:
			_ = r.ParseForm()
			if r.Form.Get("usernamefld") != "root" || r.Form.Get("passwordfld") != "pw" || r.Form.Get("abcdefTOKEN") != "tok123456789" {
				_, _ = io.WriteString(w, "login fout")
				return
			}
			loggedIn = true
			http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "s"})
			http.Redirect(w, r, "/", http.StatusFound)
		case r.URL.Path == "/diag_backup.php" && r.Method == http.MethodGet:
			if !loggedIn {
				_, _ = io.WriteString(w, `<input name="usernamefld">`)
				return
			}
			_, _ = io.WriteString(w, `<script>xhr.setRequestHeader("X-CSRFToken", "hdr123456789");</script>`)
		case r.URL.Path == "/diag_backup.php" && r.Method == http.MethodPost:
			if r.Header.Get("X-CSRFToken") != "hdr123456789" {
				_, _ = io.WriteString(w, `<div class="alert alert-danger">CSRF</div>`)
				return
			}
			f, _, err := r.FormFile("conffile")
			if err != nil {
				t.Error(err)
				return
			}
			got, _ = io.ReadAll(f)
			_, _ = io.WriteString(w, `<div class="alert alert-info">The configuration area has been restored.</div>`)
		}
	}))
	defer srv.Close()
	msg, err := WebRestore(context.Background(), srv.URL, false, "root", "pw", []byte(opnXML), false)
	if err != nil || !strings.Contains(msg, "restored") || string(got) != opnXML {
		t.Fatalf("%v %q", err, msg)
	}
	if _, err := WebRestore(context.Background(), srv.URL, false, "root", "fout", []byte(opnXML), false); err == nil || strings.Contains(err.Error(), "fout") && strings.Contains(err.Error(), "pw") {
		t.Fatalf("foute login: %v", err)
	}
}

// busyBus takes the free connection of the pool while a backup runs, as
// other work on the server does.
type busyBus struct {
	*fakeBus
	during func()
}

func (b *busyBus) ConfigBackup(ctx context.Context, node uuid.UUID, req protocol.ConfigBackupRequest) (protocol.ConfigBackupResponse, error) {
	b.during()
	return b.fakeBus.ConfigBackup(ctx, node, req)
}

// The lock of the scheduled backup is gone after the round, whatever else
// uses the pool; or no server would make a scheduled backup any more.
func TestTickReleasesLock(t *testing.T) {
	bus := &busyBus{fakeBus: &fakeBus{files: map[string]string{"/etc/network/interfaces": "x\n"}}}
	s, _ := newTestService(t, bus)
	ctx := context.Background()
	locks := func() (n int) {
		t.Helper()
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND granted
			AND objid::bigint = hashtext('configbackup')::bigint & 4294967295
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	calls, held := 0, 0
	bus.during = func() {
		calls++
		held = locks()
		for range 2 {
			c, err := s.pool.Acquire(ctx)
			if err != nil {
				t.Error(err)
				return
			}
			t.Cleanup(c.Release)
		}
	}
	s.tick(ctx)
	if calls == 0 || held != 1 {
		t.Fatalf("%d calls to the node, %d locks during the backup", calls, held)
	}
	if n := locks(); n != 0 {
		t.Fatalf("%d locks left after the round", n)
	}
}
