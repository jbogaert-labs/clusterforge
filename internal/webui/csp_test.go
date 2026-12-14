package webui

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPageCSP(t *testing.T) {
	body := `self.__next_f.push([1,"x"])`
	sum := sha256.Sum256([]byte(body))
	want := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	html := `<html><head><script src="/_next/a.js" async=""></script><script>` + body + `</script><script>` + body + `</script></head></html>`
	got := pageCSP([]byte(html))
	if !strings.Contains(got, "script-src 'self' "+want+";") {
		t.Fatalf("beleid: %s", got)
	}
	if strings.Count(got, "sha256-") != 1 {
		t.Fatalf("dubbele hash: %s", got)
	}
	if strings.Contains(got, "unsafe-inline'; img") && strings.Contains(strings.Split(got, "style-src")[0], "unsafe-inline") {
		t.Fatalf("unsafe-inline voor scripts: %s", got)
	}
	if pageCSP([]byte(`<p>geen scripts</p>`)) != BaseCSP {
		t.Fatal("zonder scripts hoort het basisbeleid")
	}
	if strings.Contains(strings.Split(BaseCSP, "style-src")[0], "unsafe-inline") {
		t.Fatal("basisbeleid laat inline scripts toe")
	}
	pol := pagePolicies(fstest.MapFS{
		"index.html":        {Data: []byte(html)},
		"logboek.html":      {Data: []byte(`<p>x</p>`)},
		"_next/static/a.js": {Data: []byte(`<script>x</script>`)},
	})
	if len(pol) != 2 || pol["index.html"] != got || pol["logboek.html"] != BaseCSP {
		t.Fatalf("pagina's: %v", pol)
	}
}
