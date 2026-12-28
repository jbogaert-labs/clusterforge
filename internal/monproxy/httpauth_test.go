package monproxy

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // the algorithm of the example
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

func TestChallenges(t *testing.T) {
	h := http.Header{}
	h.Add("WWW-Authenticate", `Digest realm="a, b", qop="auth,auth-int", nonce="n\"1", algorithm=SHA-256, Basic realm="x y"`)
	h.Add("WWW-Authenticate", "Negotiate, NTLM")
	h.Add("WWW-Authenticate", "NTLM TlRMTVNTUAACAAAA==")
	got := challenges(h)
	if len(got) != 5 {
		t.Fatalf("challenges: %+v", got)
	}
	d := got[0]
	if d.scheme != "digest" || d.params["realm"] != "a, b" || d.params["qop"] != "auth,auth-int" || d.params["nonce"] != `n"1` ||
		d.params["algorithm"] != "SHA-256" || len(d.params) != 4 {
		t.Fatalf("digest: %+v", d)
	}
	if b := got[1]; b.scheme != "basic" || b.params["realm"] != "x y" {
		t.Fatalf("basic: %+v", b)
	}
	if got[2].scheme != "negotiate" || got[3].scheme != "ntlm" || got[3].token != "" {
		t.Fatalf("bare schemes: %+v %+v", got[2], got[3])
	}
	if n := got[4]; n.scheme != "ntlm" || n.token != "TlRMTVNTUAACAAAA==" || len(n.params) != 0 {
		t.Fatalf("ntlm: %+v", n)
	}
	if c, ok := ntlmOffer(h); !ok || c.token != "" {
		t.Fatalf("the first NTLM offer: %+v %v", c, ok)
	}
}

// The examples of RFC 2617 (3.5) and RFC 7616 (3.9.1).
func TestDigestAnswer(t *testing.T) {
	old := challenge{scheme: "digest", params: map[string]string{"realm": "testrealm@host.com", "qop": "auth,auth-int",
		"nonce": "dcd98b7102dd2f0e8b11d0f600bfb0c093", "opaque": "5ccc069c403ebaf9f0171e9517f40e41"}}
	got, ok := digestAnswer(old, httpAuth{User: "Mufasa", Password: "Circle Of Life"}, "GET", "/dir/index.html", nil, "0a4f113b")
	for _, want := range []string{`username="Mufasa"`, `realm="testrealm@host.com"`, `uri="/dir/index.html"`, "qop=auth, ", "nc=00000001",
		`cnonce="0a4f113b"`, `response="6629fae49393a05397450978507c4ef1"`, `opaque="5ccc069c403ebaf9f0171e9517f40e41"`} {
		if !ok || !strings.Contains(got, want) {
			t.Fatalf("RFC 2617: %s misses %s", got, want)
		}
	}
	if strings.Contains(got, "algorithm") {
		t.Fatalf("an algorithm the server did not name: %s", got)
	}
	for alg, want := range map[string]string{
		"MD5":     "8ca523f5e9506fed4657c9700eebdbec",
		"SHA-256": "753927fa0e85d155564e2e272a28d1802ca10daf4496794697cf8db5856cb6c1",
	} {
		c := challenge{scheme: "digest", params: map[string]string{"realm": "http-auth@example.org", "qop": "auth, auth-int", "algorithm": alg,
			"nonce": "7ypf/xlj9XXwfDPEoM4URrv/xwf94BcCAzFZH4GiTo0v", "opaque": "FQhe/qaU925kfnzjCev0ciny7QMkPqMAFRtzCUYo5tdS"}}
		got, ok := digestAnswer(c, httpAuth{User: "Mufasa", Password: "Circle of Life"}, "GET", "/dir/index.html", nil,
			"f2/wE4q74E6zIJEtWaHKaf5wv/H5QzzpXusqGemxURZJ")
		if !ok || !strings.Contains(got, `response="`+want+`"`) || !strings.Contains(got, "algorithm="+alg+",") {
			t.Fatalf("RFC 7616 %s: %s", alg, got)
		}
	}
	// What the proxy cannot answer is left for the next challenge.
	for _, p := range []map[string]string{
		{"realm": "r", "nonce": "n", "algorithm": "SHA3-256"},
		{"realm": "r", "nonce": "n", "qop": "token"},
		{"realm": "r"},
	} {
		if got, ok := digestAnswer(challenge{params: p}, httpAuth{User: "u", Password: "p"}, "GET", "/", nil, "c"); ok {
			t.Fatalf("%v answered: %s", p, got)
		}
	}
	// Without a protection the answer is the one of RFC 2069.
	legacy, _ := digestAnswer(challenge{params: map[string]string{"realm": "r", "nonce": "n"}}, httpAuth{User: "u", Password: "p"}, "GET", "/", nil, "c")
	want := hexHash(md5.New, hexHash(md5.New, "u", "r", "p"), "n", hexHash(md5.New, "GET", "/"))
	if !strings.Contains(legacy, `response="`+want+`"`) || strings.Contains(legacy, "qop") || strings.Contains(legacy, "cnonce") {
		t.Fatalf("legacy: %s", legacy)
	}
}

// The example of MS-NLMP 4.2.4: NTLM version 2.
func TestNTLMv2(t *testing.T) {
	key := ntlmV2Hash("User", "Domain", "Password")
	if got := hex.EncodeToString(key); got != "0c868a403bfd7a93a3001ef22ef02e3f" {
		t.Fatalf("NTOWFv2 %s", got)
	}
	info, _ := hex.DecodeString("02000c0044006f006d00610069006e00" + "01000c00530065007200760065007200" + "00000000")
	server, _ := hex.DecodeString("0123456789abcdef")
	client := bytes.Repeat([]byte{0xaa}, 8)
	nt, lm := ntlmV2Responses(key, server, client, make([]byte, 8), info, true)
	if got := hex.EncodeToString(nt[:16]); got != "68cd0ab851e51c96aabc927bebef6a1c" {
		t.Fatalf("NTProofStr %s", got)
	}
	if got := hex.EncodeToString(lm); got != "86c35097ac9cec102554764a57cccc19aaaaaaaaaaaaaaaa" {
		t.Fatalf("LMv2 %s", got)
	}
	if len(nt) != 16+28+len(info)+4 {
		t.Fatalf("NT answer of %d bytes", len(nt))
	}
	// A server that sends its time gets that time back and no LM answer.
	stamp := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	timed := append(append([]byte{2, 0, 2, 0, 'D', 0, 7, 0, 8, 0}, stamp...), 0, 0, 0, 0)
	if got := ntlmTimestamp(timed); !bytes.Equal(got, stamp) {
		t.Fatalf("timestamp %x", got)
	}
	if ntlmTimestamp(info) != nil {
		t.Fatal("a timestamp the server did not send")
	}
	msg := ntlmAuthenticate(ntlmChallenge{flags: ntlmFlags | 0x02000000, challenge: server, targetInfo: timed},
		httpAuth{User: `LAB\jan`, Password: "geheim"}, time.Unix(0, 0), client)
	m := readNTLM(t, msg)
	if m.typ != 3 || m.user != "jan" || m.domain != "LAB" || m.workstation != "" || m.flags != ntlmFlags {
		t.Fatalf("message: %+v", m)
	}
	if !bytes.Equal(m.lm, make([]byte, 24)) || !bytes.Equal(m.nt[16+8:16+16], stamp) {
		t.Fatalf("lm %x, time in nt %x", m.lm, m.nt[24:32])
	}
	if u, d := ntlmUser("jan@lab.example.com"); u != "jan@lab.example.com" || d != "" {
		t.Fatalf("user principal name: %q %q", u, d)
	}
	if n := ntlmNegotiate(); len(n) != 32 || binary.LittleEndian.Uint32(n[8:]) != 1 || binary.LittleEndian.Uint32(n[12:]) != ntlmFlags {
		t.Fatalf("negotiate %x", n)
	}
	for _, bad := range [][]byte{nil, []byte("NTLMSSP\x00\x03\x00\x00\x00"), append([]byte("NTLMSSP\x00\x02\x00\x00\x00"), make([]byte, 30)...)} {
		if _, err := parseNTLMChallenge(bad); err == nil {
			t.Fatalf("%x read as a challenge", bad)
		}
	}
}

// ntlmMessage is a message of NTLM, read field by field.
type ntlmMessage struct {
	typ, flags                uint32
	lm, nt                    []byte
	domain, user, workstation string
}

func readNTLM(t *testing.T, b []byte) ntlmMessage {
	t.Helper()
	if len(b) < 64 || string(b[:8]) != ntlmSignature {
		t.Fatalf("no NTLM message: %x", b)
	}
	field := func(at int) []byte {
		n, off := int(binary.LittleEndian.Uint16(b[at:])), int(binary.LittleEndian.Uint32(b[at+4:]))
		if off < 64 || off+n > len(b) {
			t.Fatalf("field at %d: %d bytes at %d of %d", at, n, off, len(b))
		}
		return b[off : off+n]
	}
	text := func(at int) string {
		f := field(at)
		u := make([]rune, 0, len(f)/2)
		for i := 0; i+1 < len(f); i += 2 {
			u = append(u, rune(binary.LittleEndian.Uint16(f[i:])))
		}
		return string(u)
	}
	return ntlmMessage{typ: binary.LittleEndian.Uint32(b[8:]), flags: binary.LittleEndian.Uint32(b[60:]), lm: field(12), nt: field(20),
		domain: text(28), user: text(36), workstation: text(44)}
}

// authServer asks the sign-in of kind and answers "welcome <method> <body>"
// to a request that signs in as user with password.
type authServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests int
	// greeted holds, per connection, the challenge NTLM sent on it.
	greeted map[string][]byte
}

func newAuthServer(t *testing.T, kind, user, password string) *authServer {
	t.Helper()
	s := &authServer{greeted: map[string][]byte{}}
	const realm, nonce, opaque = "monitor@example.com", "bm9uY2U", "b3BhcXVl"
	refuse := func(w http.ResponseWriter, offers ...string) {
		for _, o := range offers {
			w.Header().Add("WWW-Authenticate", o)
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "sign in first")
	}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests++
		s.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		welcome := func() { fmt.Fprintf(w, "welcome %s %s", r.Method, body) }
		auth := r.Header.Get("Authorization")
		switch kind {
		case "BASIC":
			if u, p, ok := r.BasicAuth(); ok && u == user && p == password {
				welcome()
				return
			}
			refuse(w, `Basic realm="`+realm+`"`)
		case "DIGEST", "DIGEST-SHA", "DIGEST-INT":
			alg, qop := "MD5", "auth"
			switch kind {
			case "DIGEST-SHA":
				alg = "SHA-256-sess"
			case "DIGEST-INT":
				qop = "auth-int"
			}
			offers := []string{`Digest realm="` + realm + `", nonce="unreadable", algorithm=SHA3-256, qop="auth"`,
				`Digest realm="` + realm + `", qop="` + qop + `", algorithm=` + alg + `, nonce="` + nonce + `", opaque="` + opaque + `", Basic realm="x"`}
			rest, ok := strings.CutPrefix(auth, "Digest ")
			if !ok {
				refuse(w, offers...)
				return
			}
			got := challenges(http.Header{"Www-Authenticate": {"Digest " + rest}})[0].params
			h, sess, _ := digestHash(alg)
			ha1 := hexHash(h, user, realm, password)
			if sess {
				ha1 = hexHash(h, ha1, nonce, got["cnonce"])
			}
			ha2 := hexHash(h, r.Method, r.URL.RequestURI())
			if qop == "auth-int" {
				sum := h()
				_, _ = sum.Write(body)
				ha2 = hexHash(h, r.Method, r.URL.RequestURI(), hex.EncodeToString(sum.Sum(nil)))
			}
			want := hexHash(h, ha1, nonce, got["nc"], got["cnonce"], qop, ha2)
			if got["username"] != user || got["realm"] != realm || got["nonce"] != nonce || got["opaque"] != opaque ||
				got["uri"] != r.URL.RequestURI() || got["qop"] != qop || got["algorithm"] != alg || got["response"] != want {
				refuse(w, offers...)
				return
			}
			welcome()
		case "NTLM":
			server := []byte{1, 2, 3, 4, 5, 6, 7, 8}
			info := []byte{2, 0, 6, 0, 'L', 0, 'A', 0, 'B', 0, 0, 0, 0, 0}
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(auth, "NTLM "))
			if !strings.HasPrefix(auth, "NTLM ") || err != nil || len(raw) < 12 {
				refuse(w, "Negotiate", "NTLM")
				return
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			switch binary.LittleEndian.Uint32(raw[8:]) {
			case 1:
				if len(body) != 0 {
					t.Errorf("the first message of NTLM came with a body: %q", body)
				}
				msg := make([]byte, 48)
				copy(msg, ntlmSignature)
				binary.LittleEndian.PutUint32(msg[8:], 2)
				binary.LittleEndian.PutUint32(msg[20:], ntlmFlags)
				copy(msg[24:], server)
				binary.LittleEndian.PutUint16(msg[40:], uint16(len(info)))
				binary.LittleEndian.PutUint16(msg[42:], uint16(len(info)))
				binary.LittleEndian.PutUint32(msg[44:], 48)
				s.greeted[r.RemoteAddr] = server
				refuse(w, "NTLM "+base64.StdEncoding.EncodeToString(append(msg, info...)))
			case 3:
				if s.greeted[r.RemoteAddr] == nil {
					t.Errorf("the answer of NTLM came on another connection than its challenge")
					refuse(w, "NTLM")
					return
				}
				delete(s.greeted, r.RemoteAddr)
				m := readNTLM(t, raw)
				name, domain := ntlmUser(user)
				if len(m.nt) < 16+28 || m.user != name || m.domain != domain {
					refuse(w, "NTLM")
					return
				}
				blob := m.nt[16:]
				nt, lm := ntlmV2Responses(ntlmV2Hash(name, domain, password), server, blob[16:24], blob[8:16], info, true)
				if !bytes.Equal(nt, m.nt) || !bytes.Equal(lm, m.lm) {
					refuse(w, "NTLM")
					return
				}
				welcome()
			default:
				refuse(w, "NTLM")
			}
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *authServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.requests
	s.requests = 0
	return n
}

func TestHTTPAgentSignsIn(t *testing.T) {
	const user, password = `LAB\jan`, `g€heim:"1"`
	for _, tc := range []struct {
		kind, authtype string
		requests       int // of a request that signs in
	}{
		{"BASIC", "BASIC", 1},
		{"DIGEST", "DIGEST", 2},
		{"DIGEST-SHA", "digest", 2},
		{"DIGEST-INT", "DIGEST", 2},
		{"NTLM", "NTLM", 3},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			srv := newAuthServer(t, tc.kind, user, password)
			run := func(extra map[string]any) (string, error) {
				params := map[string]any{"url": srv.URL + "/api/status?x=1", "authtype": tc.authtype, "username": user, "password": password}
				for k, v := range extra {
					params[k] = v
				}
				return runCheck(context.Background(), monitor.CheckRequest{Key: "app.status", Params: params})
			}
			if v, err := run(nil); err != nil || v != "welcome GET " {
				t.Fatalf("get: %q %v", v, err)
			}
			if n := srv.count(); n != tc.requests {
				t.Fatalf("%d requests, want %d", n, tc.requests)
			}
			// A body goes out with the request that signs in.
			if v, err := run(map[string]any{"request_method": "POST", "posts": `{"a":1}`}); err != nil || v != `welcome POST {"a":1}` {
				t.Fatalf("post: %q %v", v, err)
			}
			srv.count()
			// The wrong password and no sign-in at all give the refusal of the server.
			for _, extra := range []map[string]any{{"password": "fout"}, {"authtype": "NONE"}} {
				if v, err := run(extra); err == nil || !strings.Contains(err.Error(), "antwoord 401") {
					t.Fatalf("%v: %q %v", extra, v, err)
				}
			}
			srv.count()
			// A server that asks no sign-in gets the request once, as it is.
			open := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				fmt.Fprintf(w, "open %s %s", r.Method, b)
			}))
			defer open.Close()
			if v, err := run(map[string]any{"url": open.URL, "request_method": "PUT", "posts": "x=1"}); err != nil || v != "open PUT x=1" {
				t.Fatalf("open server: %q %v", v, err)
			}
		})
	}
	// What the proxy cannot do says so, before any request.
	srv := newAuthServer(t, "BASIC", user, password)
	_, err := runCheck(context.Background(), monitor.CheckRequest{Key: "app.status",
		Params: map[string]any{"url": srv.URL, "authtype": "KERBEROS", "username": user, "password": password}})
	if err == nil || err.Error() != "aanmelden met KERBEROS kan de proxy niet" || srv.count() != 0 {
		t.Fatalf("kerberos: %v", err)
	}
}

// The credentials are for the server of the item: a redirect to another
// server goes out without them, one within the server with them.
func TestHTTPAuthStaysOnItsServer(t *testing.T) {
	var leaked []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a := r.Header.Get("Authorization"); a != "" {
			leaked = append(leaked, a)
		}
		_, _ = io.WriteString(w, "elsewhere")
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "jan" || p != "geheim" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/away":
			http.Redirect(w, r, other.URL+"/landing", http.StatusFound)
		case "/inside":
			http.Redirect(w, r, "/home", http.StatusFound)
		default:
			_, _ = io.WriteString(w, "home")
		}
	}))
	defer srv.Close()
	run := func(path string) string {
		v, err := runCheck(context.Background(), monitor.CheckRequest{Key: "app.status",
			Params: map[string]any{"url": srv.URL + path, "authtype": "BASIC", "username": "jan", "password": "geheim"}})
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return v
	}
	if v := run("/inside"); v != "home" {
		t.Fatalf("inside: %q", v)
	}
	if v := run("/away"); v != "elsewhere" || len(leaked) != 0 {
		t.Fatalf("away: %q, credentials sent along: %v", v, leaked)
	}
	// A header of the item itself wins over the sign-in.
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Header.Get("Authorization"))
	}))
	defer token.Close()
	v, err := runCheck(context.Background(), monitor.CheckRequest{Key: "app.status", Params: map[string]any{"url": token.URL,
		"authtype": "BASIC", "username": "jan", "password": "geheim", "headers": []any{map[string]any{"name": "Authorization", "value": "Bearer t0ken"}}}})
	if err != nil || v != "Bearer t0ken" {
		t.Fatalf("own header: %q %v", v, err)
	}
}
