package mailrelay

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Het deel van het schema van ntfy (2.14+) dat de scripts gebruiken.
const ntfySchema = `
CREATE TABLE user (id TEXT PRIMARY KEY, tier_id TEXT, user TEXT NOT NULL, pass TEXT NOT NULL,
  role TEXT CHECK (role IN ('anonymous', 'admin', 'user')) NOT NULL, prefs JSON NOT NULL DEFAULT '{}',
  sync_topic TEXT NOT NULL, provisioned INT NOT NULL, created INT NOT NULL, deleted INT);
CREATE UNIQUE INDEX idx_user ON user (user);
CREATE TABLE user_access (user_id TEXT NOT NULL, topic TEXT NOT NULL, read INT NOT NULL, write INT NOT NULL,
  owner_user_id INT, provisioned INT NOT NULL, PRIMARY KEY (user_id, topic),
  FOREIGN KEY (user_id) REFERENCES user (id) ON DELETE CASCADE, FOREIGN KEY (owner_user_id) REFERENCES user (id) ON DELETE CASCADE);
CREATE TABLE user_token (user_id TEXT NOT NULL, token TEXT NOT NULL, label TEXT NOT NULL, last_access INT NOT NULL,
  last_origin TEXT NOT NULL, expires INT NOT NULL, provisioned INT NOT NULL, PRIMARY KEY (user_id, token),
  FOREIGN KEY (user_id) REFERENCES user (id) ON DELETE CASCADE);
CREATE UNIQUE INDEX idx_user_token ON user_token (token);
INSERT INTO user (id, user, pass, role, sync_topic, provisioned, created) VALUES ('u_everyone', '*', '', 'anonymous', '', 0, 1);
`

// Wat ntfy-ctl.sh voorstart op elke node zet (provisioned).
const ntfyProvisioned = `
INSERT INTO user VALUES ('u_%[1]s1', NULL, 'beheer', '$2a$10$adminhash', 'admin', '{}', 'st_1', 1, 1, NULL);
INSERT INTO user VALUES ('u_%[1]s2', NULL, 'clusterforge', '$2a$10$cfhash', 'user', '{}', 'st_2', 1, 1, NULL);
INSERT INTO user VALUES ('u_%[1]s3', NULL, 'read-media', '$2a$10$readhash', 'user', '{}', 'st_3', 1, 1, NULL);
INSERT INTO user_token VALUES ('u_%[1]s2', 'tk_clusterforge00000000000000000', 'ClusterForge', 0, '0.0.0.0', 0, 1);
INSERT INTO user_token VALUES ('u_%[1]s3', 'tk_readmedia000000000000000000000', 'lezen-media', 0, '0.0.0.0', 0, 1);
INSERT INTO user_access VALUES ('u_%[1]s2', '%%', 0, 1, NULL, 1);
INSERT INTO user_access VALUES ('u_%[1]s3', 'clusterforge', 1, 0, NULL, 1);
`

type fakeNode struct {
	dir, db string
	id      uuid.UUID
	host    string
}

func sqliteOrSkip(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 ontbreekt")
	}
}

func newFakeNode(t *testing.T, host, extra string) *fakeNode {
	t.Helper()
	dir := t.TempDir()
	n := &fakeNode{dir: dir, db: filepath.Join(dir, "user.db"), id: uuid.New(), host: host}
	sql := ntfySchema + strings.ReplaceAll(ntfyProvisioned, "%[1]s", host[len(host)-1:]) + extra
	sql = strings.ReplaceAll(sql, "%%", "%")
	n.sql(t, sql)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	// systemctl: cf-ntfy draait; herstarten wordt gelogd.
	if err := os.WriteFile(filepath.Join(dir, "bin", "systemctl"), []byte("#!/bin/sh\necho \"$*\" >> "+filepath.Join(dir, "systemctl.log")+"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cf-server.yml"), []byte("listen-http: \":80\"\nauth-file: \""+n.db+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ntfy.conf"), []byte("ADMIN_USER='beheer'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return n
}

func (n *fakeNode) sql(t *testing.T, q string) string {
	t.Helper()
	cmd := exec.Command("sqlite3", "-batch", n.db)
	cmd.Stdin = strings.NewReader(q)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sqlite3: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func (n *fakeNode) run(t *testing.T, script string) []string {
	t.Helper()
	script = strings.ReplaceAll(script, "/etc/ntfy/cf-server.yml", filepath.Join(n.dir, "cf-server.yml"))
	script = strings.ReplaceAll(script, "/etc/cf-ntfy/ntfy.conf", filepath.Join(n.dir, "ntfy.conf"))
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(), "PATH="+filepath.Join(n.dir, "bin")+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return strings.Split(string(out), "\n")
}

func (n *fakeNode) dump(t *testing.T) nodeAuth {
	t.Helper()
	lines := n.run(t, AuthDumpScript("192.0.2.10"))
	if os.Getenv("CFDBG") != "" {
		t.Log(strings.Join(lines, "\n"))
	}
	a := parseAuth(lines)
	a.NodeID, a.Hostname = n.id, n.host
	if !a.OK {
		t.Fatalf("%s: dump niet gelukt: %s", n.host, a.Error)
	}
	return a
}

func applyPlan(t *testing.T, p authPlan, ns ...*fakeNode) {
	t.Helper()
	for _, n := range ns {
		if o := p.Ops[n.id]; o != nil {
			out := strings.Join(n.run(t, authApplyScript(*o)), "\n")
			if !strings.Contains(out, "CFNTS OK") {
				t.Fatalf("%s: %s", n.host, out)
			}
			if strings.Contains(out, "tk_") {
				t.Fatalf("%s: token in de uitvoer: %s", n.host, out)
			}
		}
	}
}

// Het incident van 13/12: beheer heeft op relay-01 met de hand een token
// "media" gemaakt (en er is een handgemaakte gebruiker); relay-02 en -03
// kennen ze niet. Na de ronde hebben alle drie hetzelfde.
func TestSyncAuthIncident(t *testing.T) {
	sqliteOrSkip(t)
	manual := `
INSERT INTO user_token VALUES ('u_11', 'tk_mediamanual00000000000000wxyz', 'media', 1700000000, '192.168.10.5', 0, 0);
INSERT INTO user VALUES ('u_1x', NULL, 'gsm', '$2a$10$gsmhash', 'user', '{}', 'st_x', 0, 1, NULL);
INSERT INTO user_token VALUES ('u_1x', 'tk_gsmmanual0000000000000000abcd', 'gsm van Morgan', 0, '0.0.0.0', 0, 0);
INSERT INTO user_access VALUES ('u_1x', 'media', 1, 0, NULL, 0);
INSERT INTO user_access VALUES ('u_everyone', 'publiek', 1, 0, NULL, 0);
`
	r1 := newFakeNode(t, "relay-1", manual)
	r2 := newFakeNode(t, "relay-2", "")
	r3 := newFakeNode(t, "relay-3", "")
	// Het VIP staat nu op relay-02 (zoals na de failover).
	a1, a2, a3 := r1.dump(t), r2.dump(t), r3.dump(t)
	a2.VIP = true
	if len(a1.Tokens) != 4 || len(a2.Tokens) != 2 {
		t.Fatalf("tokens: %d %d", len(a1.Tokens), len(a2.Tokens))
	}
	if a1.Fingerprint() == a2.Fingerprint() || a2.Fingerprint() != a3.Fingerprint() {
		t.Fatal("vingerafdrukken")
	}
	p := planAuth([]nodeAuth{a1, a2, a3}, nil)
	if p.Ops[r1.id] != nil {
		t.Fatalf("relay-01 hoeft niets: %+v", p.Ops[r1.id])
	}
	if o := p.Ops[r2.id]; o == nil || len(o.Users) != 1 || len(o.Tokens) != 2 || len(o.Access) != 2 || len(o.DelTokens) != 0 {
		t.Fatalf("relay-02: %+v", o)
	}
	// Het logboek toont alleen de laatste 4 tekens.
	for _, s := range p.Added {
		if strings.Contains(s, "tk_") {
			t.Fatalf("token in het logboek: %s", s)
		}
	}
	applyPlan(t, p, r1, r2, r3)
	b1, b2, b3 := r1.dump(t), r2.dump(t), r3.dump(t)
	if b1.Fingerprint() != b2.Fingerprint() || b2.Fingerprint() != b3.Fingerprint() {
		t.Fatalf("na de ronde niet gelijk: %s %s %s", b1.Fingerprint(), b2.Fingerprint(), b3.Fingerprint())
	}
	if got := r2.sql(t, "SELECT u.user FROM user_token t JOIN user u ON u.id = t.user_id WHERE t.token = 'tk_mediamanual00000000000000wxyz' AND t.provisioned = 0;"); got != "beheer" {
		t.Fatalf("token media op relay-02: %q", got)
	}
	if log, _ := os.ReadFile(filepath.Join(r2.dir, "systemctl.log")); !strings.Contains(string(log), "restart cf-ntfy") {
		t.Fatalf("cf-ntfy niet herstart: %s", log)
	}
	if _, err := os.Stat(r2.db + ".cf-voor-sync"); err != nil {
		t.Fatalf("geen kopie vooraf: %v", err)
	}
	// Tweede ronde: niets meer te doen.
	b2.VIP = true
	if p := planAuth([]nodeAuth{b1, b2, b3}, nil); len(p.Ops) != 0 {
		t.Fatalf("tweede ronde: %+v", p.Ops)
	}
}

// Iemand verwijdert in de webapp (op de VIP-node) een token dat vorige
// ronde overal stond: het verdwijnt overal. Een token dat op een standby
// ontbreekt (nieuwe node) komt er wel bij.
func TestSyncAuthDelete(t *testing.T) {
	sqliteOrSkip(t)
	tok := `INSERT INTO user_token VALUES ('u_%s1', 'tk_weg000000000000000000000000001', 'weg', 0, '0.0.0.0', 0, 0);`
	r1 := newFakeNode(t, "relay-1", "")
	r2 := newFakeNode(t, "relay-2", strings.ReplaceAll(tok, "%s", "2"))
	r3 := newFakeNode(t, "relay-3", strings.ReplaceAll(tok, "%s", "3"))
	// Vorige ronde stond het token overal.
	known := map[string]bool{"T:" + TokenSum("tk_weg000000000000000000000000001"): true}
	a1, a2, a3 := r1.dump(t), r2.dump(t), r3.dump(t)
	a1.VIP = true
	p := planAuth([]nodeAuth{a1, a2, a3}, known)
	if o := p.Ops[r2.id]; o == nil || len(o.DelTokens) != 1 || len(o.Tokens) != 0 {
		t.Fatalf("relay-02: %+v", o)
	}
	applyPlan(t, p, r1, r2, r3)
	if n := r3.sql(t, "SELECT count(*) FROM user_token WHERE token = 'tk_weg000000000000000000000000001';"); n != "0" {
		t.Fatalf("token nog op relay-03: %s", n)
	}
	// Zonder herinnering (server herstart): niets weg, het komt erbij.
	r4 := newFakeNode(t, "relay-4", "")
	r5 := newFakeNode(t, "relay-5", strings.ReplaceAll(tok, "%s", "5"))
	c4, c5 := r4.dump(t), r5.dump(t)
	c4.VIP = true
	p = planAuth([]nodeAuth{c4, c5}, nil)
	if o := p.Ops[r4.id]; o == nil || len(o.Tokens) != 1 {
		t.Fatalf("relay-04: %+v", o)
	}
	if p.Ops[r5.id] != nil {
		t.Fatalf("relay-05: %+v", p.Ops[r5.id])
	}
}

// Wat ClusterForge zet (provisioned) wordt nooit gekopieerd: wijkt het af
// bij gelijke ntfy.conf, dan herstart cf-ntfy; bij een andere ntfy.conf
// vraagt de melding om Toepassen.
func TestSyncAuthProvisioned(t *testing.T) {
	sqliteOrSkip(t)
	r1 := newFakeNode(t, "relay-1", "")
	r2 := newFakeNode(t, "relay-2", "DELETE FROM user_token WHERE token = 'tk_readmedia000000000000000000000';")
	r3 := newFakeNode(t, "relay-3", "DELETE FROM user_token WHERE token = 'tk_readmedia000000000000000000000';")
	if err := os.WriteFile(filepath.Join(r3.dir, "ntfy.conf"), []byte("ADMIN_USER='ander'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a1, a2, a3 := r1.dump(t), r2.dump(t), r3.dump(t)
	a1.VIP = true
	p := planAuth([]nodeAuth{a1, a2, a3}, nil)
	if o := p.Ops[r2.id]; o == nil || !o.Restart || len(o.Tokens) != 0 {
		t.Fatalf("relay-02: %+v", o)
	}
	if p.Ops[r3.id] != nil || len(p.NeedApply) != 1 || p.NeedApply[0] != "relay-3" {
		t.Fatalf("relay-03: %+v %v", p.Ops[r3.id], p.NeedApply)
	}
	script := authApplyScript(*p.Ops[r2.id])
	if strings.Contains(script, "sqlite3 -batch -bail") {
		t.Fatal("alleen herstarten, geen sqlite")
	}
}

func TestParseAuthErrors(t *testing.T) {
	if a := parseAuth([]string{"CFNTA NODB"}); a.OK || a.Error == "" {
		t.Fatalf("%+v", a)
	}
	if a := parseAuth([]string{"CFNTA CONF abc", "CFNTA U|0|6162|user|78"}); a.OK {
		t.Fatal("zonder END is het niet gelezen")
	}
	if Last4("tk_abcdefgh") != "…efgh" || len(TokenSum("x")) != 12 {
		t.Fatal("Last4/TokenSum")
	}
}

func TestAuthNotices(t *testing.T) {
	id := uuid.New()
	s := &Service{status: map[uuid.UUID]NodeStatus{}, auth: map[uuid.UUID]*authState{
		id:         {drift: true, text: "relay-01 10 tokens (abc), relay-02 9 tokens (def)"},
		uuid.New(): {drift: false},
	}}
	n := s.Notices()
	if len(n) != 1 || n[0].Kind != "ntfy" || !strings.Contains(n[0].Text, "relay-02 9 tokens") || !strings.Contains(n[0].Href, id.String()) {
		t.Fatalf("%+v", n)
	}
}
