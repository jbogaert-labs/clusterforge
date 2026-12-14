package mailrelay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Gebruikers, tokens en rechten van ntfy gelijk op elke node van de
// Postfix-relay (bug 13/12: na een failover van relay-01 naar relay-02
// kende relay-02 het leestoken van media niet).
//
// Wat ClusterForge zelf zet (ntfy_user, clusterforge, app-<naam>,
// read-<naam>) komt via NTFY_AUTH_* uit ntfy.conf en is op elke node gelijk
// zolang die dezelfde ntfy.conf heeft. Wat iemand met de hand maakt (in de
// webapp van ntfy of met "ntfy token add") komt alleen in de user.db van de
// node waar het gebeurde. Deze lus leest de user.db van elke node, vergelijkt
// en zet wat met de hand gemaakt is op elke node:
//
//   - erbij: wat op één node staat en op een andere niet, komt overal
//     (eerst de versie van de VIP-node);
//   - weg: wat bij de vorige ronde op alle nodes stond en nu op de VIP-node
//     verdwenen is, verdwijnt overal (iemand verwijderde het in de webapp);
//   - wat ClusterForge zelf zet (provisioned) blijft van ntfy-ctl.sh: wijkt
//     het af terwijl ntfy.conf gelijk is, dan herstart cf-ntfy op die node
//     (voorstart zet het opnieuw), anders vraagt de melding om Toepassen.
//
// Tokens en wachtwoord-hashes komen nooit in het logboek, een melding of de
// API: daar staan alleen de gebruiker en de laatste 4 tekens.

// AuthDumpScript leest de user.db van ntfy op een node. De uitvoer heeft
// de tokens en hashes van die node zelf (alleen in het geheugen van de
// server, nooit in het logboek). vip is het adres van het VIP.
func AuthDumpScript(vip string) string {
	return `set -u
DB=/var/lib/ntfy/user.db
f=/etc/ntfy/cf-server.yml
if [ -r "$f" ]; then
  d=$(sed -n 's/^auth-file:[[:space:]]*"\{0,1\}\([^"]*\)"\{0,1\}[[:space:]]*$/\1/p' "$f" | head -n 1)
  [ -n "$d" ] && DB=$d
fi
if [ ! -s "$DB" ]; then echo "CFNTA NODB"; exit 0; fi
if ! command -v sqlite3 >/dev/null 2>&1; then
  DEBIAN_FRONTEND=noninteractive apt-get install -y -q sqlite3 >/dev/null 2>&1 || { echo "CFNTA NOSQLITE"; exit 0; }
fi
# sqlite3 draait als root: -wal/-shm die het aanmaakt, terug naar de
# eigenaar van de user.db (ntfy), anders kan ntfy niet meer schrijven.
o=$(stat -c %u:%g "$DB" 2>/dev/null)
own() { [ -n "$o" ] && chown "$o" "$DB-wal" "$DB-shm" 2>/dev/null; return 0; }
c=$(cat /etc/cf-ntfy/ntfy.conf 2>/dev/null | sha256sum | cut -c1-12)
echo "CFNTA CONF $c"
if ip -o addr show 2>/dev/null | grep -q " ` + vip + `/"; then echo "CFNTA VIP"; fi
sqlite3 -readonly -batch -noheader -cmd '.timeout 10000' "$DB" "
SELECT 'CFNTA U|'||provisioned||'|'||hex(user)||'|'||role||'|'||hex(pass) FROM user
 WHERE deleted IS NULL AND id <> 'u_everyone' ORDER BY user;
SELECT 'CFNTA T|'||t.provisioned||'|'||hex(u.user)||'|'||hex(t.token)||'|'||hex(t.label)||'|'||t.last_access||'|'||hex(t.last_origin)||'|'||t.expires
 FROM user_token t JOIN user u ON u.id = t.user_id WHERE u.deleted IS NULL ORDER BY t.token;
SELECT 'CFNTA A|'||a.provisioned||'|'||hex(u.user)||'|'||hex(a.topic)||'|'||a.read||'|'||a.write||'|'||hex(coalesce(o.user, ''))
 FROM user_access a JOIN user u ON u.id = a.user_id LEFT JOIN user o ON o.id = a.owner_user_id ORDER BY u.user, a.topic;
" || { own; echo "CFNTA ERR sqlite3 kon de user.db niet lezen"; exit 0; }
own
echo "CFNTA END"
`
}

type authUser struct {
	Prov       bool
	Name, Role string
	Pass       string
}

type authToken struct {
	Prov                bool
	User, Token, Label  string
	LastAccess, Expires int64
	LastOrigin          string
}

type authAccess struct {
	Prov               bool
	User, Topic, Owner string
	Read, Write        bool
}

// nodeAuth is de user.db van één node.
type nodeAuth struct {
	NodeID   uuid.UUID
	Hostname string
	// OK: de user.db is helemaal gelezen.
	OK    bool
	Error string
	VIP   bool
	Conf  string
	Users map[string]authUser
	// Tokens per tokenwaarde.
	Tokens map[string]authToken
	// Access per gebruiker + "\x00" + topic.
	Access map[string]authAccess
}

func unhex(s string) string {
	b, err := hex.DecodeString(s)
	if err != nil {
		return ""
	}
	return string(b)
}

// ParseAuth leest de uitvoer van AuthDumpScript.
func parseAuth(lines []string) nodeAuth {
	a := nodeAuth{Users: map[string]authUser{}, Tokens: map[string]authToken{}, Access: map[string]authAccess{}}
	end := false
	for _, l := range lines {
		i := strings.Index(l, "CFNTA ")
		if i < 0 {
			continue
		}
		l = strings.TrimRight(l[i+6:], "\r\n ")
		switch {
		case l == "NODB":
			a.Error = "geen user.db (ntfy nog nooit gestart?)"
		case l == "NOSQLITE":
			a.Error = "sqlite3 ontbreekt en kon niet geïnstalleerd worden"
		case strings.HasPrefix(l, "ERR "):
			a.Error = l[4:]
		case l == "VIP":
			a.VIP = true
		case strings.HasPrefix(l, "CONF "):
			a.Conf = l[5:]
		case l == "END":
			end = true
		case strings.HasPrefix(l, "U|"):
			f := strings.Split(l, "|")
			if len(f) == 5 {
				u := authUser{Prov: f[1] == "1", Name: unhex(f[2]), Role: f[3], Pass: unhex(f[4])}
				if u.Name != "" {
					a.Users[u.Name] = u
				}
			}
		case strings.HasPrefix(l, "T|"):
			f := strings.Split(l, "|")
			if len(f) == 8 {
				la, _ := strconv.ParseInt(f[5], 10, 64)
				ex, _ := strconv.ParseInt(f[7], 10, 64)
				t := authToken{Prov: f[1] == "1", User: unhex(f[2]), Token: unhex(f[3]), Label: unhex(f[4]), LastAccess: la, LastOrigin: unhex(f[6]), Expires: ex}
				if t.Token != "" && t.User != "" {
					a.Tokens[t.Token] = t
				}
			}
		case strings.HasPrefix(l, "A|"):
			f := strings.Split(l, "|")
			if len(f) == 7 {
				x := authAccess{Prov: f[1] == "1", User: unhex(f[2]), Topic: unhex(f[3]), Read: f[4] == "1", Write: f[5] == "1", Owner: unhex(f[6])}
				if x.User != "" && x.Topic != "" {
					a.Access[x.User+"\x00"+x.Topic] = x
				}
			}
		}
	}
	a.OK = end && a.Error == ""
	if !end && a.Error == "" {
		a.Error = "geen antwoord van het script"
	}
	return a
}

// TokenSum is wat van een token getoond mag worden: de eerste 12 tekens
// van de sha256.
func TokenSum(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])[:12]
}

// Last4 zijn de laatste 4 tekens van een token.
func Last4(token string) string {
	if len(token) <= 4 {
		return "…"
	}
	return "…" + token[len(token)-4:]
}

// fingerprint is één hash over alles wat op elke node gelijk moet zijn
// (niet last_access/last_origin: die houdt elke node zelf bij). prov:
// alleen wat ClusterForge zet (true) of alleen wat met de hand kwam (false).
func (a nodeAuth) fingerprint(prov bool) string {
	var ls []string
	for _, u := range a.Users {
		if u.Prov == prov {
			ls = append(ls, "U|"+u.Name+"|"+u.Role+"|"+TokenSum(u.Pass))
		}
	}
	for _, t := range a.Tokens {
		if t.Prov == prov {
			ls = append(ls, "T|"+t.User+"|"+TokenSum(t.Token)+"|"+t.Label+"|"+strconv.FormatInt(t.Expires, 10))
		}
	}
	for _, x := range a.Access {
		if x.Prov == prov {
			ls = append(ls, fmt.Sprintf("A|%s|%s|%t|%t|%s", x.User, x.Topic, x.Read, x.Write, x.Owner))
		}
	}
	sort.Strings(ls)
	h := sha256.Sum256([]byte(strings.Join(ls, "\n")))
	return hex.EncodeToString(h[:])[:12]
}

// Fingerprint is de hash over alles (wat ClusterForge zet en met de hand).
func (a nodeAuth) Fingerprint() string {
	h := sha256.Sum256([]byte(a.fingerprint(true) + a.fingerprint(false)))
	return hex.EncodeToString(h[:])[:12]
}

// authKeys zijn de sleutels van wat met de hand kwam, zonder geheimen
// (tokens als hash): zo onthoudt de server wat de vorige ronde overal stond.
func (a nodeAuth) manualKeys() map[string]bool {
	out := map[string]bool{}
	for _, u := range a.Users {
		if !u.Prov {
			out["U:"+u.Name] = true
		}
	}
	for _, t := range a.Tokens {
		if !t.Prov {
			out["T:"+TokenSum(t.Token)] = true
		}
	}
	for k, x := range a.Access {
		if !x.Prov {
			out["A:"+k] = true
		}
	}
	return out
}

// authOps is wat op één node moet gebeuren.
type authOps struct {
	Users     []authUser
	Tokens    []authToken
	Access    []authAccess
	DelUsers  []string
	DelTokens []string
	DelAccess []authAccess
	// Restart: wat ClusterForge zet wijkt af terwijl ntfy.conf gelijk is.
	Restart bool
}

func (o authOps) empty() bool {
	return len(o.Users)+len(o.Tokens)+len(o.Access)+len(o.DelUsers)+len(o.DelTokens)+len(o.DelAccess) == 0 && !o.Restart
}

// authPlan is wat een ronde met een cluster doet.
type authPlan struct {
	Ops map[uuid.UUID]*authOps
	// NeedApply: nodes met een andere ntfy.conf dan de VIP-node (Toepassen).
	NeedApply []string
	// Added en Removed zijn voor het logboek: gebruiker en …laatste 4.
	Added, Removed []string
}

// planAuth vergelijkt de nodes. known zijn de sleutels die bij de vorige
// ronde op alle nodes stonden (leeg na een herstart van de server: dan
// komt alleen iets bij, nooit iets weg).
func planAuth(nodes []nodeAuth, known map[string]bool) authPlan {
	p := authPlan{Ops: map[uuid.UUID]*authOps{}}
	var ok []nodeAuth
	vip := -1
	for _, n := range nodes {
		if n.OK {
			if n.VIP && vip < 0 {
				vip = len(ok)
			}
			ok = append(ok, n)
		}
	}
	if len(ok) < 2 {
		return p
	}
	// Bron: eerst de VIP-node, dan de rest op naam.
	order := make([]int, 0, len(ok))
	if vip >= 0 {
		order = append(order, vip)
	}
	for i := range ok {
		if i != vip {
			order = append(order, i)
		}
	}
	ops := func(id uuid.UUID) *authOps {
		if p.Ops[id] == nil {
			p.Ops[id] = &authOps{}
		}
		return p.Ops[id]
	}
	// Weg: stond vorige ronde overal en is nu weg op de VIP-node.
	gone := map[string]bool{}
	if vip >= 0 {
		have := ok[vip].manualKeys()
		for k := range known {
			if !have[k] {
				gone[k] = true
			}
		}
	}

	// Wat ClusterForge zet: gelijk aan de VIP-node (of de eerste node).
	ref := ok[order[0]]
	for _, n := range ok {
		if n.NodeID == ref.NodeID || n.fingerprint(true) == ref.fingerprint(true) {
			continue
		}
		if n.Conf != "" && n.Conf == ref.Conf {
			ops(n.NodeID).Restart = true
		} else {
			p.NeedApply = append(p.NeedApply, n.Hostname)
		}
	}

	// Gebruikers.
	want := map[string]authUser{}
	for _, i := range order {
		for name, u := range ok[i].Users {
			if _, done := want[name]; done || u.Prov || gone["U:"+name] {
				continue
			}
			want[name] = u
		}
	}
	// Een gebruiker die ergens door ClusterForge gezet is, is niet met de
	// hand: niet kopiëren (ntfy-ctl.sh zet hem).
	for _, n := range ok {
		for name, u := range n.Users {
			if u.Prov {
				delete(want, name)
			}
		}
	}
	names := slices.Sorted(mapKeys(want))
	for _, n := range ok {
		for _, name := range names {
			w := want[name]
			cur, has := n.Users[name]
			if has && cur.Prov {
				continue
			}
			if !has || cur.Role != w.Role || cur.Pass != w.Pass {
				ops(n.NodeID).Users = append(ops(n.NodeID).Users, w)
				if !has {
					p.Added = appendOnce(p.Added, "gebruiker "+name)
				}
			}
		}
		for name, u := range n.Users {
			if !u.Prov && gone["U:"+name] {
				ops(n.NodeID).DelUsers = append(ops(n.NodeID).DelUsers, name)
				p.Removed = appendOnce(p.Removed, "gebruiker "+name)
			}
		}
	}
	// Tokens (en rechten) van een gebruiker die weg moet, gaan mee.
	userGone := func(user string) bool { return gone["U:"+user] }

	wantT := map[string]authToken{}
	for _, i := range order {
		for tok, t := range ok[i].Tokens {
			if _, done := wantT[tok]; done || t.Prov || gone["T:"+TokenSum(tok)] || userGone(t.User) {
				continue
			}
			wantT[tok] = t
		}
	}
	toks := slices.Sorted(mapKeys(wantT))
	for _, n := range ok {
		for _, tok := range toks {
			w := wantT[tok]
			cur, has := n.Tokens[tok]
			if has && cur.Prov {
				continue
			}
			// De gebruiker moet er zijn (of nu bijkomen).
			if _, u := n.Users[w.User]; !u {
				if _, nu := want[w.User]; !nu {
					continue
				}
			}
			if !has || cur.User != w.User || cur.Label != w.Label || cur.Expires != w.Expires {
				ops(n.NodeID).Tokens = append(ops(n.NodeID).Tokens, w)
				if !has {
					p.Added = appendOnce(p.Added, "token "+Last4(tok)+" van "+w.User)
				}
			}
		}
		for tok, t := range n.Tokens {
			if !t.Prov && gone["T:"+TokenSum(tok)] && !userGone(t.User) {
				ops(n.NodeID).DelTokens = append(ops(n.NodeID).DelTokens, tok)
				p.Removed = appendOnce(p.Removed, "token "+Last4(tok)+" van "+t.User)
			}
		}
		slices.Sort(ops(n.NodeID).DelTokens)
	}

	wantA := map[string]authAccess{}
	for _, i := range order {
		for k, x := range ok[i].Access {
			if _, done := wantA[k]; done || x.Prov || gone["A:"+k] || userGone(x.User) {
				continue
			}
			wantA[k] = x
		}
	}
	keys := slices.Sorted(mapKeys(wantA))
	for _, n := range ok {
		for _, k := range keys {
			w := wantA[k]
			cur, has := n.Access[k]
			if has && cur.Prov {
				continue
			}
			if _, u := n.Users[w.User]; !u && w.User != "*" {
				if _, nu := want[w.User]; !nu {
					continue
				}
			}
			if !has || cur.Read != w.Read || cur.Write != w.Write || cur.Owner != w.Owner {
				ops(n.NodeID).Access = append(ops(n.NodeID).Access, w)
				if !has {
					p.Added = appendOnce(p.Added, "recht "+w.User+" op "+w.Topic)
				}
			}
		}
		for k, x := range n.Access {
			if !x.Prov && gone["A:"+k] && !userGone(x.User) {
				ops(n.NodeID).DelAccess = append(ops(n.NodeID).DelAccess, x)
				p.Removed = appendOnce(p.Removed, "recht "+x.User+" op "+x.Topic)
			}
		}
	}
	for id, o := range p.Ops {
		if o.empty() {
			delete(p.Ops, id)
		}
	}
	return p
}

func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

func appendOnce(s []string, v string) []string {
	if slices.Contains(s, v) {
		return s
	}
	return append(s, v)
}

func sqlStr(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// AuthApplyScript zet de wijzigingen in de user.db van een node en herstart
// cf-ntfy (ntfy houdt de rechten in het geheugen). De tokens staan alleen
// in het script, nooit in de uitvoer.
func authApplyScript(o authOps) string {
	var q strings.Builder
	q.WriteString("PRAGMA foreign_keys = ON;\nBEGIN IMMEDIATE;\n")
	for _, name := range o.DelUsers {
		fmt.Fprintf(&q, "DELETE FROM user WHERE user = %s AND provisioned = 0;\n", sqlStr(name))
	}
	for _, tok := range o.DelTokens {
		fmt.Fprintf(&q, "DELETE FROM user_token WHERE token = %s AND provisioned = 0;\n", sqlStr(tok))
	}
	for _, x := range o.DelAccess {
		fmt.Fprintf(&q, "DELETE FROM user_access WHERE provisioned = 0 AND topic = %s AND user_id = (SELECT id FROM user WHERE user = %s);\n", sqlStr(x.Topic), sqlStr(x.User))
	}
	for _, u := range o.Users {
		fmt.Fprintf(&q, "INSERT INTO user (id, user, pass, role, sync_topic, provisioned, created) VALUES ('u_' || lower(hex(randomblob(6))), %s, %s, %s, 'st_' || lower(hex(randomblob(6))), 0, CAST(strftime('%%s', 'now') AS INT))\n"+
			"  ON CONFLICT(user) DO UPDATE SET pass = excluded.pass, role = excluded.role WHERE provisioned = 0;\n",
			sqlStr(u.Name), sqlStr(u.Pass), sqlStr(u.Role))
	}
	for _, t := range o.Tokens {
		fmt.Fprintf(&q, "DELETE FROM user_token WHERE token = %s AND provisioned = 0;\n", sqlStr(t.Token))
		fmt.Fprintf(&q, "INSERT OR IGNORE INTO user_token (user_id, token, label, last_access, last_origin, expires, provisioned)\n"+
			"  SELECT id, %s, %s, %d, %s, %d, 0 FROM user WHERE user = %s;\n",
			sqlStr(t.Token), sqlStr(t.Label), t.LastAccess, sqlStr(t.LastOrigin), t.Expires, sqlStr(t.User))
	}
	for _, x := range o.Access {
		owner := "NULL"
		if x.Owner != "" {
			owner = "(SELECT id FROM user WHERE user = " + sqlStr(x.Owner) + ")"
		}
		fmt.Fprintf(&q, "INSERT INTO user_access (user_id, topic, read, write, owner_user_id, provisioned)\n"+
			"  SELECT id, %s, %d, %d, %s, 0 FROM user WHERE user = %s\n"+
			"  ON CONFLICT(user_id, topic) DO UPDATE SET read = excluded.read, write = excluded.write, owner_user_id = excluded.owner_user_id WHERE provisioned = 0;\n",
			sqlStr(x.Topic), b2i(x.Read), b2i(x.Write), owner, sqlStr(x.User))
	}
	q.WriteString("COMMIT;\n")
	var b strings.Builder
	b.WriteString(`set -u
DB=/var/lib/ntfy/user.db
f=/etc/ntfy/cf-server.yml
if [ -r "$f" ]; then
  d=$(sed -n 's/^auth-file:[[:space:]]*"\{0,1\}\([^"]*\)"\{0,1\}[[:space:]]*$/\1/p' "$f" | head -n 1)
  [ -n "$d" ] && DB=$d
fi
[ -s "$DB" ] || { echo "CFNTS FOUT geen user.db"; exit 0; }
command -v sqlite3 >/dev/null 2>&1 || { echo "CFNTS FOUT sqlite3 ontbreekt"; exit 0; }
o=$(stat -c %u:%g "$DB" 2>/dev/null)
own() { [ -n "$o" ] && chown "$o" "$DB-wal" "$DB-shm" 2>/dev/null; return 0; }
`)
	if len(o.Users)+len(o.Tokens)+len(o.Access)+len(o.DelUsers)+len(o.DelTokens)+len(o.DelAccess) > 0 {
		b.WriteString("(umask 077; sqlite3 -cmd '.timeout 15000' \"$DB\" \".backup '$DB.cf-voor-sync'\") >/dev/null 2>&1\n")
		b.WriteString("if ! sqlite3 -batch -bail -cmd '.timeout 15000' \"$DB\" >/dev/null 2>&1 <<'CFNTSQL'\n")
		b.WriteString(q.String())
		b.WriteString("CFNTSQL\nthen own; echo \"CFNTS FOUT sqlite3 kon de user.db niet bijwerken\"; exit 0; fi\n")
		b.WriteString("own\n")
	}
	b.WriteString("if systemctl is-active --quiet cf-ntfy; then systemctl restart cf-ntfy || { echo \"CFNTS FOUT cf-ntfy herstarten\"; exit 0; }; fi\n")
	b.WriteString("echo \"CFNTS OK\"\n")
	return b.String()
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// AuthNode is de stand van de ntfy-gebruikers op één node (zonder
// geheimen).
type AuthNode struct {
	Fingerprint string `json:"fingerprint"`
	Tokens      int    `json:"tokens"`
	Users       int    `json:"users"`
	Drift       bool   `json:"drift"`
	Error       string `json:"error,omitempty"`
}

type authState struct {
	// known: sleutels die vorige ronde op alle nodes stonden.
	known map[string]bool
	// drift: er bleef een verschil na de vorige ronde (voor de melding).
	drift bool
	text  string
	nodes map[uuid.UUID]AuthNode
	// restarted: wanneer cf-ntfy op een node herstart werd omdat wat
	// ClusterForge zet afweek (hoogstens één keer per uur).
	restarted map[uuid.UUID]time.Time
}

// SyncAuth vergelijkt de user.db van ntfy op de nodes van één cluster en
// zet ze gelijk. Geeft de stand per node.
func (s *Service) SyncAuth(ctx context.Context, cluster uuid.UUID) (map[uuid.UUID]AuthNode, error) {
	info, _, err := s.ntfyParams(ctx, cluster)
	if err != nil {
		return nil, err
	}
	if !info.On || s.Run == nil {
		return nil, nil
	}
	ns, err := s.nodes(ctx, &cluster)
	if err != nil {
		return nil, err
	}
	if len(ns) < 2 {
		return nil, nil
	}
	s.authMu.Lock()
	defer s.authMu.Unlock()
	vip := strings.TrimPrefix(info.Internal, "http://")
	dump := func() []nodeAuth {
		got := make([]nodeAuth, len(ns))
		var wg sync.WaitGroup
		for i, n := range ns {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got[i] = s.dumpAuth(ctx, n, vip)
			}()
		}
		wg.Wait()
		return got
	}
	got := dump()
	st := s.authStateFor(cluster)
	if st.restarted == nil {
		st.restarted = map[uuid.UUID]time.Time{}
	}
	var plan authPlan
	var failed []string
	// Een tweede keer als cf-ntfy ergens herstart om wat ClusterForge zet:
	// pas daarna bestaat bv. de gebruiker van een handgemaakt token daar.
	for pass := 0; pass < 2; pass++ {
		plan = planAuth(got, st.known)
		restarted := false
		for id, o := range plan.Ops {
			if !o.Restart {
				continue
			}
			if time.Since(st.restarted[id]) < time.Hour {
				o.Restart = false
				if o.empty() {
					delete(plan.Ops, id)
				}
				continue
			}
			st.restarted[id] = time.Now()
			restarted = true
		}
		if len(plan.Ops) == 0 {
			break
		}
		failed = nil
		hosts := []string{}
		for _, n := range ns {
			o := plan.Ops[n.id]
			if o == nil {
				continue
			}
			hosts = append(hosts, n.hostname)
			if err := s.applyAuth(ctx, n, *o); err != nil {
				failed = append(failed, n.hostname+": "+err.Error())
			}
		}
		s.authEvent(ctx, cluster, info, "ntfy.auth_synced", map[string]any{
			"nodes": hosts, "added": plan.Added, "removed": plan.Removed, "failed": failed, "restarted": restarted})
		// ntfy herstart: even wachten en opnieuw lezen.
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(s.authSettle()):
		}
		got = dump()
		if !restarted {
			break
		}
	}
	// De stand na de ronde.
	out := map[uuid.UUID]AuthNode{}
	fps := map[string][]string{}
	all := true
	var keys map[string]bool
	for _, a := range got {
		if !a.OK {
			all = false
			out[a.NodeID] = AuthNode{Error: a.Error}
			continue
		}
		fp := a.Fingerprint()
		fps[fp] = append(fps[fp], a.Hostname)
		out[a.NodeID] = AuthNode{Fingerprint: fp, Tokens: len(a.Tokens), Users: len(a.Users)}
		mk := a.manualKeys()
		if keys == nil {
			keys = mk
		} else {
			for k := range keys {
				if !mk[k] {
					delete(keys, k)
				}
			}
		}
	}
	drift := len(fps) > 1
	if drift {
		// De grootste groep is "gelijk"; de VIP-node wint bij gelijke stand.
		ref := ""
		for _, a := range got {
			if a.OK && a.VIP {
				ref = a.Fingerprint()
			}
		}
		if ref == "" {
			for fp, h := range fps {
				if ref == "" || len(h) > len(fps[ref]) {
					ref = fp
				}
			}
		}
		for id, n := range out {
			if n.Error == "" && n.Fingerprint != ref {
				n.Drift = true
				out[id] = n
			}
		}
	}
	// known alleen bijwerken als alle nodes gelezen zijn en gelijk staan.
	if all && !drift && keys != nil {
		st.known = keys
	}
	text := ""
	if drift {
		var parts []string
		for _, a := range got {
			if a.OK {
				parts = append(parts, fmt.Sprintf("%s %d tokens (%s)", a.Hostname, len(a.Tokens), a.Fingerprint()))
			}
		}
		text = strings.Join(parts, ", ")
		if len(plan.NeedApply) > 0 {
			text += "; andere ntfy.conf op " + strings.Join(plan.NeedApply, ", ") + ": kies Toepassen"
		}
		if len(failed) > 0 {
			text += "; gelijkzetten mislukt op " + strings.Join(failed, "; ")
		}
	}
	switch {
	case drift && !st.drift:
		s.authEvent(ctx, cluster, info, "ntfy.auth_drift", map[string]any{"detail": text, "need_apply": plan.NeedApply})
	case !drift && st.drift:
		s.authEvent(ctx, cluster, info, "ntfy.auth_ok", map[string]any{})
	}
	s.mu.Lock()
	st.drift, st.text, st.nodes = drift, text, out
	for id, n := range out {
		if cur, ok := s.status[id]; ok {
			cur.NtfyAuth, cur.NtfyTokens, cur.NtfyAuthDrift = n.Fingerprint, n.Tokens, n.Drift
			s.status[id] = cur
		}
	}
	s.mu.Unlock()
	return out, nil
}

func (s *Service) authSettle() time.Duration {
	if s.AuthSettle > 0 {
		return s.AuthSettle
	}
	return 3 * time.Second
}

func (s *Service) authStateFor(cluster uuid.UUID) *authState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.auth == nil {
		s.auth = map[uuid.UUID]*authState{}
	}
	st := s.auth[cluster]
	if st == nil {
		st = &authState{}
		s.auth[cluster] = st
	}
	return st
}

func (s *Service) dumpAuth(ctx context.Context, n node, vip string) nodeAuth {
	a := nodeAuth{NodeID: n.id, Hostname: n.hostname}
	if !n.online {
		a.Error = "agent niet verbonden"
		return a
	}
	c := &capture{}
	spec := protocol.RunSpec{ID: "cf-ntfyauth-" + uuid.NewString(), Kind: protocol.RunScript, Title: "ntfy-gebruikers lezen",
		Script: AuthDumpScript(vip), TimeoutSeconds: 120}
	res, err := s.Run.DoWith(ctx, c, &memState{}, n.id, spec)
	switch {
	case err != nil:
		a.Error = err.Error()
		return a
	case res.State != protocol.RunOK:
		a.Error = "script: " + string(res.State)
		return a
	}
	got := parseAuth(c.lines)
	got.NodeID, got.Hostname = n.id, n.hostname
	return got
}

func (s *Service) applyAuth(ctx context.Context, n node, o authOps) error {
	c := &capture{}
	spec := protocol.RunSpec{ID: "cf-ntfysync-" + uuid.NewString(), Kind: protocol.RunScript, Title: "ntfy-gebruikers gelijkzetten",
		Script: authApplyScript(o), TimeoutSeconds: 120}
	res, err := s.Run.DoWith(ctx, c, &memState{}, n.id, spec)
	if err != nil {
		return err
	}
	if res.State != protocol.RunOK {
		return fmt.Errorf("script: %s", res.State)
	}
	for _, l := range c.lines {
		if i := strings.Index(l, "CFNTS "); i >= 0 {
			r := strings.TrimSpace(l[i+6:])
			if r == "OK" {
				return nil
			}
			return fmt.Errorf("%s", strings.TrimPrefix(r, "FOUT "))
		}
	}
	return fmt.Errorf("geen antwoord van het script")
}

func (s *Service) authEvent(ctx context.Context, cluster uuid.UUID, info NtfyInfo, action string, payload map[string]any) {
	payload["vip"] = strings.TrimPrefix(info.Internal, "http://")
	if s.ev == nil {
		return
	}
	c := cluster
	if err := s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "cluster", SubjectID: cluster.String(), ClusterID: &c, Action: action, Payload: payload}); err != nil {
		s.log.Warn("ntfy-gebruikers: logboek", "err", err)
	}
}

// AuthNotices zijn de meldingen voor "Wat moet ik doen": clusters waar de
// ntfy-gebruikers na de laatste ronde nog verschillen.
func (s *Service) authNotices() []Notice {
	var out []Notice
	for id, st := range s.auth {
		if st.drift {
			out = append(out, Notice{Kind: "ntfy", Level: "warn", Href: "/clusters/detail?id=" + id.String(),
				Text: "ntfy-gebruikers en tokens verschillen tussen de nodes: " + st.text})
		}
	}
	return out
}

// WatchAuth zet om de 5 minuten de ntfy-gebruikers gelijk op de nodes van
// elke Postfix-relay met ntfy (plugin ntfy, lus ntfysync).
func (s *Service) WatchAuth(ctx context.Context) {
	t := time.NewTimer(90 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if s.Specs != nil {
			rs, err := s.relays(ctx)
			if err != nil && ctx.Err() == nil {
				s.log.Warn("ntfy-gebruikers: relays", "err", err)
			}
			for _, r := range rs {
				cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
				if _, err := s.SyncAuth(cctx, r.cluster); err != nil && ctx.Err() == nil {
					s.log.Warn("ntfy-gebruikers gelijkzetten", "cluster", r.name, "err", err)
				}
				cancel()
			}
		}
		t.Reset(5 * time.Minute)
	}
}
