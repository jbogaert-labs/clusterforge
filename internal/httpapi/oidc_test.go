package httpapi

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/oidc/oidctest"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

type oidcMe struct {
	User struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	} `json:"user"`
	CsrfToken  string `json:"csrf_token"`
	AuthMethod string `json:"auth_method"`
	Mfa        bool   `json:"mfa"`
}

// noRedirect: de test volgt de redirects zelf, zoals een browser.
func (e *testEnv) browser() *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: e.t, base: e.srv.URL, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}
}

func (c *client) location(path string) string {
	c.t.Helper()
	u := path
	if strings.HasPrefix(path, "/") {
		u = c.base + path
	}
	res, err := c.http.Get(u)
	if err != nil {
		c.t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusFound {
		c.t.Fatalf("GET %s: %d, verwacht 302", path, res.StatusCode)
	}
	return res.Header.Get("Location")
}

// oidcLogin meldt aan via de nagespeelde Authentik en geeft waar de
// browser daarna heen gaat.
func oidcLogin(t *testing.T, c *client, f *oidctest.Fake, start string, claims map[string]any) string {
	t.Helper()
	auth := c.location(start)
	if !strings.HasPrefix(auth, f.Srv.URL) {
		t.Fatalf("start stuurt naar %s", auth)
	}
	return c.location(f.Authorize(t, auth, claims))
}

// oidcLinkLocal meldt lokaal aan en koppelt dat account expliciet aan een
// Authentik-gebruiker (backlog 288); geeft de lokale browser terug.
func oidcLinkLocal(t *testing.T, e *testEnv, f *oidctest.Fake, user, pass string, claims map[string]any) *client {
	t.Helper()
	l := e.browser()
	if s, _, _ := l.login(user, pass, ""); s != 200 {
		t.Fatalf("lokale login %s: %d", user, s)
	}
	// CF-09: without the ticket of POST /auth/oidc/link, linking does not start.
	if loc := l.location("/api/v1/auth/oidc/start?mode=link"); !strings.Contains(loc, "authentik_fout=koppelen+moet+je+starten") {
		t.Fatalf("koppelen zonder ticket %s: %q", user, loc)
	}
	var start struct {
		URL string `json:"url"`
	}
	if s := l.do("POST", "/api/v1/auth/oidc/link", map[string]any{"password": "fout"}, nil); s != 400 {
		t.Fatalf("koppelen met fout wachtwoord %s: %d", user, s)
	}
	if s := l.do("POST", "/api/v1/auth/oidc/link", map[string]any{"password": pass}, &start); s != 200 || !strings.Contains(start.URL, "ticket=") {
		t.Fatalf("koppelen starten %s: %d %+v", user, s, start)
	}
	if loc := oidcLogin(t, l, f, start.URL, claims); loc != "/instellingen?authentik=gekoppeld" {
		t.Fatalf("koppelen %s: %q", user, loc)
	}
	return l
}

func TestOIDCLogin(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	f := oidctest.New(t, "clusterforge", "geheim")
	// Meer aanmeldingen dan de grens per IP (koppelen telt mee).
	e.api.loginLimiter = newIPLimiter(time.Millisecond, 1000)
	e.api.ssoLimiter = newIPLimiter(time.Millisecond, 1000)
	e.createUser("morgan", "een-lang-wachtwoord", store.UserRoleAdmin)
	e.createUser("tweede", "een-lang-wachtwoord", store.UserRoleAdmin)
	admin := e.client()
	if s, _, _ := admin.login("morgan", "een-lang-wachtwoord", ""); s != 200 {
		t.Fatalf("login: %d", s)
	}

	// Uit: de loginpagina toont geen knop, start stuurt terug.
	var pub struct {
		Enabled bool `json:"enabled"`
	}
	if s := e.client().do("GET", "/api/v1/auth/oidc", nil, &pub); s != 200 || pub.Enabled {
		t.Fatalf("oidc uit: %d %+v", s, pub)
	}
	settings := map[string]any{
		"enabled": true, "issuer": f.Issuer, "client_id": "clusterforge", "client_secret": "geheim",
		"redirect_url": "", "button_label": "", "admin_group": "cf-admins", "viewer_group": "cf-viewers",
		"auto_create": true, "link_by_username": true, "trust_mfa": false,
	}
	var er apiErr
	if s := admin.do("PUT", "/api/v1/security/oidc", settings, &er); s != 409 || er.Code != "needs_confirmation" {
		t.Fatalf("instellen zonder bevestiging: %d %+v", s, er)
	}
	settings["password"] = "een-lang-wachtwoord"
	var got struct {
		HasClientSecret      bool   `json:"has_client_secret"`
		EffectiveRedirectURL string `json:"effective_redirect_url"`
	}
	if s := admin.do("PUT", "/api/v1/security/oidc", settings, &got); s != 200 || !got.HasClientSecret || !strings.HasSuffix(got.EffectiveRedirectURL, "/api/v1/auth/oidc/callback") {
		t.Fatalf("instellen: %d %+v", s, got)
	}
	var stored []byte
	_ = e.pool.QueryRow(ctx, `SELECT client_secret FROM oidc_settings`).Scan(&stored)
	if strings.Contains(string(stored), "geheim") {
		t.Fatal("clientgeheim staat leesbaar in de database")
	}
	var test struct {
		Ok bool `json:"ok"`
	}
	if s := admin.do("POST", "/api/v1/security/oidc/test", map[string]any{"issuer": f.Issuer}, &test); s != 200 || !test.Ok {
		t.Fatalf("test: %d %+v", s, test)
	}
	// Backlog 332: de loginpagina ziet dat Authentik antwoordt.
	var pub2 struct {
		Enabled   bool  `json:"enabled"`
		Reachable *bool `json:"reachable"`
	}
	if s := e.client().do("GET", "/api/v1/auth/oidc", nil, &pub2); s != 200 || !pub2.Enabled || pub2.Reachable == nil || !*pub2.Reachable {
		t.Fatalf("oidc aan: %d %+v", s, pub2)
	}

	// Backlog 288: Morgans Authentik-gebruiker heeft dezelfde naam als zijn
	// account, maar wordt nooit vanzelf gekoppeld.
	morganClaims := map[string]any{"sub": "s-morgan", "preferred_username": "Morgan", "groups": []string{"cf-admins"}, "amr": []string{"pwd", "mfa"}}
	if loc := oidcLogin(t, e.browser(), f, "/api/v1/auth/oidc/start", morganClaims); !strings.HasPrefix(loc, "/login?oidc_fout=") || !strings.Contains(loc, "koppel") {
		t.Fatalf("niet gekoppeld: %q", loc)
	}
	// Koppelen zonder lokale sessie kan niet.
	if loc := e.browser().location("/api/v1/auth/oidc/start?mode=link"); loc != "/instellingen?authentik_fout=niet+ingelogd" {
		t.Fatalf("koppelen zonder sessie: %q", loc)
	}
	// Lokaal aangemeld en zelf koppelen.
	local := oidcLinkLocal(t, e, f, "morgan", "een-lang-wachtwoord", morganClaims)
	var lm struct {
		AuthentikLinked bool `json:"authentik_linked"`
	}
	if s := local.do("GET", "/api/v1/auth/me", nil, &lm); s != 200 || !lm.AuthentikLinked {
		t.Fatalf("me na koppelen: %d %+v", s, lm)
	}
	// Dezelfde Authentik-gebruiker aan een tweede account: geweigerd.
	tw := e.browser()
	tw.login("tweede", "een-lang-wachtwoord", "")
	var twStart struct {
		URL string `json:"url"`
	}
	if s := tw.do("POST", "/api/v1/auth/oidc/link", map[string]any{"password": "een-lang-wachtwoord"}, &twStart); s != 200 {
		t.Fatalf("tweede koppeling starten: %d", s)
	}
	if loc := oidcLogin(t, tw, f, twStart.URL, morganClaims); !strings.HasPrefix(loc, "/instellingen?authentik_fout=") {
		t.Fatalf("tweede koppeling: %q", loc)
	}

	// Morgan meldt aan via Authentik met MFA: zijn gekoppelde account.
	b := e.browser()
	if loc := oidcLogin(t, b, f, "/api/v1/auth/oidc/start?terug=/nodes", map[string]any{
		"sub": "s-morgan", "preferred_username": "Morgan", "groups": []string{"cf-admins"}, "amr": []string{"pwd", "mfa"},
	}); loc != "/nodes" {
		t.Fatalf("na login naar %q", loc)
	}
	var m oidcMe
	if s := b.do("GET", "/api/v1/auth/me", nil, &m); s != 200 || m.User.Username != "morgan" || m.AuthMethod != "oidc" || !m.Mfa || m.User.Role != "admin" {
		t.Fatalf("me: %d %+v", s, m)
	}
	b.csrf = m.CsrfToken

	// Net aangemeld: een gevoelige wijziging zonder wachtwoord mag.
	if s := b.do("PUT", "/api/v1/security/prod-2fa", map[string]any{"required": false}, &er); s != 200 {
		t.Fatalf("prod-2fa uit (vers): %d %+v", s, er)
	}
	b.do("PUT", "/api/v1/security/prod-2fa", map[string]any{"required": true}, nil)
	// Tien minuten later: opnieuw bevestigen via Authentik.
	if _, err := e.pool.Exec(ctx, `UPDATE sessions SET created_at = now() - interval '10 minutes' WHERE auth_method = 'oidc'`); err != nil {
		t.Fatal(err)
	}
	if s := b.do("PUT", "/api/v1/security/prod-2fa", map[string]any{"required": false}, &er); s != 403 || er.Code != "oidc_reauth_required" {
		t.Fatalf("prod-2fa uit (oud): %d %+v", s, er)
	}
	// Een andere Authentik-gebruiker kan niet bevestigen.
	if loc := oidcLogin(t, b, f, "/api/v1/auth/oidc/start?mode=reauth", map[string]any{
		"sub": "s-iemand", "preferred_username": "iemand", "groups": []string{"cf-admins"},
	}); !strings.HasPrefix(loc, "/login/bevestigd?fout=") {
		t.Fatalf("reauth andere gebruiker: %q", loc)
	}
	if loc := oidcLogin(t, b, f, "/api/v1/auth/oidc/start?mode=reauth", map[string]any{
		"sub": "s-morgan", "preferred_username": "morgan", "groups": []string{"cf-admins"}, "amr": []string{"pwd", "mfa"},
	}); loc != "/login/bevestigd?ok=1" {
		t.Fatalf("reauth: %q", loc)
	}
	if s := b.do("PUT", "/api/v1/security/prod-2fa", map[string]any{"required": false}, &er); s != 200 {
		t.Fatalf("prod-2fa uit na reauth: %d %+v", s, er)
	}
	// Fix 7/12: lokaal bevestigen kan altijd, ook in een sessie via
	// Authentik (Authentik plat of geen verse aanmelding).
	b.do("PUT", "/api/v1/security/prod-2fa", map[string]any{"required": true}, nil)
	if _, err := e.pool.Exec(ctx, `UPDATE sessions SET created_at = now() - interval '10 minutes', reauth_at = NULL WHERE auth_method = 'oidc'`); err != nil {
		t.Fatal(err)
	}
	if s := b.do("POST", "/api/v1/auth/reauth", map[string]any{"password": "fout-wachtwoord"}, &er); s != 400 || er.Code != "invalid_credentials" {
		t.Fatalf("lokaal bevestigen met een fout wachtwoord: %d %+v", s, er)
	}
	if s := b.do("PUT", "/api/v1/security/prod-2fa", map[string]any{"required": false}, &er); s != 403 || er.Code != "oidc_reauth_required" {
		t.Fatalf("prod-2fa uit zonder bevestiging: %d %+v", s, er)
	}
	if s := b.do("POST", "/api/v1/auth/reauth", map[string]any{"password": "een-lang-wachtwoord"}, &er); s != 204 {
		t.Fatalf("lokaal bevestigen: %d %+v", s, er)
	}
	if s := b.do("PUT", "/api/v1/security/prod-2fa", map[string]any{"required": false}, &er); s != 200 {
		t.Fatalf("prod-2fa uit na lokaal bevestigen: %d %+v", s, er)
	}

	// Niet in een groep: geweigerd.
	if loc := oidcLogin(t, e.browser(), f, "/api/v1/auth/oidc/start", map[string]any{
		"sub": "s-piet", "preferred_username": "piet", "groups": []string{"iets"},
	}); !strings.HasPrefix(loc, "/login?oidc_fout=") {
		t.Fatalf("zonder groep: %q", loc)
	}
	// Kijker zonder MFA: nieuw account, rol viewer, telt niet als 2FA.
	v := e.browser()
	if loc := oidcLogin(t, v, f, "/api/v1/auth/oidc/start", map[string]any{
		"sub": "s-anna", "preferred_username": "anna", "groups": []string{"CF-Viewers"}, "amr": []string{"pwd"},
	}); loc != "/" {
		t.Fatalf("anna: %q", loc)
	}
	if s := v.do("GET", "/api/v1/auth/me", nil, &m); s != 200 || m.User.Username != "anna" || m.User.Role != "viewer" || m.Mfa {
		t.Fatalf("anna: %d %+v", s, m)
	}
	// Backlog 52: anna uit de groepen gehaald. Een nieuwe login wordt
	// geweigerd en haar open sessie houdt op.
	if loc := oidcLogin(t, e.browser(), f, "/api/v1/auth/oidc/start", map[string]any{
		"sub": "s-anna", "preferred_username": "anna", "groups": []string{"iets"},
	}); !strings.HasPrefix(loc, "/login?oidc_fout=") {
		t.Fatalf("anna zonder groep: %q", loc)
	}
	if s := v.do("GET", "/api/v1/auth/me", nil, nil); s != http.StatusUnauthorized {
		t.Fatalf("anna's oude sessie: %d", s)
	}
	var revoked int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE action = 'user.sessions_revoked' AND payload->>'via' = 'authentik'`).Scan(&revoked); err != nil || revoked != 1 {
		t.Fatalf("logboek: %d %v", revoked, err)
	}
	// Uit de admingroep: de rol volgt Authentik.
	oidcLinkLocal(t, e, f, "tweede", "een-lang-wachtwoord", map[string]any{"sub": "s-tweede", "preferred_username": "tweede", "groups": []string{"cf-admins"}})
	t2 := e.browser()
	oidcLogin(t, t2, f, "/api/v1/auth/oidc/start", map[string]any{"sub": "s-tweede", "preferred_username": "tweede", "groups": []string{"cf-viewers"}})
	t2.do("GET", "/api/v1/auth/me", nil, &m)
	if m.User.Username != "tweede" || m.User.Role != "viewer" {
		t.Fatalf("tweede: %+v", m)
	}

	// Een callback is één keer bruikbaar, en alleen in dezelfde browser.
	x := e.browser()
	cb := f.Authorize(t, x.location("/api/v1/auth/oidc/start"), map[string]any{"sub": "s-morgan", "preferred_username": "morgan", "groups": []string{"cf-admins"}})
	if loc := e.browser().location(cb); !strings.HasPrefix(loc, "/login?oidc_fout=") {
		t.Fatalf("andere browser: %q", loc)
	}
	if loc := x.location(cb); !strings.HasPrefix(loc, "/login?oidc_fout=") {
		t.Fatalf("hergebruikte state: %q", loc)
	}

	// De lokale login blijft werken als noodweg.
	if s, _, _ := e.client().login("morgan", "een-lang-wachtwoord", ""); s != 200 {
		t.Fatalf("lokale login: %d", s)
	}

	// Backlog 293: de beheerder ziet welke accounts gekoppeld zijn en
	// ontkoppelt een ander account met zijn eigen wachtwoord.
	if s := t2.do("GET", "/api/v1/auth/oidc/accounts", nil, nil); s != http.StatusForbidden {
		t.Fatalf("accounts als kijker: %d", s)
	}
	var accs struct {
		Items []struct {
			ID              string  `json:"id"`
			Username        string  `json:"username"`
			AuthentikLinked bool    `json:"authentik_linked"`
			LastLoginAt     *string `json:"last_login_at"`
		} `json:"items"`
	}
	if s := local.do("GET", "/api/v1/auth/oidc/accounts", nil, &accs); s != 200 {
		t.Fatalf("accounts: %d", s)
	}
	tweede := ""
	for _, a := range accs.Items {
		// Backlog 302: iedereen hier meldde al eens aan.
		if a.LastLoginAt == nil {
			t.Errorf("%s zonder laatste login", a.Username)
		}
		if a.Username == "tweede" && a.AuthentikLinked {
			tweede = a.ID
		}
	}
	if tweede == "" {
		t.Fatalf("tweede niet gekoppeld in de lijst: %+v", accs.Items)
	}
	if s := local.do("POST", "/api/v1/auth/oidc/accounts/"+tweede+"/unlink", map[string]any{"password": "fout-wachtwoord"}, &er); s != http.StatusBadRequest || er.Code != "invalid_credentials" {
		t.Fatalf("ander ontkoppelen met fout wachtwoord: %d %+v", s, er)
	}
	if s := local.do("POST", "/api/v1/auth/oidc/accounts/"+tweede+"/unlink", map[string]any{"password": "een-lang-wachtwoord"}, nil); s != http.StatusNoContent {
		t.Fatalf("ander ontkoppelen: %d", s)
	}
	if s := t2.do("GET", "/api/v1/auth/me", nil, nil); s != http.StatusUnauthorized {
		t.Fatalf("sessie van tweede na ontkoppelen: %d", s)
	}
	if s := local.do("POST", "/api/v1/auth/oidc/accounts/"+tweede+"/unlink", map[string]any{"password": "een-lang-wachtwoord"}, &er); s != http.StatusBadRequest {
		t.Fatalf("twee keer ontkoppelen: %d %+v", s, er)
	}
	if s := local.do("POST", "/api/v1/auth/oidc/accounts/00000000-0000-0000-0000-000000000001/unlink", map[string]any{"password": "een-lang-wachtwoord"}, &er); s != http.StatusNotFound {
		t.Fatalf("onbekend account: %d %+v", s, er)
	}
	if s, _, _ := e.client().login("tweede", "een-lang-wachtwoord", ""); s != 200 {
		t.Fatalf("tweede lokaal na ontkoppelen: %d", s)
	}

	// Ontkoppelen vraagt het lokale wachtwoord en beëindigt de andere sessies.
	if s := local.do("POST", "/api/v1/auth/oidc/unlink", map[string]any{"password": "fout-wachtwoord"}, &er); s != http.StatusBadRequest || er.Code != "invalid_credentials" {
		t.Fatalf("ontkoppelen met fout wachtwoord: %d %+v", s, er)
	}
	if s := local.do("POST", "/api/v1/auth/oidc/unlink", map[string]any{"password": "een-lang-wachtwoord"}, nil); s != http.StatusNoContent {
		t.Fatalf("ontkoppelen: %d", s)
	}
	if s := local.do("GET", "/api/v1/auth/me", nil, &lm); s != 200 || lm.AuthentikLinked {
		t.Fatalf("me na ontkoppelen: %d %+v", s, lm)
	}
	if s := b.do("GET", "/api/v1/auth/me", nil, nil); s != http.StatusUnauthorized {
		t.Fatalf("Authentik-sessie na ontkoppelen: %d", s)
	}
	if loc := oidcLogin(t, e.browser(), f, "/api/v1/auth/oidc/start", morganClaims); !strings.HasPrefix(loc, "/login?oidc_fout=") {
		t.Fatalf("na ontkoppelen weer vanzelf gekoppeld: %q", loc)
	}
}
