package monproxy

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// TestWebChecks reads status, time, content and the certificate of a test
// server, through a redirect.
func TestWebChecks(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/old":
			http.Redirect(w, r, "/", http.StatusFound)
		case "/":
			_, _ = fmt.Fprint(w, "<h1>ClusterForge werkt</h1>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	// The test certificate is self-signed: the client of the check must
	// trust it for http.*; tls.cert.days does not verify.
	http.DefaultTransport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	defer func() { http.DefaultTransport.(*http.Transport).TLSClientConfig = nil }()
	u, _ := url.Parse(srv.URL)
	host, port, _ := net.SplitHostPort(u.Host)
	ctx := context.Background()
	for _, c := range []struct {
		key, want string
		err       bool
	}{
		{"http.status[" + srv.URL + "/old]", "200", false},
		{"http.status[" + srv.URL + "/nope]", "404", false},
		{"http.find[" + srv.URL + "/,werkt]", "1", false},
		{"http.find[" + srv.URL + "/,stuk]", "0", false},
		{"http.find[" + srv.URL + "/,(]", "", true},
		{"http.status[ftp://x/]", "", true},
		{"http.status[https://127.0.0.1:1/]", "", true},
		{"tls.cert.days[" + host + "," + port + "]", "", false},
		{"tls.cert.days[" + srv.URL + "/page]", "", false},
	} {
		v, err := runCheck(ctx, monitor.CheckRequest{Key: c.key, Timeout: 5})
		if c.err != (err != nil) {
			t.Errorf("%s: %q, %v", c.key, v, err)
			continue
		}
		if c.want != "" && v != c.want {
			t.Errorf("%s: %q, want %q", c.key, v, c.want)
		}
		if strings.HasPrefix(c.key, "tls.") {
			if d, err := strconv.Atoi(v); err != nil || d < 30 {
				t.Errorf("cert days: %q", v)
			}
		}
	}
	v, err := runCheck(ctx, monitor.CheckRequest{Key: "http.time[" + srv.URL + "/]", Timeout: 5})
	if f, perr := strconv.ParseFloat(v, 64); err != nil || perr != nil || f <= 0 {
		t.Errorf("http.time: %q, %v", v, err)
	}
}
