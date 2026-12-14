package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func pageAgent(t *testing.T, h http.HandlerFunc) *Agent {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	return &Agent{Log: slog.New(slog.DiscardHandler), WebDial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}}
}

func unzip(t *testing.T, data []byte) map[string]string {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range r.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		out[f.Name] = string(b)
	}
	return out
}

func TestPageCapturesHTMLAndCSS(t *testing.T) {
	var hosts []string
	a := pageAgent(t, func(w http.ResponseWriter, r *http.Request) {
		hosts = append(hosts, r.Host)
		switch r.URL.Path {
		case "/":
			http.Redirect(w, r, "/login/", http.StatusFound)
		case "/login/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<html><head><title>NPM</title>
<link rel="stylesheet" href="../static/css/app.css?v=2">
<link rel="stylesheet" href="https://cdn.example.com/x.css">
<link rel="stylesheet" href="/weg.css">
<link rel="icon" href="/favicon.ico"></head><body class="kaart">hoi</body></html>`)
		case "/static/css/app.css":
			_, _ = io.WriteString(w, `@import "deel.css"; .a{background:url(../img/logo.png)} @font-face{src:url("/fonts/f.woff2")}`)
		case "/static/css/deel.css":
			_, _ = io.WriteString(w, `.b{color:red}`)
		case "/static/img/logo.png", "/fonts/f.woff2":
			_, _ = io.WriteString(w, "BIN")
		default:
			http.NotFound(w, r)
		}
	})
	res := a.web(context.Background(), protocol.WebRequest{Op: protocol.WebOpPage, Page: &protocol.WebPage{Port: 81, Host: "nginx.jbogaert.be"}})
	p := res.Page
	if res.Error != "" || p == nil {
		t.Fatalf("%+v", res)
	}
	if p.Status != 200 || p.FinalPath != "/login/" || p.Title != "NPM" || p.Sheets != 2 || p.Assets != 2 || p.SHA256 == "" {
		t.Fatalf("%+v", p)
	}
	for _, h := range hosts {
		if h != "nginx.jbogaert.be" {
			t.Fatalf("Host %q", h)
		}
	}
	if len(p.Missing) != 2 || !strings.Contains(p.Missing[0], "cdn.example.com") || p.Missing[1] != "/weg.css (http 404)" {
		t.Errorf("missing %v", p.Missing)
	}
	files := unzip(t, p.Zip)
	var sheet string
	for name, body := range files {
		if strings.HasPrefix(name, "static/css/app-") {
			sheet = name
			if !strings.Contains(body, `@import "deel.css"`) || !strings.Contains(body, `url("../../fonts/f.woff2")`) {
				t.Errorf("css %q", body)
			}
		}
	}
	if sheet == "" || files["static/css/deel.css"] != ".b{color:red}" || files["static/img/logo.png"] != "BIN" || files["fonts/f.woff2"] != "BIN" {
		t.Fatalf("zip %v", files)
	}
	if !strings.Contains(files["index.html"], `href="`+sheet+`"`) || !strings.Contains(files["index.html"], "https://cdn.example.com/x.css") {
		t.Errorf("html %s", files["index.html"])
	}

	// Zelfde inhoud = zelfde controlesom.
	again := a.web(context.Background(), protocol.WebRequest{Op: protocol.WebOpPage, Page: &protocol.WebPage{Port: 81, Host: "nginx.jbogaert.be"}})
	if again.Page == nil || again.Page.SHA256 != p.SHA256 {
		t.Errorf("sha %+v", again.Page)
	}
}

func TestPageStopsAtAnotherHost(t *testing.T) {
	a := pageAgent(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://auth.jbogaert.be/flows/login/?next="+url.QueryEscape("/x"), http.StatusFound)
	})
	res := a.web(context.Background(), protocol.WebRequest{Op: protocol.WebOpPage, Page: &protocol.WebPage{Port: 80, Host: "grafana.jbogaert.be"}})
	if res.Error != "" || res.Page == nil || res.Page.OffHost != "https://auth.jbogaert.be/flows/login/" || res.Page.Zip != nil {
		t.Fatalf("%+v %+v", res, res.Page)
	}
}

func TestPageErrors(t *testing.T) {
	a := pageAgent(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "kapot", http.StatusBadGateway) })
	res := a.web(context.Background(), protocol.WebRequest{Op: protocol.WebOpPage, Page: &protocol.WebPage{Port: 80, Host: "x.jbogaert.be"}})
	if !strings.Contains(res.Error, "http 502") {
		t.Fatalf("%+v", res)
	}
	bad := protocol.WebRequest{Op: protocol.WebOpPage, Page: &protocol.WebPage{Port: 80, Host: "*.jbogaert.be"}}
	if bad.Validate() == nil {
		t.Error("wildcard host aanvaard")
	}
	bad.Page = &protocol.WebPage{Port: 80, Host: "x.jbogaert.be", Path: "/../etc"}
	if bad.Validate() == nil {
		t.Error("pad met .. aanvaard")
	}
}

func TestRelPath(t *testing.T) {
	for _, c := range [][3]string{
		{"static/css/a.css", "static/css/b.css", "b.css"},
		{"static/css/a.css", "fonts/f.woff2", "../../fonts/f.woff2"},
		{"a.css", "img/x.png", "img/x.png"},
		{"static/a.css", "static/img/x.png", "img/x.png"},
	} {
		if got := relPath(c[0], c[1]); got != c[2] {
			t.Errorf("relPath(%s, %s) = %s, wil %s", c[0], c[1], got, c[2])
		}
	}
}

func TestIsShell(t *testing.T) {
	spa := `<html><head><title>Home Assistant</title><script src="/app.js"></script></head><body><home-assistant></home-assistant><noscript>JavaScript nodig</noscript><script>boot()</script></body></html>`
	if !isShell([]byte(spa)) {
		t.Error("SPA niet herkend")
	}
	page := `<html><head><script src="/x.js"></script></head><body><h1>Inloggen</h1><p>Welkom bij Nginx Proxy Manager, meld je aan om verder te gaan.</p></body></html>`
	if isShell([]byte(page)) {
		t.Error("gewone pagina als shell gezien")
	}
	if isShell([]byte(`<html><body></body></html>`)) {
		t.Error("zonder script is het geen SPA")
	}
}

// V6 (cssthema): CSS via <link rel="preload" as="style"> en CSS die een script pas later
// laadt (code-splitting) gaan mee; een gok die niet bestaat is geen ontbrekende stylesheet.
func TestPageTakesPreloadAndLaterCSS(t *testing.T) {
	a := pageAgent(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<html><head><title>App</title>
<link rel="preload" as="style" href="/assets/vooraf.css">
<script type="module" src="/assets/index-1.js"></script>
<script src="https://cdn.example.com/x.js"></script></head><body><div id="app"></div></body></html>`)
		case "/assets/vooraf.css":
			_, _ = io.WriteString(w, `.vooraf{color:red}`)
		case "/assets/index-1.js":
			_, _ = io.WriteString(w, `const m=["assets/Tabel-9.css","./assets/Dialoog-2.css?v=1","assets/weg.css"];import("./Tabel-9.js")`)
		case "/assets/Tabel-9.css":
			_, _ = io.WriteString(w, `.list-table{background:#fff}`)
		case "/assets/Dialoog-2.css":
			_, _ = io.WriteString(w, `.dialoog{background:#fff}`)
		default:
			http.NotFound(w, r)
		}
	})
	res := a.web(context.Background(), protocol.WebRequest{Op: protocol.WebOpPage, Page: &protocol.WebPage{Port: 81, Host: "app.jbogaert.be"}})
	p := res.Page
	if res.Error != "" || p == nil {
		t.Fatalf("%+v", res)
	}
	if p.Sheets != 3 || len(p.Missing) != 0 {
		t.Fatalf("sheets %d missing %v", p.Sheets, p.Missing)
	}
	files := unzip(t, p.Zip)
	if files["assets/vooraf.css"] != ".vooraf{color:red}" || files["assets/Tabel-9.css"] == "" {
		t.Fatalf("zip %v", files)
	}
	index := files["index.html"]
	if !strings.Contains(index, `<link rel="stylesheet" href="assets/vooraf.css">`) ||
		!strings.Contains(index, `href="assets/Tabel-9.css" data-later>`) ||
		!strings.Contains(index, `data-later></head>`) {
		t.Errorf("html %s", index)
	}
}
