package publish

import (
	"strings"
	"testing"
)

// 8/12: host 42 (homeassistant.jbogaert.be) mag in media ingebed worden;
// het sjabloon draait dat niet terug.
func TestThemeKeepsEmbed(t *testing.T) {
	var th Theme
	th.CSSDefault = "https://css.example/{naam}.css"
	name := "homeassistant.jbogaert.be"
	base := th.render(true, name, "https://css.example/homeassistant.css", "http://outpost:9000")
	if !strings.Contains(base, "X-Frame-Options") {
		t.Fatal("standaard X-Frame-Options")
	}
	cur := strings.Replace(base, "    add_header X-Frame-Options \"SAMEORIGIN\" always;\n", "", 1)
	cur = strings.Replace(cur, `add_header Content-Security-Policy "frame-ancestors 'self'";`,
		`add_header Content-Security-Policy "frame-ancestors 'self' https://media.jbogaert.be" always;`, 1)
	got, _, ok := th.themedAdvanced(cur, 42, name, true, "http://outpost:9000")
	if !ok || strings.TrimSpace(got) != strings.TrimSpace(cur) {
		t.Fatalf("teruggedraaid:\n%s\n--- verwacht\n%s", got, cur)
	}
	// Zonder inbedden: het sjabloon zoals het is.
	got, _, _ = th.themedAdvanced(base, 42, name, true, "http://outpost:9000")
	if strings.TrimSpace(got) != strings.TrimSpace(base) {
		t.Fatalf("zonder inbedden veranderd:\n%s", got)
	}
	// Met X-Frame-Options nog aanwezig: geen inbedden.
	if embedOrigins(base) != "" {
		t.Fatal("embed bij standaard")
	}
	if o := embedOrigins(cur); o != "https://media.jbogaert.be" {
		t.Fatalf("origins %q", o)
	}
}
