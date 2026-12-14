package agent

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// contractZip is de zip die cssthema in zijn eigen test importeert
// (backend/tests/fixtures/clusterforge/contract.zip). Verandert de vorm
// van de zip, zet hem dan opnieuw met CF_UPDATE_CONTRACT=1 en kopieer hem
// naar cssthema: zo blijven agent en import het eens.
const contractZip = "testdata/cssthema-contract.zip"

func contractSite(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/":
		http.Redirect(w, r, "/login/", http.StatusFound)
	case "/login/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!DOCTYPE html><html><head><meta charset="utf-8"><title>Contract</title>
<link rel="stylesheet" href="../static/css/app.css?v=2">
<link rel="stylesheet" href="/static/css/thema.css">
<script src="/static/js/app.js"></script></head>
<body class="login-pagina"><main id="inhoud" class="kaart">Inloggen</main></body></html>`)
	case "/static/css/app.css":
		_, _ = io.WriteString(w, `@import "deel.css";
:root{--merk:#3366ff}
.kaart{background:url(../img/logo.png) no-repeat;color:var(--merk)}
@font-face{font-family:Contract;src:url("/fonts/contract.woff2") format("woff2")}`)
	case "/static/css/deel.css":
		_, _ = io.WriteString(w, `.login-pagina{margin:0}`)
	case "/static/css/thema.css":
		_, _ = io.WriteString(w, `#inhoud{padding:1rem}`)
	case "/static/img/logo.png":
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	case "/fonts/contract.woff2":
		_, _ = io.WriteString(w, "wOF2")
	case "/static/js/app.js":
		_, _ = io.WriteString(w, "console.log(1)")
	default:
		http.NotFound(w, r)
	}
}

func TestPageContractFixture(t *testing.T) {
	a := pageAgent(t, contractSite)
	res := a.web(context.Background(), protocol.WebRequest{Op: protocol.WebOpPage, Page: &protocol.WebPage{Port: 80, Host: "contract.jbogaert.be"}})
	if res.Error != "" || res.Page == nil {
		t.Fatalf("%+v", res)
	}
	if os.Getenv("CF_UPDATE_CONTRACT") == "1" {
		if err := os.WriteFile(filepath.FromSlash(contractZip), res.Page.Zip, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(filepath.FromSlash(contractZip))
	if err != nil {
		t.Fatal(err)
	}
	got, exp := unzip(t, res.Page.Zip), unzip(t, want)
	if len(got) != len(exp) {
		t.Fatalf("bestanden %v, verwacht %v (CF_UPDATE_CONTRACT=1 en kopieer naar cssthema)", keys(got), keys(exp))
	}
	for name, body := range exp {
		if got[name] != body {
			t.Errorf("%s verschilt van de contract-zip (CF_UPDATE_CONTRACT=1 en kopieer naar cssthema)", name)
		}
	}
	if res.Page.Sheets != 3 || len(res.Page.Missing) != 0 {
		t.Errorf("%+v", res.Page)
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
