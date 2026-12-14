package cloudflare

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckRanges(t *testing.T) {
	r, err := CheckRanges(Ranges{V4: FallbackV4, V6: FallbackV6})
	if err != nil || len(r.V4) != len(FallbackV4) || len(r.V6) != len(FallbackV6) {
		t.Fatalf("ingebouwde lijst: %v %+v", err, r)
	}
	bad := map[string]Ranges{
		"te breed":    {V4: append([]string{"0.0.0.0/0"}, FallbackV4...), V6: FallbackV6},
		"privé":       {V4: append([]string{"192.168.0.0/16"}, FallbackV4...), V6: FallbackV6},
		"familie":     {V4: append([]string{"2400:cb00::/32"}, FallbackV4...), V6: FallbackV6},
		"geen net":    {V4: append([]string{"nope"}, FallbackV4...), V6: FallbackV6},
		"te weinig":   {V4: FallbackV4[:2], V6: FallbackV6},
		"leeg":        {},
		"v6 te breed": {V4: FallbackV4, V6: append([]string{"::/0"}, FallbackV6...)},
	}
	for name, in := range bad {
		if _, err := CheckRanges(in); err == nil {
			t.Errorf("%s: moet geweigerd worden", name)
		}
	}
}

func TestFetchRanges(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ips" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{"ipv4_cidrs": FallbackV4, "ipv6_cidrs": FallbackV6}})
	}))
	defer srv.Close()
	r, err := FetchRanges(context.Background(), srv.Client(), srv.URL)
	if err != nil || len(r.All()) != len(FallbackV4)+len(FallbackV6) {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestDecide(t *testing.T) {
	z := "jbogaert.be"
	cases := []struct {
		name          string
		target        string
		exact, wild   []Record
		op, typ, cont string
	}{
		{name: "nieuw", op: "create", typ: "CNAME", cont: "jbogaert.be"},
		{name: "nieuw met IP", target: "81.1.2.3", op: "create", typ: "A", cont: "81.1.2.3"},
		{name: "proxied", exact: []Record{{ID: "1", Type: "CNAME", Content: z, Proxied: true}}, op: "ok"},
		{name: "dns only", exact: []Record{{ID: "1", Type: "A", Content: "81.1.2.3"}}, op: "proxy"},
		{name: "proxied wildcard", wild: []Record{{Type: "A", Name: "*.jbogaert.be", Content: "81.1.2.3", Proxied: true}}, op: "ok"},
		{name: "wildcard dns only", wild: []Record{{Type: "A", Name: "*.jbogaert.be", Content: "81.1.2.3"}}, op: "create", typ: "CNAME"},
		{name: "txt, cname mag niet", exact: []Record{{Type: "TXT", Content: "x"}}, op: "conflict"},
		{name: "txt, A mag wel", target: "81.1.2.3", exact: []Record{{Type: "TXT", Content: "x"}}, op: "create", typ: "A"},
	}
	for _, c := range cases {
		d := Decide("app.jbogaert.be", z, c.target, c.exact, c.wild)
		if d.Op != c.op {
			t.Errorf("%s: op %s, wil %s (%s)", c.name, d.Op, c.op, d.Why)
			continue
		}
		if c.typ != "" && (d.Create == nil || d.Create.Type != c.typ || !d.Create.Proxied || d.Create.Name != "app.jbogaert.be") {
			t.Errorf("%s: record %+v", c.name, d.Create)
		}
		if c.cont != "" && d.Create.Content != c.cont {
			t.Errorf("%s: inhoud %s", c.name, d.Create.Content)
		}
	}
	if !Under("a.jbogaert.be", "jbogaert.be") || Under("a.jbogaert.bee", "jbogaert.be") || Under("x.be", "") {
		t.Error("Under")
	}
	if WildcardOf("a.b.jbogaert.be") != "*.b.jbogaert.be" {
		t.Error("WildcardOf")
	}
}

// De API van Cloudflare nagespeeld: zone, records, maken, proxied zetten.
func TestClient(t *testing.T) {
	var created, patched map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []any{map[string]any{"code": 9109, "message": "Invalid access token"}}})
			return
		}
		ok := func(res any) { _ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": res}) }
		switch {
		case r.URL.Path == "/zones":
			ok([]any{map[string]any{"id": "z1", "name": r.URL.Query().Get("name")}})
		case r.URL.Path == "/zones/z1/dns_records" && r.Method == http.MethodGet:
			if r.URL.Query().Get("name") == "oud.jbogaert.be" {
				ok([]any{map[string]any{"id": "r1", "type": "A", "name": "oud.jbogaert.be", "content": "81.1.2.3", "proxied": false}})
				return
			}
			ok([]any{})
		case r.URL.Path == "/zones/z1/dns_records" && r.Method == http.MethodPost:
			_ = json.NewDecoder(r.Body).Decode(&created)
			created["id"] = "r2"
			ok(created)
		case r.URL.Path == "/zones/z1/dns_records/r1" && r.Method == http.MethodPatch:
			_ = json.NewDecoder(r.Body).Decode(&patched)
			ok(map[string]any{"id": "r1", "type": "A", "name": "oud.jbogaert.be", "content": "81.1.2.3", "proxied": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	bad := &Client{Base: srv.URL, Token: "fout", HTTP: srv.Client()}
	if _, err := bad.ZoneID(ctx, "jbogaert.be"); err == nil || !strings.Contains(err.Error(), "DNS: Edit") {
		t.Errorf("fout token: %v", err)
	}
	c := &Client{Base: srv.URL, Token: "tok", HTTP: srv.Client()}
	zid, err := c.ZoneID(ctx, "jbogaert.be")
	if err != nil || zid != "z1" {
		t.Fatalf("zone: %v %s", err, zid)
	}
	ex, _ := c.Records(ctx, zid, "nieuw.jbogaert.be")
	d := Decide("nieuw.jbogaert.be", "jbogaert.be", "", ex, nil)
	if d.Op != "create" {
		t.Fatalf("%+v", d)
	}
	if _, err := c.Create(ctx, zid, *d.Create); err != nil || created["proxied"] != true || created["type"] != "CNAME" {
		t.Errorf("maken: %v %+v", err, created)
	}
	ex, _ = c.Records(ctx, zid, "oud.jbogaert.be")
	d = Decide("oud.jbogaert.be", "jbogaert.be", "", ex, nil)
	if d.Op != "proxy" {
		t.Fatalf("%+v", d)
	}
	if got, err := c.SetProxied(ctx, zid, d.Proxy[0].ID); err != nil || !got.Proxied || patched["proxied"] != true || len(patched) != 1 {
		t.Errorf("proxied: %v %+v %+v", err, got, patched)
	}
}

func TestRealIPConf(t *testing.T) {
	conf := RealIPConf(Ranges{V4: FallbackV4, V6: FallbackV6})
	for _, want := range []string{MarkBegin, MarkEnd, "set_real_ip_from 173.245.48.0/20;", "set_real_ip_from 2400:cb00::/32;", "real_ip_header CF-Connecting-IP;"} {
		if !strings.Contains(conf, want) {
			t.Errorf("mist %q", want)
		}
	}
	if strings.Contains(conf, "192.168.") || strings.Contains(conf, "10.0.0.0") {
		t.Error("alleen Cloudflare is vertrouwd")
	}
	if Hash(conf) == "" || Hash("") != "" || Hash(conf) == Hash(RealIPConf(Ranges{V4: FallbackV4[1:], V6: FallbackV6})) {
		t.Error("Hash")
	}
}

// Het script met een nagespeelde docker: blok erin met behoud van eigen
// inhoud, ongewijzigd, nginx -t faalt → terug, weghalen.
func TestRealIPScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("geen bash")
	}
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	bin := filepath.Join(dir, "bin")
	_ = os.MkdirAll(filepath.Join(data, "nginx", "custom"), 0o755)
	_ = os.MkdirAll(bin, 0o755)
	log := filepath.Join(dir, "docker.log")
	fake := `#!/bin/bash
echo "$*" >> ` + log + `
case "$1" in
  ps) echo "cf-npm-app-1 jc21/nginx-proxy-manager:2.12.6";;
  inspect) echo "` + data + `";;
  exec) if [ "$3" = nginx ] && [ "$4" = -t ]; then [ -n "${FAIL:-}" ] && { echo "nginx: [emerg] fout"; exit 1; }; echo ok; fi;;
esac
`
	_ = os.WriteFile(filepath.Join(bin, "docker"), []byte(fake), 0o755)
	run := func(conf string, env ...string) (string, error) {
		cmd := exec.Command("bash", "-c", RealIPScript(conf))
		cmd.Env = append(os.Environ(), append(env, "PATH="+bin+":"+os.Getenv("PATH"))...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	f := filepath.Join(data, "nginx", "custom", "server_proxy.conf")
	_ = os.WriteFile(f, []byte("# eigen regel\nadd_header X-Eigen 1;\n"), 0o644)
	conf := RealIPConf(Ranges{V4: FallbackV4, V6: FallbackV6})
	out, err := run(conf)
	if err != nil || !strings.Contains(out, "CFRI ok herladen") {
		t.Fatalf("eerste keer: %v %s", err, out)
	}
	b, _ := os.ReadFile(f)
	if !strings.HasPrefix(string(b), "# eigen regel\nadd_header X-Eigen 1;\n") || !strings.HasSuffix(string(b), conf) {
		t.Fatalf("inhoud:\n%s", b)
	}
	if out, _ := run(conf); !strings.Contains(out, "ongewijzigd") {
		t.Errorf("tweede keer: %s", out)
	}
	// Andere reeksen, maar nginx -t faalt: de vorige inhoud blijft.
	conf2 := RealIPConf(Ranges{V4: FallbackV4[1:], V6: FallbackV6})
	if out, err := run(conf2, "FAIL=1"); err == nil || !strings.Contains(out, "vorige inhoud staat terug") {
		t.Errorf("nginx -t faalt: %v %s", err, out)
	}
	if b2, _ := os.ReadFile(f); string(b2) != string(b) {
		t.Errorf("niet teruggezet:\n%s", b2)
	}
	// Weghalen: alleen de eigen regel blijft.
	if out, err := run(""); err != nil || !strings.Contains(out, "CFRI ok") {
		t.Fatalf("weghalen: %v %s", err, out)
	}
	if b3, _ := os.ReadFile(f); string(b3) != "# eigen regel\nadd_header X-Eigen 1;\n" {
		t.Errorf("na weghalen:\n%s", b3)
	}
	if l, _ := os.ReadFile(log); !strings.Contains(string(l), "exec cf-npm-app-1 nginx -s reload") {
		t.Errorf("niet herladen: %s", l)
	}
}
