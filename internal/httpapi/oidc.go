package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/oapi-codegen/nullable"

	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/oidc"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/textcut"
)

// Inloggen via Authentik (OIDC), naast de lokale login (29/11). De lokale
// login met wachtwoord en TOTP blijft altijd werken als noodweg. Een sessie
// via Authentik telt als tweestapsverificatie als Authentik MFA meldt (amr)
// of als de beheerder aangeeft dat de Authentik-flow MFA afdwingt.

const (
	// oidcCookie bindt een lopende aanmelding aan de browser die ze
	// begon. SameSite=Lax: de terugkeer van Authentik is een navigatie
	// vanaf een andere site, waarbij een Strict-cookie niet meegaat.
	oidcCookie     = "cf_oidc"
	oidcCookiePath = "/api/v1/auth/oidc"
	// oidcStateTTL: zo lang mag het aanmelden bij Authentik duren.
	oidcStateTTL = 10 * time.Minute
	// oidcSecretAAD bindt het versleutelde clientgeheim aan zijn plaats.
	oidcSecretAAD = "oidc:client_secret"
	oidcCallback  = "/api/v1/auth/oidc/callback"
	// oidcReauthDone is de pagina die het venster van opnieuw bevestigen
	// sluit.
	oidcReauthDone = "/login/bevestigd"
)

// oidcState houdt de discovery van de provider even bij.
type oidcState struct {
	client oidc.Client

	mu      sync.Mutex
	issuer  string
	prov    oidc.Provider
	fetched time.Time

	// Backlog 332: de laatste bereikbaarheidscontrole voor de loginpagina.
	reachIssuer string
	reachOK     bool
	reachAt     time.Time

	// linkTickets are the one-time tickets of POST /auth/oidc/link, by the
	// sha256 of the ticket (security review CF-09).
	linkTickets map[string]linkTicket
}

type linkTicket struct {
	session []byte
	expires time.Time
}

// linkTicketTTL is how long a ticket from POST /auth/oidc/link is valid.
const linkTicketTTL = 2 * time.Minute

func (st *oidcState) newLinkTicket(session []byte, now time.Time) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	t := base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(t))
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.linkTickets == nil {
		st.linkTickets = map[string]linkTicket{}
	}
	for k, v := range st.linkTickets {
		if now.After(v.expires) {
			delete(st.linkTickets, k)
		}
	}
	st.linkTickets[hex.EncodeToString(sum[:])] = linkTicket{session: session, expires: now.Add(linkTicketTTL)}
	return t, nil
}

// takeLinkTicket uses up a ticket: true when it was issued for this session
// and has not expired.
func (st *oidcState) takeLinkTicket(ticket string, session []byte, now time.Time) bool {
	if ticket == "" {
		return false
	}
	sum := sha256.Sum256([]byte(ticket))
	key := hex.EncodeToString(sum[:])
	st.mu.Lock()
	defer st.mu.Unlock()
	t, ok := st.linkTickets[key]
	delete(st.linkTickets, key)
	return ok && now.Before(t.expires) && subtle.ConstantTimeCompare(t.session, session) == 1
}

// oidcReachable zegt of de provider nu antwoordt. Hoogstens één controle
// per minuut, van hoogstens 2 seconden, zodat de loginpagina niet wacht en
// een anonieme bezoeker Authentik niet kan bestoken.
func (s *Server) oidcReachable(ctx context.Context, issuer string) bool {
	st := &s.oidc
	st.mu.Lock()
	if st.reachIssuer == issuer && time.Since(st.reachAt) < time.Minute {
		ok := st.reachOK
		st.mu.Unlock()
		return ok
	}
	// Meteen markeren: wie tegelijk komt, wacht niet op dezelfde controle.
	prevOK := st.reachOK || st.reachIssuer != issuer
	st.reachIssuer, st.reachAt, st.reachOK = issuer, time.Now(), prevOK
	st.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	p, err := st.client.Discover(cctx, issuer)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.reachOK, st.reachAt = err == nil, time.Now()
	if err == nil {
		st.issuer, st.prov, st.fetched = issuer, p, time.Now()
	}
	return st.reachOK
}

func (s *Server) oidcProvider(ctx context.Context, issuer string) (oidc.Provider, error) {
	st := &s.oidc
	st.mu.Lock()
	if st.issuer == issuer && time.Since(st.fetched) < 10*time.Minute {
		p := st.prov
		st.mu.Unlock()
		return p, nil
	}
	st.mu.Unlock()
	p, err := st.client.Discover(ctx, issuer)
	if err != nil {
		return oidc.Provider{}, err
	}
	st.mu.Lock()
	st.issuer, st.prov, st.fetched = issuer, p, time.Now()
	st.mu.Unlock()
	return p, nil
}

// loadOIDC leest de instellingen; zonder rij: uit.
func (s *Server) loadOIDC(ctx context.Context) (store.OidcSetting, error) {
	var o store.OidcSetting
	err := s.pool.QueryRow(ctx, `SELECT id, enabled, issuer, client_id, client_secret, client_secret_key, redirect_url,
		button_label, admin_group, viewer_group, auto_create, link_by_username, trust_mfa, logout_at_provider, updated_at, updated_by
		FROM oidc_settings WHERE id`).Scan(&o.ID, &o.Enabled, &o.Issuer, &o.ClientID, &o.ClientSecret, &o.ClientSecretKey,
		&o.RedirectUrl, &o.ButtonLabel, &o.AdminGroup, &o.ViewerGroup, &o.AutoCreate, &o.LinkByUsername, &o.TrustMfa,
		&o.LogoutAtProvider, &o.UpdatedAt, &o.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.OidcSetting{ButtonLabel: "Inloggen met Authentik", AutoCreate: true, LogoutAtProvider: true}, nil
	}
	return o, err
}

func (s *Server) oidcSecret(o store.OidcSetting) (string, error) {
	if len(o.ClientSecret) == 0 {
		return "", nil
	}
	if s.box == nil {
		return "", errors.New("CF_MASTER_KEY ontbreekt; het clientgeheim kan niet ontsleuteld worden")
	}
	b, err := s.box.Open(o.ClientSecret, []byte(oidcSecretAAD), o.ClientSecretKey)
	if err != nil {
		return "", fmt.Errorf("clientgeheim ontsleutelen: %w", err)
	}
	return string(b), nil
}

// oidcRedirectURL is de redirect URI: ingesteld, of afgeleid van het adres
// waarmee de browser ClusterForge opent.
func (s *Server) oidcRedirectURL(r *http.Request, o store.OidcSetting) string {
	if o.RedirectUrl != "" {
		return o.RedirectUrl
	}
	scheme := "http"
	if r.TLS != nil || s.cfg.SecureCookies || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host + oidcCallback
}

func hashBytes(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

func (s *Server) GetOidcLogin(w http.ResponseWriter, r *http.Request) {
	o, err := s.loadOIDC(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := gen.OidcLogin{Enabled: o.Enabled && o.Issuer != "" && o.ClientID != "", ButtonLabel: o.ButtonLabel}
	if out.Enabled {
		ok := s.oidcReachable(r.Context(), o.Issuer)
		out.Reachable = &ok
	}
	writeJSON(w, http.StatusOK, out)
}

// oidcFail stuurt de browser terug met een melding: bij inloggen naar
// /login, bij opnieuw bevestigen naar de pagina die het venster sluit.
func oidcFail(w http.ResponseWriter, r *http.Request, mode, msg string) {
	target := "/login?oidc_fout=" + url.QueryEscape(msg)
	switch mode {
	case "reauth":
		target = oidcReauthDone + "?fout=" + url.QueryEscape(msg)
	case "link":
		target = oidcLinkDone + "?authentik_fout=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// safeReturn houdt het terugpad binnen ClusterForge. Een browser laat een
// tab of regeleinde in een adres weg en leest \ als /, dus zo'n pad kan
// naar een andere site wijzen. Alleen een pad dat al opgeruimd is (geen //,
// geen ..) mag; url.Parse weigert zelf elke stuurcode.
func safeReturn(t string) string {
	if !strings.HasPrefix(t, "/") || strings.HasPrefix(t, "//") || strings.HasPrefix(t, `/\`) {
		return "/"
	}
	u, err := url.Parse(t)
	if err != nil || u.Scheme != "" || u.Host != "" || strings.Contains(u.Path, `\`) {
		return "/"
	}
	if clean := path.Clean(u.Path); clean != u.Path && clean+"/" != u.Path {
		return "/"
	}
	if strings.HasPrefix(u.Path, "/login") || strings.HasPrefix(u.Path, "/api/") {
		return "/"
	}
	return t
}

func (s *Server) StartOidcLogin(w http.ResponseWriter, r *http.Request, params gen.StartOidcLoginParams) {
	ctx, cancel := context.WithTimeout(r.Context(), s.loginTimeout)
	defer cancel()
	mode := "login"
	if params.Mode != nil && *params.Mode == gen.StartOidcLoginParamsModeReauth {
		mode = "reauth"
	}
	if params.Mode != nil && *params.Mode == gen.StartOidcLoginParamsModeLink {
		mode = "link"
	}
	if !s.ssoLimiter.allow(clientIP(r)) {
		oidcFail(w, r, mode, "te veel pogingen, probeer het over een minuut opnieuw")
		return
	}
	o, err := s.loadOIDC(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !o.Enabled || o.Issuer == "" || o.ClientID == "" {
		oidcFail(w, r, mode, "inloggen via Authentik staat uit")
		return
	}
	var sessionID []byte
	if mode == "link" {
		// Backlog 288: koppelen vanuit je eigen, lokaal aangemelde sessie.
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			oidcFail(w, r, mode, "niet ingelogd")
			return
		}
		p, err := s.auth.Authenticate(ctx, c.Value)
		if err != nil {
			oidcFail(w, r, mode, "sessie verlopen; log opnieuw in")
			return
		}
		if p.AuthMethod != auth.MethodPassword {
			oidcFail(w, r, mode, "koppelen kan alleen als je lokaal aangemeld bent (gebruiker, wachtwoord en code)")
			return
		}
		if p.User.BreakGlass {
			// Backlog 327: de noodweg blijft los van Authentik.
			oidcFail(w, r, mode, "een break-glass-account wordt nooit aan Authentik gekoppeld")
			return
		}
		if p.User.OidcSubject != nil {
			oidcFail(w, r, mode, "je account is al aan Authentik gekoppeld")
			return
		}
		// CF-09: only with the one-time ticket of POST /auth/oidc/link, so
		// a link on another site cannot start linking for this session.
		ticket := ""
		if params.Ticket != nil {
			ticket = *params.Ticket
		}
		if !s.oidc.takeLinkTicket(ticket, p.SessionID, time.Now()) {
			oidcFail(w, r, mode, "koppelen moet je starten vanuit Instellingen, met je wachtwoord; probeer het daar opnieuw")
			return
		}
		sessionID = p.SessionID
	}
	if mode == "reauth" {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			oidcFail(w, r, mode, "niet ingelogd")
			return
		}
		p, err := s.auth.Authenticate(ctx, c.Value)
		if err != nil {
			oidcFail(w, r, mode, "sessie verlopen; log opnieuw in")
			return
		}
		if p.AuthMethod != auth.MethodOIDC {
			oidcFail(w, r, mode, "je bent lokaal ingelogd; bevestig met je wachtwoord of code")
			return
		}
		sessionID = p.SessionID
	}
	prov, err := s.oidcProvider(ctx, o.Issuer)
	if err != nil {
		s.log.Warn("oidc: discovery failed", "err", err)
		oidcFail(w, r, mode, "Authentik is niet bereikbaar: "+err.Error())
		return
	}
	state, nonce, verifier, browser := oidc.RandomString(32), oidc.RandomString(32), oidc.RandomString(48), oidc.RandomString(32)
	redirect := s.oidcRedirectURL(r, o)
	ret := "/"
	if params.Terug != nil {
		ret = safeReturn(*params.Terug)
	}
	_, _ = s.pool.Exec(ctx, `DELETE FROM oidc_login_states WHERE created_at < now() - interval '1 hour'`)
	_, err = s.pool.Exec(ctx, `INSERT INTO oidc_login_states (state_hash, browser_hash, nonce, verifier, mode, return_to, redirect_url, session_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, hashBytes(state), hashBytes(browser), nonce, verifier, mode, ret, redirect, sessionID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: oidcCookie, Value: browser, Path: oidcCookiePath, MaxAge: int(oidcStateTTL.Seconds()),
		HttpOnly: true, Secure: s.secureCookie(r), SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, prov.AuthorizeURL(oidc.AuthRequest{
		ClientID: o.ClientID, RedirectURL: redirect, State: state, Nonce: nonce, Verifier: verifier, Reauth: mode == "reauth",
	}), http.StatusFound)
}

type oidcLoginState struct {
	nonce, verifier, mode, returnTo, redirect string
	sessionID                                 []byte
	created                                   time.Time
}

func (s *Server) OidcCallback(w http.ResponseWriter, r *http.Request, params gen.OidcCallbackParams) {
	ctx, cancel := context.WithTimeout(r.Context(), s.loginTimeout)
	defer cancel()
	ip := clientIP(r)
	// De aanmelding is één keer bruikbaar: de rij gaat meteen weg.
	var st oidcLoginState
	var browserHash []byte
	err := s.pool.QueryRow(ctx, `DELETE FROM oidc_login_states WHERE state_hash = $1
		RETURNING browser_hash, nonce, verifier, mode, return_to, redirect_url, session_id, created_at`,
		hashBytes(deref(params.State))).Scan(&browserHash, &st.nonce, &st.verifier, &st.mode, &st.returnTo, &st.redirect, &st.sessionID, &st.created)
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: "", Path: oidcCookiePath, MaxAge: -1, HttpOnly: true, Secure: s.secureCookie(r), SameSite: http.SameSiteLaxMode})
	if errors.Is(err, pgx.ErrNoRows) {
		oidcFail(w, r, "login", "deze aanmelding is onbekend of al gebruikt; probeer opnieuw")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	c, cerr := r.Cookie(oidcCookie)
	if cerr != nil || subtle.ConstantTimeCompare(hashBytes(c.Value), browserHash) != 1 {
		s.oidcFailed(ctx, ip, nil, "browser_mismatch", "")
		oidcFail(w, r, st.mode, "de aanmelding is in een andere browser begonnen; probeer opnieuw")
		return
	}
	if time.Since(st.created) > oidcStateTTL {
		oidcFail(w, r, st.mode, "het aanmelden duurde te lang; probeer opnieuw")
		return
	}
	if e := deref(params.Error); e != "" {
		s.oidcFailed(ctx, ip, nil, "provider_error", e)
		msg := "Authentik weigerde de aanmelding (" + e + ")"
		if d := deref(params.ErrorDescription); d != "" {
			msg += ": " + truncateStr(d, 200)
		}
		oidcFail(w, r, st.mode, msg)
		return
	}
	o, err := s.loadOIDC(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !o.Enabled {
		oidcFail(w, r, st.mode, "inloggen via Authentik staat uit")
		return
	}
	secret, err := s.oidcSecret(o)
	if err != nil {
		s.log.Error("oidc: clientgeheim", "err", err)
		oidcFail(w, r, st.mode, err.Error())
		return
	}
	prov, err := s.oidcProvider(ctx, o.Issuer)
	if err != nil {
		oidcFail(w, r, st.mode, "Authentik is niet bereikbaar: "+err.Error())
		return
	}
	raw, err := s.oidc.client.Exchange(ctx, prov, o.ClientID, secret, deref(params.Code), st.redirect, st.verifier)
	if err != nil {
		s.log.Warn("oidc: code exchange failed", "err", err)
		s.oidcFailed(ctx, ip, nil, "exchange", err.Error())
		oidcFail(w, r, st.mode, "code inruilen bij Authentik mislukt: "+err.Error())
		return
	}
	claims, err := s.oidc.client.Verify(ctx, prov, raw, o.ClientID, secret, st.nonce)
	if err != nil {
		s.log.Warn("oidc: ID-token afgekeurd", "err", err)
		s.oidcFailed(ctx, ip, nil, "token", err.Error())
		oidcFail(w, r, st.mode, "ID-token afgekeurd: "+err.Error())
		return
	}
	mfa := o.TrustMfa || claims.MFA()

	if st.mode == "reauth" {
		s.oidcReauth(w, r, ctx, prov.Issuer, st, claims, mfa)
		return
	}
	if st.mode == "link" {
		s.oidcLink(w, r, ctx, o, prov.Issuer, st, claims)
		return
	}

	user, err := s.oidcUser(ctx, o, prov.Issuer, claims)
	if err != nil {
		var ve auth.ValidationError
		if errors.As(err, &ve) {
			s.oidcFailed(ctx, ip, nil, "refused", ve.Msg)
			oidcFail(w, r, "login", ve.Msg)
			return
		}
		s.internalError(w, r, err)
		return
	}
	if user.DisabledAt != nil {
		s.oidcFailed(ctx, ip, &user, "disabled", "")
		oidcFail(w, r, "login", "dit account is uitgeschakeld in ClusterForge")
		return
	}
	sess, err := s.auth.LoginOIDC(ctx, user, ip, r.UserAgent(), mfa, map[string]any{"authentik_user": claims.PreferredUsername, "amr": claims.AMR})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.setSessionCookie(w, r, sess.Token, sess.ExpiresAt)
	http.Redirect(w, r, safeReturn(st.returnTo), http.StatusFound)
}

// oidcReauth zet de sessie die de bevestiging vroeg op "net bevestigd",
// als dezelfde Authentik-gebruiker zich echt opnieuw aanmeldde.
func (s *Server) oidcReauth(w http.ResponseWriter, r *http.Request, ctx context.Context, issuer string, st oidcLoginState, claims oidc.Claims, mfa bool) {
	if len(st.sessionID) == 0 {
		oidcFail(w, r, "reauth", "geen sessie om te bevestigen")
		return
	}
	var userID uuid.UUID
	var iss, sub *string
	err := s.pool.QueryRow(ctx, `SELECT u.id, u.oidc_issuer, u.oidc_subject FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.id = $1 AND s.expires_at > now() AND u.disabled_at IS NULL`, st.sessionID).Scan(&userID, &iss, &sub)
	if errors.Is(err, pgx.ErrNoRows) {
		oidcFail(w, r, "reauth", "je sessie is verlopen; log opnieuw in")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if iss == nil || sub == nil || *iss != issuer || *sub != claims.Subject {
		s.oidcFailed(ctx, clientIP(r), nil, "reauth_other_user", claims.PreferredUsername)
		oidcFail(w, r, "reauth", "je meldde je aan als een andere Authentik-gebruiker")
		return
	}
	// prompt=login vraagt Authentik om opnieuw aan te melden; auth_time
	// zegt of dat ook gebeurde.
	// Zonder auth_time, of met een oude, is er niet echt opnieuw aangemeld:
	// dan niet falen maar lokaal laten bevestigen (fix 7/12).
	if claims.AuthTime == 0 || time.Unix(claims.AuthTime, 0).Before(st.created.Add(-30*time.Second)) {
		oidcFail(w, r, "reauth", "Authentik liet je niet opnieuw aanmelden (geen verse auth_time). Bevestig met je ClusterForge-wachtwoord of de code van je tweestapsverificatie.")
		return
	}
	n, err := s.q.SetSessionReauth(ctx, store.SetSessionReauthParams{ID: st.sessionID, UserID: userID, Mfa: mfa})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if n == 0 {
		oidcFail(w, r, "reauth", "je sessie is verlopen; log opnieuw in")
		return
	}
	_ = s.ev.Write(events.WithRequest(ctx, clientIP(r), st.sessionID), nil, events.Event{
		Actor: events.User(userID), SubjectType: "user", SubjectID: userID.String(),
		Action: "auth.reauth", Payload: map[string]any{"method": "oidc", "mfa": mfa},
	})
	http.Redirect(w, r, oidcReauthDone+"?ok=1", http.StatusFound)
}

func (s *Server) oidcFailed(ctx context.Context, ip string, user *store.User, reason, detail string) {
	subject := "onbekend"
	if user != nil {
		subject = user.ID.String()
	}
	payload := map[string]any{"ip": ip, "reason": "oidc_" + reason}
	if detail != "" {
		payload["detail"] = truncateStr(detail, 300)
	}
	s.throttle.Write(ctx, ip, events.Event{
		Actor: events.System(), SubjectType: "user", SubjectID: subject, Action: "auth.login_failed", Payload: payload,
	})
}

func truncateStr(s string, n int) string { return textcut.At(s, n) }

// oidcRole bepaalt de rol uit de Authentik-groepen. configured is false als
// er geen groepen ingesteld zijn: dan beslist ClusterForge zelf.
func oidcRole(o store.OidcSetting, groups []string) (role store.UserRole, ok, configured bool) {
	if o.AdminGroup == "" && o.ViewerGroup == "" {
		return store.UserRoleViewer, true, false
	}
	in := func(g string) bool {
		if g == "" {
			return false
		}
		for _, x := range groups {
			if strings.EqualFold(strings.TrimSpace(x), strings.TrimSpace(g)) {
				return true
			}
		}
		return false
	}
	switch {
	case in(o.AdminGroup):
		return store.UserRoleAdmin, true, true
	case in(o.ViewerGroup):
		return store.UserRoleViewer, true, true
	}
	return "", false, true
}

var usernameClean = regexp.MustCompile(`[^a-zA-Z0-9._-]`)

// oidcUsername kiest de gebruikersnaam voor een nieuw account.
func oidcUsername(c oidc.Claims) string {
	for _, cand := range []string{c.PreferredUsername, strings.SplitN(c.Email, "@", 2)[0]} {
		cand = usernameClean.ReplaceAllString(strings.TrimSpace(cand), "")
		if auth.ValidUsername(cand) {
			return cand
		}
	}
	return ""
}

// oidcUser zoekt (of maakt) het account bij een Authentik-gebruiker en zet
// de rol uit de groepen. Een ValidationError is een weigering met uitleg.
func (s *Server) oidcUser(ctx context.Context, o store.OidcSetting, issuer string, c oidc.Claims) (store.User, error) {
	role, allowed, configured := oidcRole(o, c.Groups)
	if !allowed {
		// Backlog 52: wie uit de groepen gehaald is, verliest ook de
		// sessies die nog openstaan (op een andere pc of in een ander
		// venster), niet alleen de nieuwe login.
		s.oidcRevokeRemoved(ctx, issuer, c)
		return store.User{}, auth.ValidationError{Msg: "je Authentik-account zit niet in de groep " + quoteGroups(o) + "; vraag de beheerder om toegang"}
	}
	user, err := s.q.GetUserByOIDC(ctx, store.GetUserByOIDCParams{OidcIssuer: &issuer, OidcSubject: &c.Subject})
	switch {
	case err == nil:
	case errors.Is(err, pgx.ErrNoRows):
		user, err = s.oidcLinkOrCreate(ctx, o, issuer, c, role)
		if err != nil {
			return store.User{}, err
		}
	default:
		return store.User{}, err
	}
	if configured && user.Role != role && user.DisabledAt == nil && !user.BreakGlass {
		if user.Role == store.UserRoleAdmin {
			// Nooit de laatste beheerder wegnemen: dan kan niemand het
			// nog rechtzetten.
			n, err := s.q.CountActiveAdmins(ctx)
			if err != nil {
				return store.User{}, err
			}
			if n <= 1 {
				return user, nil
			}
		}
		if err := s.q.SetUserRole(ctx, store.SetUserRoleParams{ID: user.ID, Role: role}); err != nil {
			return store.User{}, err
		}
		_ = s.ev.Write(ctx, nil, events.Event{
			Actor: events.System(), SubjectType: "user", SubjectID: user.ID.String(),
			Action: "user.role_changed", Payload: map[string]any{"from": string(user.Role), "to": string(role), "via": "authentik"},
		})
		user.Role = role
	}
	return user, nil
}

// oidcRevokeRemoved beëindigt de sessies van het gekoppelde account van
// een Authentik-gebruiker die niet meer in de groepen zit. Fouten komen in
// de log; de login wordt hoe dan ook geweigerd.
func (s *Server) oidcRevokeRemoved(ctx context.Context, issuer string, c oidc.Claims) {
	user, err := s.q.GetUserByOIDC(ctx, store.GetUserByOIDCParams{OidcIssuer: &issuer, OidcSubject: &c.Subject})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.log.WarnContext(ctx, "Authentik: account opzoeken", "err", err)
		}
		return
	}
	n, err := s.q.DeleteAllUserSessions(ctx, user.ID)
	if err != nil {
		s.log.WarnContext(ctx, "Authentik: sessies beëindigen", "user", user.Username, "err", err)
		return
	}
	if n == 0 {
		return
	}
	_ = s.ev.Write(ctx, nil, events.Event{
		Actor: events.System(), SubjectType: "user", SubjectID: user.ID.String(),
		Action: "user.sessions_revoked", Payload: map[string]any{"username": user.Username, "count": n, "via": "authentik", "reason": "niet meer in de groepen"},
	})
}

func quoteGroups(o store.OidcSetting) string {
	var g []string
	for _, x := range []string{o.AdminGroup, o.ViewerGroup} {
		if x != "" {
			g = append(g, "'"+x+"'")
		}
	}
	return strings.Join(g, " of ")
}

// oidcLinkOrCreate: een Authentik-gebruiker zonder gekoppeld account. Nooit
// vanzelf koppelen aan een bestaand account (backlog 288, SSO-principe):
// bestaat de gebruikersnaam al, dan geweigerd met de uitleg hoe je
// zelf koppelt. Anders een nieuw account als Automatisch aanmaken aanstaat.
func (s *Server) oidcLinkOrCreate(ctx context.Context, o store.OidcSetting, issuer string, c oidc.Claims, role store.UserRole) (store.User, error) {
	name := oidcUsername(c)
	if name != "" {
		switch _, err := s.q.GetUserByUsername(ctx, name); {
		case err == nil:
			return store.User{}, auth.ValidationError{Msg: "er is al een ClusterForge-account " + name + ". Meld je lokaal aan en koppel Authentik bij Instellingen → Authentik koppelen; ClusterForge koppelt nooit vanzelf"}
		case !errors.Is(err, pgx.ErrNoRows):
			return store.User{}, err
		}
	}
	if !o.AutoCreate {
		return store.User{}, auth.ValidationError{Msg: "er is geen ClusterForge-account voor deze Authentik-gebruiker; vraag de beheerder er een aan te maken, of koppel je bestaande account bij Instellingen → Authentik koppelen"}
	}
	if name == "" {
		return store.User{}, auth.ValidationError{Msg: "Authentik gaf geen bruikbare gebruikersnaam (preferred_username of e-mail)"}
	}
	u, err := s.auth.CreateOIDCUser(ctx, name, role, issuer, c.Subject)
	if errors.Is(err, auth.ErrUsernameTaken) {
		return store.User{}, auth.ValidationError{Msg: "de gebruikersnaam " + name + " bestaat al in ClusterForge; meld je lokaal aan en koppel Authentik bij Instellingen → Authentik koppelen"}
	}
	return u, err
}

// oidcLinkDone is waar de browser na koppelen terechtkomt.
const oidcLinkDone = "/instellingen"

// oidcLink koppelt de Authentik-gebruiker aan het lokale account van de
// sessie die het koppelen begon (backlog 288). Die moest bewust op
// Koppelen klikken, het bevestigen en zich bij Authentik aanmelden.
func (s *Server) oidcLink(w http.ResponseWriter, r *http.Request, ctx context.Context, o store.OidcSetting, issuer string, st oidcLoginState, c oidc.Claims) {
	if len(st.sessionID) == 0 {
		oidcFail(w, r, "link", "geen sessie om te koppelen")
		return
	}
	var userID uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT u.id FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.id = $1 AND s.expires_at > now() AND u.disabled_at IS NULL AND u.oidc_subject IS NULL AND NOT u.break_glass`, st.sessionID).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		oidcFail(w, r, "link", "je sessie is verlopen of je account is al gekoppeld")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if _, allowed, _ := oidcRole(o, c.Groups); !allowed {
		oidcFail(w, r, "link", "je Authentik-account zit niet in de groep "+quoteGroups(o)+"; vraag de beheerder om toegang")
		return
	}
	switch other, err := s.q.GetUserByOIDC(ctx, store.GetUserByOIDCParams{OidcIssuer: &issuer, OidcSubject: &c.Subject}); {
	case err == nil:
		oidcFail(w, r, "link", "deze Authentik-gebruiker is al gekoppeld aan het account "+other.Username)
		return
	case !errors.Is(err, pgx.ErrNoRows):
		s.internalError(w, r, err)
		return
	}
	if err := s.q.LinkUserOIDC(ctx, store.LinkUserOIDCParams{ID: userID, OidcIssuer: &issuer, OidcSubject: &c.Subject}); err != nil {
		s.internalError(w, r, err)
		return
	}
	_ = s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(userID), SubjectType: "user", SubjectID: userID.String(),
		Action: "user.oidc_linked", Payload: map[string]any{"authentik_user": c.PreferredUsername, "via": "instellingen"},
	})
	http.Redirect(w, r, oidcLinkDone+"?authentik=gekoppeld", http.StatusFound)
}

// UnlinkOidc ontkoppelt je eigen account van Authentik (backlog 288).
// StartOidcLink checks the local password and returns the address that
// starts linking at Authentik, with a one-time ticket for this session
// (security review CF-09).
func (s *Server) StartOidcLink(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var in gen.StartOidcLinkJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	if p.AuthMethod != auth.MethodPassword {
		writeError(w, http.StatusForbidden, "forbidden", "koppelen kan alleen als je lokaal aangemeld bent (gebruiker, wachtwoord en code)")
		return
	}
	if p.User.BreakGlass {
		writeError(w, http.StatusForbidden, "forbidden", "een break-glass-account wordt nooit aan Authentik gekoppeld")
		return
	}
	if p.User.OidcSubject != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "je account is al aan Authentik gekoppeld")
		return
	}
	if s.authError(w, r, s.auth.ConfirmPassword(r.Context(), p, in.Password, "oidc_link")) {
		return
	}
	t, err := s.oidc.newLinkTicket(p.SessionID, time.Now())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": "/api/v1/auth/oidc/start?mode=link&ticket=" + url.QueryEscape(t)})
}

func (s *Server) UnlinkOidc(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var in gen.UnlinkOidcJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	if s.authError(w, r, s.auth.UnlinkOIDC(r.Context(), p, in.Password)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Instellingen (admin) ---

func (s *Server) oidcSettingsOut(r *http.Request, o store.OidcSetting) gen.OidcSettings {
	out := gen.OidcSettings{
		Enabled: o.Enabled, Issuer: o.Issuer, ClientId: o.ClientID, HasClientSecret: len(o.ClientSecret) > 0,
		RedirectUrl: o.RedirectUrl, EffectiveRedirectUrl: s.oidcRedirectURL(r, o), ButtonLabel: o.ButtonLabel,
		AdminGroup: o.AdminGroup, ViewerGroup: o.ViewerGroup, AutoCreate: o.AutoCreate, LinkByUsername: o.LinkByUsername,
		TrustMfa: o.TrustMfa, LogoutAtProvider: o.LogoutAtProvider, CanStoreSecret: s.box != nil, UpdatedAt: nullable.NewNullNullable[time.Time](),
	}
	if o.UpdatedAt != nil {
		out.UpdatedAt = nullable.NewNullableWithValue(*o.UpdatedAt)
	}
	return out
}

func (s *Server) GetOidcSettings(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	o, err := s.loadOIDC(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.oidcSettingsOut(r, o))
}

func (s *Server) SetOidcSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.OidcSettingsInput
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	in.Issuer = strings.TrimSpace(in.Issuer)
	in.ClientId = strings.TrimSpace(in.ClientId)
	in.RedirectUrl = strings.TrimSpace(in.RedirectUrl)
	in.ButtonLabel = strings.TrimSpace(in.ButtonLabel)
	if in.ButtonLabel == "" {
		in.ButtonLabel = "Inloggen met Authentik"
	}
	if len(in.ButtonLabel) > 60 {
		writeError(w, http.StatusBadRequest, "validation", "tekst op de knop: hoogstens 60 tekens")
		return
	}
	if in.Issuer != "" {
		if u, err := url.Parse(in.Issuer); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			writeError(w, http.StatusBadRequest, "validation", "issuer moet een http(s)-adres zijn")
			return
		}
	}
	if in.RedirectUrl != "" {
		if u, err := url.Parse(in.RedirectUrl); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Path != oidcCallback {
			writeError(w, http.StatusBadRequest, "validation", "redirect URI moet eindigen op "+oidcCallback)
			return
		}
	}
	if in.Enabled && (in.Issuer == "" || in.ClientId == "") {
		writeError(w, http.StatusBadRequest, "validation", "vul issuer en client ID in om aan te zetten")
		return
	}
	// Wie bepaalt hoe er ingelogd wordt, bepaalt wie binnen mag: altijd
	// bevestigen.
	if s.confirmMissing(w, r, p, deref(in.Password), deref(in.TotpCode), "bevestig met je wachtwoord (of de code van je tweestapsverificatie)") {
		return
	}
	if s.authError(w, r, s.auth.Confirm(ctx, p, deref(in.Password), deref(in.TotpCode), "oidc_settings")) {
		return
	}
	cur, err := s.loadOIDC(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	secret, keyID := cur.ClientSecret, cur.ClientSecretKey
	logoutAt := cur.LogoutAtProvider
	if in.LogoutAtProvider != nil {
		logoutAt = *in.LogoutAtProvider
	}
	if deref(in.ClearClientSecret) {
		secret, keyID = nil, ""
	}
	if v := strings.TrimSpace(deref(in.ClientSecret)); v != "" {
		if s.box == nil {
			writeError(w, http.StatusBadRequest, "validation", "zonder CF_MASTER_KEY kan geen clientgeheim bewaard worden; kies in Authentik client type 'Public'")
			return
		}
		secret, keyID = s.box.Seal([]byte(v), []byte(oidcSecretAAD)), s.box.KeyID
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO oidc_settings (id, enabled, issuer, client_id, client_secret, client_secret_key, redirect_url,
			button_label, admin_group, viewer_group, auto_create, link_by_username, trust_mfa, logout_at_provider, updated_at, updated_by)
		VALUES (true, $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $14, now(), $13)
		ON CONFLICT (id) DO UPDATE SET enabled = $1, issuer = $2, client_id = $3, client_secret = $4, client_secret_key = $5,
			redirect_url = $6, button_label = $7, admin_group = $8, viewer_group = $9, auto_create = $10,
			link_by_username = $11, trust_mfa = $12, logout_at_provider = $14, updated_at = now(), updated_by = $13`,
		in.Enabled, in.Issuer, in.ClientId, secret, keyID, in.RedirectUrl, in.ButtonLabel,
		strings.TrimSpace(in.AdminGroup), strings.TrimSpace(in.ViewerGroup), in.AutoCreate, false, in.TrustMfa, p.User.ID, logoutAt)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.oidc.mu.Lock()
	s.oidc.issuer = ""
	s.oidc.mu.Unlock()
	_ = s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(p.User.ID), SubjectType: "settings", SubjectID: "oidc", Action: "security.oidc_changed",
		Payload: map[string]any{
			"enabled": in.Enabled, "issuer": in.Issuer, "client_id": in.ClientId, "admin_group": in.AdminGroup,
			"viewer_group": in.ViewerGroup, "auto_create": in.AutoCreate,
			"trust_mfa": in.TrustMfa, "logout_at_provider": logoutAt, "secret_changed": deref(in.ClientSecret) != "" || deref(in.ClearClientSecret),
		},
	})
	o, err := s.loadOIDC(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.oidcSettingsOut(r, o))
}

func (s *Server) TestOidcSettings(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	var in gen.TestOidcSettingsJSONBody
	if !decode(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	p, err := s.oidc.client.Discover(ctx, strings.TrimSpace(in.Issuer))
	if err != nil {
		writeJSON(w, http.StatusOK, gen.OidcTestResult{Ok: false, Message: err.Error()})
		return
	}
	msg := "Authentik gevonden"
	if strings.HasPrefix(p.Issuer, "http://") {
		msg += " (let op: zonder https gaat het token onversleuteld over het netwerk)"
	}
	writeJSON(w, http.StatusOK, gen.OidcTestResult{Ok: true, Message: msg, Issuer: &p.Issuer, AuthorizationEndpoint: &p.AuthURL})
}

// endSessionURL is het adres om ook bij Authentik uit te loggen (backlog
// 10), of "" als dat niet kan of niet gewenst is. Een fout bij de discovery
// houdt het uitloggen in ClusterForge niet tegen.
func (s *Server) endSessionURL(ctx context.Context) string {
	o, err := s.loadOIDC(ctx)
	if err != nil || !o.Enabled || !o.LogoutAtProvider || o.Issuer == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	prov, err := s.oidcProvider(ctx, o.Issuer)
	if err != nil {
		s.log.Warn("oidc: signing out at Authentik not possible", "err", err)
		return ""
	}
	u, err := url.Parse(prov.EndSessionURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	q := u.Query()
	q.Set("client_id", o.ClientID)
	u.RawQuery = q.Encode()
	return u.String()
}

// ListOidcAccounts: alle accounts met hun 2FA en Authentik-koppeling
// (backlog 293), voor de kaart Accounts en Authentik.
func (s *Server) ListOidcAccounts(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	rows, err := s.pool.Query(r.Context(), `
SELECT u.id, u.username, u.role::text, u.totp_enabled_at IS NOT NULL, u.oidc_subject IS NOT NULL, u.disabled_at IS NOT NULL, u.created_at,
	l.ts, coalesce(l.method, ''), u.break_glass, u.note,
	CASE WHEN u.must_change_password AND u.temp_password_used_at IS NULL THEN u.temp_password_expires_at END
FROM users u
LEFT JOIN LATERAL (SELECT e.ts, e.payload->>'method' AS method FROM events e
	WHERE e.action = 'auth.login' AND e.subject_type = 'user' AND e.subject_id = u.id::text ORDER BY e.ts DESC LIMIT 1) l ON true
ORDER BY u.disabled_at IS NOT NULL, lower(u.username)`)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	defer rows.Close()
	items := []gen.OidcAccount{}
	for rows.Next() {
		var a gen.OidcAccount
		var role string
		var last, tempUntil *time.Time
		var method string
		if err := rows.Scan(&a.Id, &a.Username, &role, &a.TotpEnabled, &a.AuthentikLinked, &a.Disabled, &a.CreatedAt, &last, &method, &a.BreakGlass, &a.Note, &tempUntil); err != nil {
			s.internalError(w, r, err)
			return
		}
		a.Role = gen.Role(role)
		// Backlog 302: de laatste login, of nooit.
		a.LastLoginAt = nullable.NewNullNullable[time.Time]()
		if last != nil {
			a.LastLoginAt = nullable.NewNullableWithValue(*last)
		}
		if method != "" {
			a.LastLoginMethod = &method
		}
		a.TempPasswordExpiresAt = nullable.NewNullNullable[time.Time]()
		if tempUntil != nil {
			a.TempPasswordExpiresAt = nullable.NewNullableWithValue(*tempUntil)
		}
		items = append(items, a)
	}
	if err := rows.Err(); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list[gen.OidcAccount]{items})
}

// UnlinkOidcAccount ontkoppelt een ander account van Authentik (backlog
// 293): de beheerder bevestigt met zijn eigen wachtwoord.
func (s *Server) UnlinkOidcAccount(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.UnlinkOidcAccountJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	err := s.auth.AdminUnlinkOIDC(r.Context(), p, userID, in.Password)
	if errors.Is(err, auth.ErrUserNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "account niet gevonden")
		return
	}
	if s.authError(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SetAccountDisabled (backlog 313): een account uitschakelen of weer
// inschakelen. Niets wordt verwijderd; uitschakelen beëindigt de sessies.
// Je eigen account en de laatste actieve beheerder blijven altijd aan.
func (s *Server) SetAccountDisabled(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.SetAccountDisabledJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var username, role string
	var disabled bool
	err := s.pool.QueryRow(ctx, `SELECT username, role::text, disabled_at IS NOT NULL FROM users WHERE id = $1`, userID).Scan(&username, &role, &disabled)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found", "account niet gevonden")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if in.Disabled && userID == p.User.ID {
		writeError(w, http.StatusConflict, "own_account", "je eigen account kan je niet uitschakelen")
		return
	}
	if disabled == in.Disabled {
		writeError(w, http.StatusConflict, "unchanged", "dit account staat al zo")
		return
	}
	if s.authError(w, r, s.auth.Confirm(ctx, p, deref(in.Password), deref(in.TotpCode), "account_disabled")) {
		return
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if in.Disabled && role == "admin" {
		// Vergrendeld, zodat twee beheerders elkaar niet tegelijk uitschakelen.
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT id FROM users WHERE role = 'admin' AND disabled_at IS NULL FOR UPDATE) a`).Scan(&n); err != nil {
			s.internalError(w, r, err)
			return
		}
		if n <= 1 {
			writeError(w, http.StatusConflict, "last_admin", "dit is het laatste actieve beheerdersaccount")
			return
		}
	}
	q := `UPDATE users SET disabled_at = NULL, updated_at = now() WHERE id = $1`
	action := "user.enabled"
	if in.Disabled {
		q, action = `UPDATE users SET disabled_at = now(), updated_at = now() WHERE id = $1`, "user.disabled"
	}
	if _, err := tx.Exec(ctx, q, userID); err != nil {
		s.internalError(w, r, err)
		return
	}
	if in.Disabled {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if err := s.ev.Write(ctx, s.q.WithTx(tx), events.Event{
		Actor: events.User(p.User.ID), SubjectType: "user", SubjectID: userID.String(),
		Action: action, Payload: map[string]any{"username": username, "by": p.User.Username},
	}); err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// CreateAccount (backlog 325): een lokale gebruiker aanmaken vanuit de GUI.
// Het tijdelijke wachtwoord staat alleen in het antwoord; bij de eerste
// login kiest de gebruiker een eigen wachtwoord en stelt hij 2FA in.
func (s *Server) CreateAccount(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.CreateAccountJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	ttl := auth.MaxTempPasswordTTL
	if in.ValidHours != nil {
		if *in.ValidHours < 1 || *in.ValidHours > 24 {
			writeError(w, http.StatusBadRequest, "validation", "geldigheid: 1 tot 24 uur")
			return
		}
		ttl = time.Duration(*in.ValidHours) * time.Hour
	}
	ctx := r.Context()
	if s.authError(w, r, s.auth.Confirm(ctx, p, deref(in.Password), deref(in.TotpCode), "account_created")) {
		return
	}
	res, err := s.auth.CreateLocalUser(ctx, events.User(p.User.ID), in.Username, store.UserRole(in.Role), ttl)
	if errors.Is(err, auth.ErrUsernameTaken) {
		writeError(w, http.StatusConflict, "username_taken", "deze gebruikersnaam bestaat al")
		return
	}
	if s.authError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": res.User.ID, "username": res.User.Username, "role": string(res.User.Role),
		"temp_password": res.TempPassword, "expires_at": res.ExpiresAt.UTC(),
	})
}

// SetAccountRole (backlog 326): de rol van een ander account wijzigen.
func (s *Server) SetAccountRole(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.SetAccountRoleJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	role := store.UserRole(in.Role)
	if role != store.UserRoleAdmin && role != store.UserRoleViewer {
		writeError(w, http.StatusBadRequest, "validation", "rol moet admin of viewer zijn")
		return
	}
	ctx := r.Context()
	var username, cur string
	var breakGlass bool
	err := s.pool.QueryRow(ctx, `SELECT username, role::text, break_glass FROM users WHERE id = $1`, userID).Scan(&username, &cur, &breakGlass)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found", "account niet gevonden")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if userID == p.User.ID {
		writeError(w, http.StatusConflict, "own_account", "je eigen rol kan je niet wijzigen; laat een andere beheerder het doen")
		return
	}
	if cur == string(role) {
		writeError(w, http.StatusConflict, "unchanged", "dit account heeft die rol al")
		return
	}
	if breakGlass {
		writeError(w, http.StatusConflict, "break_glass", "een break-glass-account is altijd beheerder; zet eerst break-glass uit")
		return
	}
	if s.authError(w, r, s.auth.Confirm(ctx, p, deref(in.Password), deref(in.TotpCode), "account_role")) {
		return
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if cur == "admin" {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT id FROM users WHERE role = 'admin' AND disabled_at IS NULL FOR UPDATE) a`).Scan(&n); err != nil {
			s.internalError(w, r, err)
			return
		}
		if n <= 1 {
			writeError(w, http.StatusConflict, "last_admin", "dit is het laatste actieve beheerdersaccount")
			return
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET role = $2, updated_at = now() WHERE id = $1`, userID, role); err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.ev.Write(ctx, s.q.WithTx(tx), events.Event{
		Actor: events.User(p.User.ID), SubjectType: "user", SubjectID: userID.String(),
		Action: "user.role_changed", Payload: map[string]any{"username": username, "from": cur, "to": string(role), "via": "gui"},
	}); err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SetAccountBreakGlass (backlog 327): een account als break-glass markeren
// of dat weer weghalen. Break-glass is altijd beheerder en lokaal: nooit aan
// Authentik gekoppeld, en de Authentik-groepen veranderen de rol niet.
func (s *Server) SetAccountBreakGlass(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.SetAccountBreakGlassJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var username, role string
	var cur, linked bool
	err := s.pool.QueryRow(ctx, `SELECT username, role::text, break_glass, oidc_subject IS NOT NULL FROM users WHERE id = $1`, userID).
		Scan(&username, &role, &cur, &linked)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found", "account niet gevonden")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	switch {
	case userID == p.User.ID:
		writeError(w, http.StatusConflict, "own_account", "maak een apart account voor break-glass; je eigen dagelijkse account hoort het niet te zijn")
		return
	case cur == in.BreakGlass:
		writeError(w, http.StatusConflict, "unchanged", "dit account staat al zo")
		return
	case in.BreakGlass && role != "admin":
		writeError(w, http.StatusConflict, "not_admin", "maak het account eerst beheerder")
		return
	case in.BreakGlass && linked:
		writeError(w, http.StatusConflict, "linked", "ontkoppel het account eerst van Authentik")
		return
	}
	if s.authError(w, r, s.auth.Confirm(ctx, p, deref(in.Password), deref(in.TotpCode), "account_break_glass")) {
		return
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE users SET break_glass = $2, updated_at = now() WHERE id = $1`, userID, in.BreakGlass); err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.ev.Write(ctx, s.q.WithTx(tx), events.Event{
		Actor: events.User(p.User.ID), SubjectType: "user", SubjectID: userID.String(),
		Action: "user.break_glass_changed", Payload: map[string]any{"username": username, "break_glass": in.BreakGlass},
	}); err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ResetAccount (backlog 329): een ander account herstellen vanuit de GUI,
// zoals de CLI-reset. Het tijdelijke wachtwoord staat alleen in het antwoord.
func (s *Server) ResetAccount(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.ResetAccountJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	ttl := auth.TempPasswordTTL
	if in.ValidHours != nil {
		if *in.ValidHours < 1 || *in.ValidHours > 24 {
			writeError(w, http.StatusBadRequest, "validation", "geldigheid: 1 tot 24 uur")
			return
		}
		ttl = time.Duration(*in.ValidHours) * time.Hour
	}
	ctx := r.Context()
	if userID == p.User.ID {
		writeError(w, http.StatusConflict, "own_account", "je eigen account herstel je met Wachtwoord wijzigen en Tweestapsverificatie")
		return
	}
	var username string
	err := s.pool.QueryRow(ctx, `SELECT username FROM users WHERE id = $1`, userID).Scan(&username)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found", "account niet gevonden")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if s.authError(w, r, s.auth.Confirm(ctx, p, deref(in.Password), deref(in.TotpCode), "account_reset")) {
		return
	}
	res, err := s.auth.ResetUserByAdmin(ctx, events.User(p.User.ID), username, ttl)
	if s.authError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"username": res.User.Username, "temp_password": res.TempPassword, "expires_at": res.ExpiresAt.UTC(), "sessions": res.Sessions,
	})
}

// SetAccountNote (backlog 346): de notitie van een account.
func (s *Server) SetAccountNote(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.SetAccountNoteJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > 500 {
		writeError(w, http.StatusBadRequest, "validation", "de notitie is langer dan 500 tekens")
		return
	}
	ctx := r.Context()
	var username, old string
	err := s.pool.QueryRow(ctx, `SELECT username, note FROM users WHERE id = $1`, userID).Scan(&username, &old)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found", "account niet gevonden")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if old == note {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if _, err := s.pool.Exec(ctx, `UPDATE users SET note = $2, updated_at = now() WHERE id = $1`, userID, note); err != nil {
		s.internalError(w, r, err)
		return
	}
	_ = s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(p.User.ID), SubjectType: "user", SubjectID: userID.String(),
		Action: "user.note_changed", Payload: map[string]any{"username": username},
	})
	w.WriteHeader(http.StatusNoContent)
}

// ReauthLocal bevestigt een gevoelige actie met het ClusterForge-wachtwoord
// of de TOTP-code, ook in een sessie via Authentik (
// alles moet standalone blijven werken; Authentik is hoogstens een extra
// manier). Daarna geldt de sessie als net bevestigd, zoals na opnieuw
// aanmelden bij Authentik.
func (s *Server) ReauthLocal(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "log eerst in")
		return
	}
	var in gen.ReauthLocalJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	pw, code := strings.TrimSpace(deref(in.Password)), strings.TrimSpace(deref(in.TotpCode))
	if pw == "" && code == "" {
		writeError(w, http.StatusBadRequest, "invalid", "vul je ClusterForge-wachtwoord of de code van je tweestapsverificatie in")
		return
	}
	ctx := r.Context()
	// Met een ingevuld wachtwoord of een code neemt Confirm altijd de
	// lokale weg, ook in een sessie via Authentik.
	if s.authError(w, r, s.auth.Confirm(ctx, p, deref(in.Password), code, "reauth")) {
		return
	}
	mfa := p.User.TotpEnabledAt != nil && p.User.TotpSecret != nil
	n, err := s.q.SetSessionReauth(ctx, store.SetSessionReauthParams{ID: p.SessionID, UserID: p.User.ID, Mfa: mfa})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if n == 0 {
		writeError(w, http.StatusUnauthorized, "unauthorized", "je sessie is verlopen; log opnieuw in")
		return
	}
	_ = s.ev.Write(events.WithRequest(ctx, clientIP(r), p.SessionID), nil, events.Event{
		Actor: events.User(p.User.ID), SubjectType: "user", SubjectID: p.User.ID.String(),
		Action: "auth.reauth", Payload: map[string]any{"method": "local", "mfa": mfa},
	})
	w.WriteHeader(http.StatusNoContent)
}
