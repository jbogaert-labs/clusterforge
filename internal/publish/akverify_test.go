package publish

import (
	"errors"
	"testing"
)

// Bug 13/12 (modlab): na de forward auth draaide "Achter Authentik" terug
// door een te strikte vergelijking van advanced_config en een tijdelijke 500.

func TestSameAdvanced(t *testing.T) {
	snip := AuthentikSnippet("http://192.168.103.244:9000")
	css := "location /cf-theme.css {\n    alias /data/x.css;\n}"
	cases := []struct {
		name string
		a, b any
		want bool
	}{
		{"gelijk", snip, snip, true},
		{"crlf en witruimte", snip, "  " + replaceNL(snip, "\r\n") + "\n\n\n", true},
		{"tabs en spaties", "proxy_pass  http://x;\n", "\tproxy_pass http://x;", true},
		{"volgorde blokken", css + "\n\n" + snip, snip + "\n" + css, true},
		{"leeg en nil", "", nil, true},
		{"echt anders", snip, css, false},
		{"regel extra", css, css + "\nreturn 403;", false},
	}
	for _, c := range cases {
		if got := sameAdvanced(c.a, c.b); got != c.want {
			t.Errorf("%s: sameAdvanced = %v, wil %v", c.name, got, c.want)
		}
	}
}

func replaceNL(s, nl string) string {
	out := ""
	for _, r := range s {
		if r == '\n' {
			out += nl
			continue
		}
		out += string(r)
	}
	return out
}

func TestAKTransient(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("adres: https://modlab.jbogaert.be/ gaf HTTP 500 (doel niet bereikbaar?)"), true},
		{errors.New("adres: https://x/ stuurt niet door naar Authentik (HTTP 200 )"), true},
		{errors.New("adres: https://x/ gaf HTTP 502 (doel niet bereikbaar?); adres: https://x/ stuurt niet door naar Authentik (HTTP 200 )"), true},
		{errors.New("NPM gaf andere waarden terug voor advanced_config; adres: https://x/ gaf HTTP 500 (doel niet bereikbaar?)"), false},
		{errors.New("NPM meldt een nginx-fout: x"), false},
	}
	for _, c := range cases {
		if got := akTransient(c.err); got != c.want {
			t.Errorf("akTransient(%v) = %v, wil %v", c.err, got, c.want)
		}
	}
}

func TestWithOutpost(t *testing.T) {
	old, nw := "http://192.168.103.244:9000", "http://192.168.103.240:9000"
	adv := "css\n" + AuthentikSnippet(old)
	got := withOutpost(adv, old, nw)
	if got != "css\n"+AuthentikSnippet(nw) {
		t.Fatalf("outpost niet vervangen:\n%s", got)
	}
	if withOutpost(adv, old, old) != adv || withOutpost(adv, "", nw) != adv {
		t.Fatal("zonder wissel moet de Advanced gelijk blijven")
	}
	for code, want := range map[int]bool{401: true, 302: true, 200: true, 403: true, 400: false, 404: false, 500: false, 0: false} {
		if outpostKnows(code) != want {
			t.Errorf("outpostKnows(%d) = %v", code, !want)
		}
	}
	if m := akoLine.FindStringSubmatch("CFAKO http://192.168.103.240:9000 401"); m == nil || m[1] != nw || m[2] != "401" {
		t.Errorf("CFAKO-regel niet gelezen: %v", m)
	}
}
