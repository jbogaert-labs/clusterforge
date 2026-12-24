package monproxy

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// A secret macro can be part of the address of a check. The error of the
// item, which everyone reads, says what went wrong without the address.
func TestErrorsWithoutAddress(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	dead := srv.URL + "/?key=geheim"
	for _, r := range []monitor.CheckRequest{
		{Key: "http.status[" + dead + "]"},
		{Key: "http.time[" + dead + "]"},
		{Key: "http.status[geheim://x/]"},
		{Key: "tls.cert.days[ftp://geheim]"},
		{Key: "app.health", Params: map[string]any{"url": dead}},
		{Key: "app.health", Params: map[string]any{"url": srv.URL, "query_fields": []any{map[string]any{"name": "key", "value": "geheim"}}}},
		{Key: "app.health", Params: map[string]any{"url": "geheim://x/"}},
		{Key: monitor.ScenarioKeyName, Params: map[string]any{"scenario": map[string]any{"steps": []any{map[string]any{"name": "login", "url": dead}}}}},
		{Key: "jmx[java.lang:type=Memory,HeapMemoryUsage]", Params: map[string]any{"jolokia_url": dead}},
		{Key: "db.odbc.select[x,,postgres://app:geheim@db:poort/app]", Params: map[string]any{"params": "SELECT 1"}},
	} {
		r.Timeout = 5
		v, err := runCheck(t.Context(), r)
		if err != nil {
			v += err.Error()
		}
		if v == "" || strings.Contains(v, "geheim") {
			t.Errorf("%s %v: %s", r.Key, r.Params, v)
		}
	}
}
