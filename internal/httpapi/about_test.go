package httpapi

import (
	"testing"
)

// Over & updates en de taal (Jonas 13/12).
func TestAboutAndLocale(t *testing.T) {
	e, c := adminClient(t)
	var st struct {
		Build struct {
			Version string `json:"version"`
		} `json:"build"`
		Settings struct {
			ReleaseURL string `json:"release_url"`
		} `json:"settings"`
		Releases  []any `json:"releases"`
		CanUpdate bool  `json:"can_update"`
	}
	if s := c.do("GET", "/api/v1/about", nil, &st); s != 200 || st.Build.Version != "test" || st.Releases == nil || st.CanUpdate {
		t.Fatalf("about: %d %+v", s, st)
	}
	if s := c.do("PUT", "/api/v1/about/settings", map[string]any{"release_url": "ftp://x", "image_repo": "", "docs_url": "", "coffee_url": "", "prereleases": false}, nil); s != 400 {
		t.Fatalf("ongeldige URL: %d", s)
	}
	if s := c.do("PUT", "/api/v1/about/settings", map[string]any{"release_url": "org/cf", "image_repo": "", "docs_url": "https://docs.example.org", "coffee_url": "", "prereleases": false}, nil); s != 200 {
		t.Fatalf("bewaren: %d", s)
	}
	if s := c.do("POST", "/api/v1/about/update", map[string]any{"tag": "v9.9.9", "totp_code": "000000"}, nil); s != 400 {
		t.Fatalf("onbekende release: %d", s)
	}

	// Taal: publiek leesbaar, standaard Engels op een nieuwe installatie
	// (de migratie zet Nederlands alleen als er al gebruikers waren).
	var loc struct {
		Default   string   `json:"default_locale"`
		Available []string `json:"available"`
	}
	anon := e.client()
	if s := anon.do("GET", "/api/v1/locale", nil, &loc); s != 200 || loc.Default != "en" || len(loc.Available) < 2 {
		t.Fatalf("locale: %d %+v", s, loc)
	}
	if s := c.do("PUT", "/api/v1/auth/me/locale", map[string]any{"locale": "xx"}, nil); s != 400 {
		t.Fatalf("onbekende taal: %d", s)
	}
	if s := c.do("PUT", "/api/v1/auth/me/locale", map[string]any{"locale": "nl"}, nil); s != 204 {
		t.Fatalf("eigen taal: %d", s)
	}
	if s := c.do("PUT", "/api/v1/locale", map[string]any{"default_locale": "nl"}, &loc); s != 200 || loc.Default != "nl" {
		t.Fatalf("standaardtaal: %d %+v", s, loc)
	}
	var me struct {
		Locale        string `json:"locale"`
		DefaultLocale string `json:"default_locale"`
	}
	if s := c.do("GET", "/api/v1/auth/me", nil, &me); s != 200 || me.Locale != "nl" || me.DefaultLocale != "nl" {
		t.Fatalf("me: %d %+v", s, me)
	}
	if s := c.do("PUT", "/api/v1/auth/me/locale", map[string]any{"locale": nil}, nil); s != 204 {
		t.Fatalf("terug naar standaard: %d", s)
	}
	me.Locale = ""
	if s := c.do("GET", "/api/v1/auth/me", nil, &me); s != 200 || me.Locale != "" {
		t.Fatalf("me na terugzetten: %d %+v", s, me)
	}
}
