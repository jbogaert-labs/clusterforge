package webui

import (
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"regexp"
	"strings"
)

// De Next.js-export zet een paar inline scripts in elke pagina (hydratatie en
// het thema). In plaats van 'unsafe-inline' krijgt elke pagina een
// Content-Security-Policy met de sha256 van precies zijn eigen inline
// scripts: een script dat iemand via een fout in de pagina binnensmokkelt,
// draait dan niet.

// BaseCSP is het beleid zonder inline scripts; de API en alles wat geen
// pagina is, krijgt dit. Stijlen blijven inline toegestaan: React zet
// style-attributen, die met hashes niet te dekken zijn, en CSS voert geen
// code uit.
const BaseCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; " +
	"frame-ancestors 'none'; base-uri 'self'; form-action 'self'; object-src 'none'"

var inlineScript = regexp.MustCompile(`(?s)<script([^>]*)>(.*?)</script>`)

// pageCSP geeft het beleid voor één HTML-pagina.
func pageCSP(html []byte) string {
	var hashes []string
	seen := map[string]bool{}
	for _, m := range inlineScript.FindAllSubmatch(html, -1) {
		attrs, body := m[1], m[2]
		if hasSrc(string(attrs)) || len(body) == 0 {
			continue
		}
		sum := sha256.Sum256(body)
		h := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		if !seen[h] {
			seen[h] = true
			hashes = append(hashes, h)
		}
	}
	if len(hashes) == 0 {
		return BaseCSP
	}
	return strings.Replace(BaseCSP, "script-src 'self'", "script-src 'self' "+strings.Join(hashes, " "), 1)
}

func hasSrc(attrs string) bool {
	for _, f := range strings.Fields(attrs) {
		if strings.HasPrefix(strings.ToLower(f), "src=") {
			return true
		}
	}
	return false
}

// pagePolicies berekent het beleid van elke HTML-pagina in de export.
func pagePolicies(fsys fs.FS) map[string]string {
	out := map[string]string{}
	_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".html") {
			return nil
		}
		b, err := fs.ReadFile(fsys, p)
		if err == nil {
			out[p] = pageCSP(b)
		}
		return nil
	})
	return out
}
