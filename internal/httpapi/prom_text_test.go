package httpapi

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

var (
	promNameRe   = regexp.MustCompile(`^clusterforge_[a-z0-9_]+$`)
	promSampleRe = regexp.MustCompile(`^([a-zA-Z_:][a-zA-Z0-9_:]*)(\{(.*)\})? (\S+)$`)
	promLabelRe  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*="(?:[^"\\\n]|\\["\\n])*"$`)
)

// checkPromText legt de regels van het tekstformaat van Prometheus op:
// HELP en TYPE één keer per naam en vóór de waarden, de waarden van een
// naam bij elkaar, geldige namen en labels en een getal als waarde.
func checkPromText(t *testing.T, body string) {
	t.Helper()
	help, done := map[string]bool{}, map[string]bool{}
	typ := map[string]string{}
	cur := ""
	for i, line := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
		where := "regel " + strconv.Itoa(i+1) + ": " + line
		if rest, ok := strings.CutPrefix(line, "# HELP "); ok {
			name, _, _ := strings.Cut(rest, " ")
			if help[name] {
				t.Errorf("tweede HELP: %s", where)
			}
			help[name] = true
			continue
		}
		if rest, ok := strings.CutPrefix(line, "# TYPE "); ok {
			name, kind, _ := strings.Cut(rest, " ")
			if typ[name] != "" {
				t.Errorf("tweede TYPE: %s", where)
			}
			if kind != "gauge" && kind != "counter" && kind != "histogram" {
				t.Errorf("soort %q: %s", kind, where)
			}
			typ[name] = kind
			continue
		}
		m := promSampleRe.FindStringSubmatch(line)
		if m == nil {
			t.Errorf("geen geldige regel: %s", where)
			continue
		}
		name := m[1]
		// Een histogram schrijft naam_bucket, naam_sum en naam_count.
		for _, suf := range []string{"_bucket", "_sum", "_count"} {
			if base, ok := strings.CutSuffix(name, suf); ok && typ[base] == "histogram" {
				name = base
			}
		}
		if !promNameRe.MatchString(name) || strings.HasPrefix(name, "clusterforge_clusterforge_") {
			t.Errorf("naam: %s", where)
		}
		if typ[name] == "" || !help[name] {
			t.Errorf("zonder HELP of TYPE ervoor: %s", where)
		}
		if name != cur {
			if done[name] {
				t.Errorf("waarden van %s staan niet bij elkaar: %s", name, where)
			}
			if cur != "" {
				done[cur] = true
			}
			cur = name
		}
		if m[3] != "" {
			for _, l := range splitPromLabels(m[3]) {
				if !promLabelRe.MatchString(l) {
					t.Errorf("label %q: %s", l, where)
				}
			}
		}
		if _, err := strconv.ParseFloat(m[4], 64); err != nil {
			t.Errorf("waarde: %s", where)
		}
	}
}

// splitPromLabels knipt a="x",b="y" op de komma's buiten de aanhalingstekens.
func splitPromLabels(s string) []string {
	var out []string
	start, in, esc := 0, false, false
	for i, r := range s {
		switch {
		case esc:
			esc = false
		case r == '\\':
			esc = true
		case r == '"':
			in = !in
		case r == ',' && !in:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// Backlog 173: /metrics is als geheel geldige Prometheus-tekst, met zo veel
// mogelijk soorten metrieken gevuld.
func TestPromMetricsText(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	e.api.loginLimiter = newIPLimiter(time.Millisecond, 1000)
	e.api.ssoLimiter = newIPLimiter(time.Millisecond, 1000)
	e.createUser("morgan", "een-lang-wachtwoord", store.UserRoleAdmin)
	for range auth.GuardUserMax {
		e.client().login("morgan", "fout-wachtwoord", "")
	}
	var cid string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('media', 'Media "thuis"', 'generic', 'prod', 'down') RETURNING id`).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO test_runs (kind, cluster_id, definition, result, finished_at) VALUES ('backup.verify', '` + cid + `', '{}', 'pass', now())`,
		`INSERT INTO security_findings (kind, subject, key, severity, title) VALUES ('port', '10.0.0.5', 'a', 'hoog', 'Telnet open')`,
		`UPDATE syslog_forward SET enabled = true, address = 'siem:6514', failing_since = now()`,
	} {
		if _, err := e.pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	var tok struct {
		Token string `json:"token"`
	}
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "scraper", "scopes": []string{"metrics"}}, &tok); s != http.StatusCreated {
		t.Fatalf("token: %d", s)
	}
	req, _ := http.NewRequest("GET", c.base+"/api/v1/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+tok.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
	body := string(b)
	for _, want := range []string{"clusterforge_login_blocks{", "clusterforge_backup_verify_ok{", "clusterforge_security_findings_open{", "clusterforge_syslog_forward_ok "} {
		if !strings.Contains(body, want) {
			t.Errorf("mist %s", want)
		}
	}
	checkPromText(t, body)
}

// De controle zelf: ze moet de fout van #431 en andere vangen.
func TestCheckPromTextCatches(t *testing.T) {
	for name, bad := range map[string]string{
		"dubbel voorvoegsel": "# HELP clusterforge_clusterforge_x x\n# TYPE clusterforge_clusterforge_x gauge\nclusterforge_clusterforge_x 1\n",
		"geen TYPE":          "# HELP clusterforge_x x\nclusterforge_x 1\n",
		"twee keer HELP":     "# HELP clusterforge_x x\n# HELP clusterforge_x x\n# TYPE clusterforge_x gauge\nclusterforge_x 1\n",
		"niet bij elkaar":    "# HELP clusterforge_x x\n# TYPE clusterforge_x gauge\n# HELP clusterforge_y y\n# TYPE clusterforge_y gauge\nclusterforge_x 1\nclusterforge_y 1\nclusterforge_x 2\n",
		"label":              "# HELP clusterforge_x x\n# TYPE clusterforge_x gauge\nclusterforge_x{a=\"b\"c\"} 1\n",
		"waarde":             "# HELP clusterforge_x x\n# TYPE clusterforge_x gauge\nclusterforge_x een\n",
	} {
		ft := &testing.T{}
		done := make(chan struct{})
		go func() { defer close(done); checkPromText(ft, bad) }()
		<-done
		if !ft.Failed() {
			t.Errorf("%s: niet gevangen", name)
		}
	}
}
