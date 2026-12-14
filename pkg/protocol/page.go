package protocol

import (
	"fmt"
	"strings"
)

// Pagina van een app voor cssthema: de agent vraagt de webpagina van een
// dienst op deze node op (127.0.0.1, met de publieke hostnaam als Host, dus
// zonder Authentik of NPM ervoor) en geeft de HTML met de gelinkte CSS en
// kleine afbeeldingen en fonts terug als zip (index.html + index_files/),
// zoals "Pagina uploaden" in cssthema hem verwacht. De server levert hem
// aan cssthema (POST /api/v1/agent-snapshots).

// WebOpPage is het verzoek om de pagina van een app.
const WebOpPage = "page"

// PageSince is de eerste protocolversie met WebOpPage.
const PageSince = 58

// Grenzen van één pagina. De zip gaat als base64 in een antwoord van
// hoogstens MaxWebResponse; CSS comprimeert goed, afbeeldingen en fonts
// niet, dus die alleen klein en zolang er plaats is.
const (
	MaxPageZip       = 640 << 10
	MaxPageHTML      = 4 << 20
	MaxPageSheet     = 3 << 20
	MaxPageSheets    = 40
	MaxPageAsset     = 96 << 10
	MaxPageAssets    = 60
	MaxPageRedirects = 5
)

// WebPage zegt welke pagina de agent ophaalt.
type WebPage struct {
	Port  int  `json:"port"`
	HTTPS bool `json:"https,omitempty"`
	// Host is de publieke hostnaam (Host-kop en SNI), zoals de app hem van
	// NPM krijgt.
	Host string `json:"host"`
	// Path met query, standaard /.
	Path string `json:"path,omitempty"`
}

// PageResult is de opgehaalde pagina.
type PageResult struct {
	// Status van het laatste antwoord, FinalPath het pad na de
	// doorverwijzingen binnen dezelfde host.
	Status    int    `json:"status"`
	FinalPath string `json:"final_path"`
	Title     string `json:"title,omitempty"`
	Server    string `json:"server,omitempty"`
	// Zip: index.html en index_files/; leeg als er geen HTML was.
	Zip []byte `json:"zip,omitempty"`
	// SHA256 is de controlesom van de HTML en de CSS samen (niet van de
	// zip, die tijden bevat): gelijk = niets veranderd.
	SHA256 string `json:"sha256,omitempty"`
	Sheets int    `json:"sheets"`
	Assets int    `json:"assets"`
	// Missing zijn stylesheets die niet mee konden (andere host, te groot,
	// fout); Skipped afbeeldingen en fonts die niet meer pasten.
	Missing []string `json:"missing,omitempty"`
	Skipped int      `json:"skipped,omitempty"`
	// Shell: de HTML heeft bijna geen zichtbare tekst maar wel scripts: een
	// single-page app die alles met JavaScript opbouwt.
	Shell bool `json:"shell,omitempty"`
	// OffHost: de app stuurde door naar een andere host (zoals de login
	// van Authentik); dat adres, en geen pagina.
	OffHost string `json:"off_host,omitempty"`
}

func (p *WebPage) validate() error {
	if p == nil {
		return fmt.Errorf("geen pagina")
	}
	if p.Port < 1 || p.Port > 65535 {
		return fmt.Errorf("ongeldige poort %d", p.Port)
	}
	if !ValidDomain(p.Host) || strings.HasPrefix(p.Host, "*.") {
		return fmt.Errorf("ongeldige host %q", p.Host)
	}
	if p.Path == "" {
		p.Path = "/"
	}
	if !webPath.MatchString(p.Path) || strings.Contains(p.Path, "..") {
		return fmt.Errorf("ongeldig pad %q", p.Path)
	}
	return nil
}
