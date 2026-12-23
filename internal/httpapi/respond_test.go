package httpapi

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/config"
)

func TestDecodeMax(t *testing.T) {
	body := `{"data":"` + strings.Repeat("x", 2<<20) + `"}`
	run := func(limit int64) (int, int) {
		rec := httptest.NewRecorder()
		var in struct {
			Data string `json:"data"`
		}
		decodeMax(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), &in, limit)
		return rec.Code, len(in.Data)
	}
	if code, n := run(4 << 20); code != http.StatusOK || n != 2<<20 {
		t.Fatalf("2 MB with a limit of 4 MB: %d, %d bytes", code, n)
	}
	if code, _ := run(maxBodyBytes); code != http.StatusBadRequest {
		t.Fatalf("2 MB with the normal limit: %d", code)
	}
}

// A body that arrives slower than the read limit of the server is accepted
// only by a handler that asked for more time.
func TestAllowSlowUpload(t *testing.T) {
	read := func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			w.WriteHeader(http.StatusRequestTimeout)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/normal", read)
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		allowSlowUpload(w)
		read(w, r)
	})
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.ReadTimeout = 200 * time.Millisecond
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	defer srv.Close()
	send := func(path string) string {
		c, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		_, _ = io.WriteString(c, "POST "+path+" HTTP/1.1\r\nHost: x\r\nConnection: close\r\nContent-Length: 2\r\n\r\na")
		time.Sleep(600 * time.Millisecond)
		_, _ = io.WriteString(c, "b")
		b, _ := io.ReadAll(c)
		return string(b)
	}
	if got := send("/slow"); !strings.HasPrefix(got, "HTTP/1.1 200") {
		t.Fatalf("slow upload: %q", got)
	}
	if got := send("/normal"); strings.HasPrefix(got, "HTTP/1.1 200") {
		t.Fatalf("the read limit does not work in this test: %q", got)
	}
}

func TestSecureCookie(t *testing.T) {
	s := &Server{cfg: config.Config{}}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if s.secureCookie(r) {
		t.Fatal("plain http without the setting must not get a Secure cookie")
	}
	r.TLS = &tls.ConnectionState{}
	if !s.secureCookie(r) {
		t.Fatal("a request over TLS must get a Secure cookie")
	}
}
