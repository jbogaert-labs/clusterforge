package publish

import (
	"strings"
	"testing"
)

func TestClientHeadersInEveryProxyingLocation(t *testing.T) {
	for name, adv := range map[string]string{
		"authentik":   AuthentikSnippet("http://192.0.2.10:9000"),
		"theme auth":  Theme{}.render(true, "app.example.com", "https://css.example.com/a.css", "http://192.0.2.10:9000"),
		"theme plain": Theme{}.render(false, "app.example.com", "https://css.example.com/a.css", ""),
		"fallback":    decorate(AuthentikSnippet("http://192.0.2.10:9000"), []string{"/api"}, &Fallback{Scheme: "http", Host: "192.0.2.20", Port: 80}),
	} {
		for _, loc := range locations(adv) {
			if !strings.Contains(loc, "proxy_pass") {
				continue
			}
			for _, h := range []string{"Host ", "X-Real-IP $remote_addr;", "X-Forwarded-For ", "X-Forwarded-Proto "} {
				if strings.Count(strings.ToLower(loc), "proxy_set_header "+strings.ToLower(h)) != 1 &&
					strings.Count(strings.ToLower(strings.Join(strings.Fields(loc), " ")), "proxy_set_header "+strings.ToLower(h)) != 1 {
					t.Errorf("%s: %q not exactly once:\n%s", name, h, loc)
				}
			}
		}
	}
}

func TestClientHeadersNotTwice(t *testing.T) {
	in := themeBegin + "\nlocation / {\n    proxy_pass $forward_scheme://$server:$port;\n    proxy_set_header Host $host;\n    proxy_set_header x-real-ip $http_x_real_ip;\n    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;\n}\n" + themeEnd
	own := "location /own {\n    proxy_pass http://192.0.2.30;\n}"
	got := withClientHeaders(own + "\n\n" + in)
	low := strings.ToLower(got)
	for _, h := range []string{"x-real-ip", "x-forwarded-for", "proxy_set_header host", "x-forwarded-proto"} {
		if strings.Count(low, h) != 1 {
			t.Fatalf("%s not exactly once:\n%s", h, got)
		}
	}
	if !strings.Contains(low, "x-real-ip $remote_addr;") {
		t.Fatalf("X-Real-IP from a header the visitor sends:\n%s", got)
	}
	if !strings.HasPrefix(got, own+"\n") {
		t.Fatalf("own lines changed:\n%s", got)
	}
	if again := withClientHeaders(got); again != got {
		t.Fatalf("not idempotent:\n%s\n---\n%s", got, again)
	}
}

// locations splits a config into its top-level location blocks.
func locations(adv string) []string {
	var out []string
	lines := strings.Split(adv, "\n")
	for i := 0; i < len(lines); i++ {
		if !locationOpen.MatchString(lines[i]) {
			continue
		}
		depth := 0
		for j := i; j < len(lines); j++ {
			depth += strings.Count(stripComment(lines[j]), "{") - strings.Count(stripComment(lines[j]), "}")
			if depth == 0 {
				out = append(out, strings.Join(lines[i:j+1], "\n"))
				i = j
				break
			}
		}
	}
	return out
}

func TestRemovedLines(t *testing.T) {
	have := "location /a {\n    proxy_pass http://192.0.2.1;\n}\n\nclient_max_body_size 0;\nadd_header X-Test 1;"
	want := "location /a {\n    proxy_pass http://192.0.2.1;\n}"
	got := removedLines(have, want)
	if len(got) != 2 || got[0] != "client_max_body_size 0;" || got[1] != "add_header X-Test 1;" {
		t.Fatalf("%q", got)
	}
	if removedLines(want, want) != nil {
		t.Fatal("nothing removed")
	}
}
