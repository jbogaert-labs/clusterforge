package zoneopt

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/cloudflare"
)

// fakeCF plays the Cloudflare API for one zone.
type fakeCF struct {
	mu       sync.Mutex
	settings map[string]any
	records  []cfRecord
	dnssec   dnssecState
	patches  []string
	// readOnly: every write is refused, as with a read-only token.
	readOnly bool
	next     int
}

func newFakeCF() *fakeCF {
	return &fakeCF{
		settings: map[string]any{
			"min_tls_version":  "1.0",
			"ssl":              "full",
			"always_use_https": "on",
			"security_header":  map[string]any{"strict_transport_security": map[string]any{"enabled": false}},
		},
		dnssec: dnssecState{Status: "disabled"},
	}
}

func (f *fakeCF) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ok := func(res any) { _ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": res}) }
	if r.Method != http.MethodGet && f.readOnly {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":9109,"message":"Unauthorized to access requested resource"}]}`))
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/zones/z1")
	switch {
	case r.URL.Path == "/zones":
		ok([]any{map[string]any{"id": "z1", "name": r.URL.Query().Get("name")}})
	case strings.HasPrefix(path, "/settings/") && r.Method == http.MethodGet:
		ok(map[string]any{"value": f.settings[strings.TrimPrefix(path, "/settings/")]})
	case strings.HasPrefix(path, "/settings/") && r.Method == http.MethodPatch:
		var in struct {
			Value any `json:"value"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		name := strings.TrimPrefix(path, "/settings/")
		f.settings[name] = in.Value
		f.patches = append(f.patches, name)
		ok(map[string]any{"value": in.Value})
	case path == "/dns_records" && r.Method == http.MethodGet:
		out := []cfRecord{}
		for _, x := range f.records {
			if name := r.URL.Query().Get("name"); (name == "" || x.Name == name) && x.Type == r.URL.Query().Get("type") {
				out = append(out, x)
			}
		}
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		from := min(max(page-1, 0)*per, len(out))
		out = out[from:min(from+per, len(out))]
		ok(out)
	case path == "/dns_records" && r.Method == http.MethodPost:
		var x cfRecord
		_ = json.NewDecoder(r.Body).Decode(&x)
		f.next++
		x.ID = "rec" + string(rune('0'+f.next))
		f.records = append(f.records, x)
		ok(x)
	case strings.HasPrefix(path, "/dns_records/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/dns_records/")
		f.records = slices.DeleteFunc(f.records, func(x cfRecord) bool { return x.ID == id })
		ok(map[string]any{"id": id})
	case path == "/dnssec" && r.Method == http.MethodGet:
		ok(f.dnssec)
	case path == "/dnssec" && r.Method == http.MethodPatch:
		var in struct {
			Status string `json:"status"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Status == "active" {
			f.dnssec = dnssecState{Status: "pending", DS: "example.com. 3600 IN DS 2371 13 2 ABCDEF", KeyTag: 2371}
		} else {
			f.dnssec = dnssecState{Status: "disabled"}
		}
		f.patches = append(f.patches, "dnssec")
		ok(f.dnssec)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":7003,"message":"no route"}]}`))
	}
}

// fakeDoH plays a public resolver with a JSON API.
type fakeDoH struct {
	mu      sync.Mutex
	answers map[string][]string // "name TYPE" -> data
	ad      bool
}

func (f *fakeDoH) set(name, typ string, data ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[name+" "+typ] = data
}

func (f *fakeDoH) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.URL.Query()
	typ := q.Get("type")
	num := 0
	for n, s := range typeNames {
		if s == typ {
			num = n
		}
	}
	ans := []map[string]any{}
	for _, d := range f.answers[q.Get("name")+" "+typ] {
		ans = append(ans, map[string]any{"name": q.Get("name"), "type": num, "data": d})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"Status": 0, "AD": f.ad, "Answer": ans})
}

// testCA issues certificates for the TLS test servers.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pool *x509.CertPool
}

func newTestCA(t *testing.T) *testCA {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &testCA{cert: cert, key: key, pool: pool}
}

func (ca *testCA) leaf(t *testing.T, names []string, notAfter time.Time) tls.Certificate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: names[0]},
		DNSNames: names, NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// tlsServer serves HTTPS with this certificate and minimum TLS version and
// answers every request with code.
func tlsServer(t *testing.T, cert tls.Certificate, minVersion uint16, code int) string {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: minVersion} //nolint:gosec // the test needs old versions
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

type harness struct {
	cf   *fakeCF
	doh  *fakeDoH
	ca   *testCA
	p    *Cloudflare
	env  Env
	dial map[string]string // address asked -> test listener
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{cf: newFakeCF(), doh: &fakeDoH{answers: map[string][]string{}}, ca: newTestCA(t), dial: map[string]string{}}
	api := httptest.NewServer(h.cf)
	t.Cleanup(api.Close)
	doh := httptest.NewServer(h.doh)
	t.Cleanup(doh.Close)
	n := &Net{HTTP: doh.Client(), DoH: []string{doh.URL}, Roots: h.ca.pool, Now: time.Now,
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			to, ok := h.dial[addr]
			if !ok {
				return nil, errors.New("unreachable: " + addr)
			}
			var d net.Dialer
			return d.DialContext(ctx, network, to)
		}}
	h.p = &Cloudflare{C: &cloudflare.Client{Base: api.URL, Token: "t", HTTP: api.Client()}, ZoneID: "z1"}
	h.env = Env{Zone: "example.com", Names: []string{"app.example.com"}, Issuers: []string{"letsencrypt.org"},
		Origins: []Origin{{Host: "npm1", Addr: "10.42.0.11"}, {Host: "npm2", Addr: "10.42.0.12"}}, Net: n}
	return h
}

func item(t *testing.T, items []Item, key string) Item {
	t.Helper()
	i := slices.IndexFunc(items, func(it Item) bool { return it.Key == key })
	if i < 0 {
		t.Fatalf("no item %s in %+v", key, items)
	}
	return items[i]
}

func TestCloudflareScan(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	good := h.ca.leaf(t, []string{"app.example.com"}, time.Now().Add(60*24*time.Hour))
	h.dial["10.42.0.11:443"] = tlsServer(t, good, tls.VersionTLS12, 200)
	h.dial["10.42.0.12:443"] = tlsServer(t, good, tls.VersionTLS12, 200)

	items, err := h.p.Scan(ctx, h.env)
	if err != nil {
		t.Fatal(err)
	}
	if it := item(t, items, KeyMinTLS); it.State != StateProposal || it.Current != "1.0" || it.Proposed != "1.2" {
		t.Errorf("min_tls: %+v", it)
	}
	if it := item(t, items, KeySSLMode); it.State != StateProposal || it.Proposed != "strict" {
		t.Errorf("ssl_mode with valid origin certificates: %+v", it)
	}
	if it := item(t, items, KeyCAA); it.State != StateProposal || it.Proposed != "0 issue \"letsencrypt.org\"\n0 issuewild \"letsencrypt.org\"" {
		t.Errorf("caa: %+v", it)
	}
	if it := item(t, items, KeyDMARC); it.State != StateProposal || it.Reason != ReasonNoMail || !strings.Contains(it.Proposed, "p=reject") {
		t.Errorf("dmarc without mail: %+v", it)
	}
	if it := item(t, items, KeyDNSSEC); it.State != StateProposal || !it.Warn || it.Risk != RiskHigh {
		t.Errorf("dnssec: %+v", it)
	}
	// HSTS and Always Use HTTPS are shown, never proposed.
	for _, k := range []string{KeyHSTS, KeyAlwaysHTTPS} {
		if it := item(t, items, k); it.State != StateInfo || it.Reason != ReasonNotTouched || it.Proposed != "" {
			t.Errorf("%s must be info only: %+v", k, it)
		}
	}
	if it := item(t, items, KeyHSTS); !it.Warn || it.Current != "off" {
		t.Errorf("hsts: %+v", it)
	}

	// With MX records the zone sends mail: DMARC starts at p=none.
	h.cf.records = append(h.cf.records, cfRecord{ID: "mx", Type: "MX", Name: "example.com", Content: "mail.example.com"})
	h.env.DMARCReport = "dmarc@example.com"
	items, _ = h.p.Scan(ctx, h.env)
	if it := item(t, items, KeyDMARC); it.Reason != ReasonMailInUse || it.Proposed != "v=DMARC1; p=none; rua=mailto:dmarc@example.com" {
		t.Errorf("dmarc with mail: %+v", it)
	}

	// One node with a certificate that is about to expire blocks strict mode.
	soon := h.ca.leaf(t, []string{"app.example.com"}, time.Now().Add(3*24*time.Hour))
	h.dial["10.42.0.12:443"] = tlsServer(t, soon, tls.VersionTLS12, 200)
	items, _ = h.p.Scan(ctx, h.env)
	it := item(t, items, KeySSLMode)
	if it.State != StateBlocked || it.Reason != ReasonCertCheck || len(it.Detail) != 1 || !strings.Contains(it.Detail[0], "npm2") {
		t.Errorf("ssl_mode with an expiring certificate: %+v", it)
	}
	// A certificate for another name blocks it as well.
	other := h.ca.leaf(t, []string{"other.example.com"}, time.Now().Add(60*24*time.Hour))
	h.dial["10.42.0.12:443"] = tlsServer(t, other, tls.VersionTLS12, 200)
	items, _ = h.p.Scan(ctx, h.env)
	if it := item(t, items, KeySSLMode); it.State != StateBlocked || !strings.Contains(strings.Join(it.Detail, " "), "npm2") {
		t.Errorf("ssl_mode with a wrong name: %+v", it)
	}
	// Without published names nothing can be checked.
	env := h.env
	env.Names = nil
	items, _ = h.p.Scan(ctx, env)
	if it := item(t, items, KeySSLMode); it.State != StateBlocked || it.Reason != ReasonNoNames {
		t.Errorf("ssl_mode without names: %+v", it)
	}

	// Existing CAA records are kept; only the missing ones are proposed.
	h.cf.records = append(h.cf.records, cfRecord{ID: "c1", Type: "CAA", Name: "example.com", Data: &CAA{Tag: "issue", Value: "letsencrypt.org"}})
	items, _ = h.p.Scan(ctx, h.env)
	if it := item(t, items, KeyCAA); it.Proposed != "0 issuewild \"letsencrypt.org\"" || it.Current != "0 issue \"letsencrypt.org\"" {
		t.Errorf("caa with one record: %+v", it)
	}
}

func TestCloudflareApplyRevertVerify(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	good := h.ca.leaf(t, []string{"app.example.com"}, time.Now().Add(60*24*time.Hour))
	for _, a := range []string{"10.42.0.11:443", "10.42.0.12:443"} {
		h.dial[a] = tlsServer(t, good, tls.VersionTLS12, 200)
	}
	// The public address of the name is the provider's edge.
	h.doh.set("app.example.com", "A", "198.51.100.7")
	h.dial["198.51.100.7:443"] = tlsServer(t, good, tls.VersionTLS10, 200)
	items, err := h.p.Scan(ctx, h.env)
	if err != nil {
		t.Fatal(err)
	}

	// Minimum TLS: applied, and the edge still accepting TLS 1.1 fails the
	// verification until it refuses it.
	before, after, err := h.p.Apply(ctx, h.env, item(t, items, KeyMinTLS))
	if err != nil || string(before) != `{"value":"1.0"}` || string(after) != `{"value":"1.2"}` {
		t.Fatalf("apply min_tls: %s %s %v", before, after, err)
	}
	if h.cf.settings["min_tls_version"] != "1.2" {
		t.Fatalf("min_tls not set: %v", h.cf.settings)
	}
	if v := h.p.Verify(ctx, h.env, KeyMinTLS, after); v.OK {
		t.Errorf("verify must fail while TLS 1.1 is accepted: %+v", v)
	}
	h.dial["198.51.100.7:443"] = tlsServer(t, good, tls.VersionTLS12, 200)
	if v := h.p.Verify(ctx, h.env, KeyMinTLS, after); !v.OK {
		t.Errorf("verify min_tls: %+v", v)
	}
	if err := h.p.Revert(ctx, h.env, KeyMinTLS, before, after); err != nil || h.cf.settings["min_tls_version"] != "1.0" {
		t.Errorf("revert min_tls: %v %v", err, h.cf.settings)
	}

	// SSL mode: a 526 through the edge means strict broke the site.
	_, after, err = h.p.Apply(ctx, h.env, item(t, items, KeySSLMode))
	if err != nil || h.cf.settings["ssl"] != "strict" {
		t.Fatalf("apply ssl_mode: %v %v", err, h.cf.settings)
	}
	if v := h.p.Verify(ctx, h.env, KeySSLMode, after); !v.OK {
		t.Errorf("verify ssl_mode: %+v", v)
	}
	h.dial["198.51.100.7:443"] = tlsServer(t, good, tls.VersionTLS12, 526)
	if v := h.p.Verify(ctx, h.env, KeySSLMode, after); v.OK || !strings.Contains(v.Detail[0], "526") {
		t.Errorf("verify ssl_mode with 526: %+v", v)
	}

	// CAA: two records with a comment, verified through public DNS, and
	// revert removes exactly those.
	h.cf.records = append(h.cf.records, cfRecord{ID: "keep", Type: "CAA", Name: "example.com", Data: &CAA{Tag: "iodef", Value: "mailto:x@example.com"}})
	_, after, err = h.p.Apply(ctx, h.env, item(t, items, KeyCAA))
	if err != nil {
		t.Fatal(err)
	}
	var created []cfRecord
	for _, r := range h.cf.records {
		if r.Comment == recordComment {
			created = append(created, r)
		}
	}
	if len(created) != 2 || created[0].Data.Tag != "issue" || created[1].Data.Tag != "issuewild" {
		t.Fatalf("caa records: %+v", h.cf.records)
	}
	if v := h.p.Verify(ctx, h.env, KeyCAA, after); v.OK {
		t.Errorf("verify caa before it is public: %+v", v)
	}
	// One resolver answers in presentation form, another in RFC 3597 form.
	h.doh.set("example.com", "CAA", `0 issue "letsencrypt.org"`, `\# 26 00 09 69 73 73 75 65 77 69 6c 64 6c 65 74 73 65 6e 63 72 79 70 74 2e 6f 72 67`)
	if v := h.p.Verify(ctx, h.env, KeyCAA, after); !v.OK {
		t.Errorf("verify caa: %+v", v)
	}
	if err := h.p.Revert(ctx, h.env, KeyCAA, nil, after); err != nil {
		t.Fatal(err)
	}
	if len(h.cf.records) != 1 || h.cf.records[0].ID != "keep" {
		t.Errorf("revert caa must only remove its own records: %+v", h.cf.records)
	}

	// DMARC.
	_, after, err = h.p.Apply(ctx, h.env, item(t, items, KeyDMARC))
	if err != nil {
		t.Fatal(err)
	}
	h.doh.set("_dmarc.example.com", "TXT", `"v=DMARC1; p=reject; sp=reject; " "adkim=s; aspf=s"`)
	if v := h.p.Verify(ctx, h.env, KeyDMARC, after); !v.OK {
		t.Errorf("verify dmarc: %+v", v)
	}

	// DNSSEC: pending until the DS is at the registrar and the resolver
	// validates; turning it off is refused while the DS is still public.
	_, after, err = h.p.Apply(ctx, h.env, item(t, items, KeyDNSSEC))
	if err != nil || h.cf.dnssec.Status != "pending" {
		t.Fatalf("apply dnssec: %v %+v", err, h.cf.dnssec)
	}
	v := h.p.Verify(ctx, h.env, KeyDNSSEC, after)
	if v.OK || len(v.Detail) != 2 || !strings.Contains(v.Detail[1], "IN DS 2371") {
		t.Errorf("verify dnssec without DS: %+v", v)
	}
	h.doh.set("example.com", "DS", "2371 13 2 abcdef")
	if v := h.p.Verify(ctx, h.env, KeyDNSSEC, after); v.OK {
		t.Errorf("verify dnssec without AD: %+v", v)
	}
	h.doh.ad = true
	if v := h.p.Verify(ctx, h.env, KeyDNSSEC, after); !v.OK {
		t.Errorf("verify dnssec: %+v", v)
	}
	if err := h.p.Revert(ctx, h.env, KeyDNSSEC, nil, after); !errors.Is(err, ErrDSStillPublished) {
		t.Errorf("revert dnssec with the DS still public: %v", err)
	}
	h.doh.set("example.com", "DS")
	if err := h.p.Revert(ctx, h.env, KeyDNSSEC, nil, after); err != nil || h.cf.dnssec.Status != "disabled" {
		t.Errorf("revert dnssec: %v %+v", err, h.cf.dnssec)
	}

	// Info items can never be applied.
	if _, _, err := h.p.Apply(ctx, h.env, Item{Key: KeyHSTS}); !errors.Is(err, ErrNotApplicable) {
		t.Errorf("apply hsts: %v", err)
	}
}

func TestCloudflareReadOnlyToken(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.cf.readOnly = true
	items, err := h.p.Scan(ctx, h.env)
	if err != nil {
		t.Fatal(err)
	}
	// Reading works with a read-only token; applying is refused by the
	// provider and nothing is half done.
	if _, _, err := h.p.Apply(ctx, h.env, item(t, items, KeyCAA)); err == nil {
		t.Fatal("apply with a read-only token must fail")
	}
	if len(h.cf.records) != 0 {
		t.Errorf("nothing may be created: %+v", h.cf.records)
	}
}

func TestParsers(t *testing.T) {
	for in, want := range map[string]CAA{
		`0 issue "letsencrypt.org"`: {Tag: "issue", Value: "letsencrypt.org"},
		`128 issuewild "pki.goog"`:  {Flags: 128, Tag: "issuewild", Value: "pki.goog"},
		`\# 22 00 05 69 73 73 75 65 6c 65 74 73 65 6e 63 72 79 70 74 2e 6f 72 67`: {Tag: "issue", Value: "letsencrypt.org"},
	} {
		got, err := ParseCAA(in)
		if err != nil || got != want {
			t.Errorf("ParseCAA(%q) = %+v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "issue", `\# 2 00`, "x issue y"} {
		if _, err := ParseCAA(bad); err == nil {
			t.Errorf("ParseCAA(%q) must fail", bad)
		}
	}
	if got := TXTValue(`"v=DMARC1; " "p=none"`); got != "v=DMARC1; p=none" {
		t.Errorf("TXTValue: %q", got)
	}
	if got := dmarcPolicy("v=DMARC1; P = Quarantine; rua=mailto:x@example.com"); got != "quarantine" {
		t.Errorf("dmarcPolicy: %q", got)
	}
}

// Every published name is checked before strict mode is proposed.
func TestSSLModeChecksEveryName(t *testing.T) {
	h := newHarness(t)
	h.env.Origins = h.env.Origins[:1]
	h.env.Names = nil
	for i := range 60 {
		h.env.Names = append(h.env.Names, fmt.Sprintf("app%02d.example.com", i))
	}
	h.dial["10.42.0.11:443"] = tlsServer(t, h.ca.leaf(t, h.env.Names[:59], time.Now().Add(60*24*time.Hour)), tls.VersionTLS12, 200)
	it, err := h.p.scanSSLMode(context.Background(), h.env)
	if err != nil || it.State != StateBlocked || !strings.Contains(strings.Join(it.Detail, " "), "app59.example.com") {
		t.Errorf("one bad name out of 60: %+v %v", it, err)
	}
}

// A policy on the zone counts for every name below it, so mail on a subdomain
// is mail in use.
func TestDMARCMailOnSubdomain(t *testing.T) {
	var fill []cfRecord
	for i := range 150 {
		fill = append(fill, cfRecord{Type: "TXT", Name: fmt.Sprintf("t%d.example.com", i), Content: `"x"`})
	}
	for name, rs := range map[string][]cfRecord{
		"mx":  {{Type: "MX", Name: "mail.example.com", Content: "mx.example.org"}},
		"spf": append(fill, cfRecord{Type: "TXT", Name: "news.example.com", Content: `"v=spf1 include:_spf.example.org ~all"`}),
	} {
		h := newHarness(t)
		h.cf.records = rs
		it, err := h.p.scanDMARC(context.Background(), h.env)
		if err != nil || it.Reason != ReasonMailInUse || strings.Contains(it.Proposed, "reject") {
			t.Errorf("%s on a subdomain: %+v %v", name, it, err)
		}
	}
}

// A resolver that does not answer says nothing about the DS record.
func TestDNSSECActiveWithoutResolver(t *testing.T) {
	h := newHarness(t)
	h.cf.dnssec = dnssecState{Status: "active", KeyTag: 2371}
	it, err := h.p.scanDNSSEC(context.Background(), h.env)
	if err != nil || it.State != StateInfo || it.Reason != ReasonDSMissing {
		t.Errorf("active without DS: %+v %v", it, err)
	}
	h.env.Net.DoH = []string{"http://127.0.0.1:1"}
	if it, err = h.p.scanDNSSEC(context.Background(), h.env); err != nil || it.State != StateOK {
		t.Errorf("active without a resolver: %+v %v", it, err)
	}
}
