// Package oidc is het stuk OpenID Connect dat ClusterForge nodig heeft om
// via Authentik in te loggen: discovery, de autorisatie-URL met PKCE, de
// code inruilen en het ID-token controleren. Alleen de standaardbibliotheek:
// RS256/RS384/RS512, ES256/ES384 (JWKS) en HS256 (clientgeheim).
package oidc

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Provider is wat discovery over de identity provider vertelt.
type Provider struct {
	Issuer        string `json:"issuer"`
	AuthURL       string `json:"authorization_endpoint"`
	TokenURL      string `json:"token_endpoint"`
	UserinfoURL   string `json:"userinfo_endpoint"`
	JWKSURL       string `json:"jwks_uri"`
	EndSessionURL string `json:"end_session_endpoint"`
	// SigningAlgs are the ID token algorithms the provider offers
	// (id_token_signing_alg_values_supported).
	SigningAlgs []string `json:"id_token_signing_alg_values_supported"`
}

// AllowsHS256 says whether an ID token signed with HS256 (the client
// secret) is acceptable: only when the provider signs with nothing else.
// When it also offers an asymmetric algorithm, anyone who knows the client
// secret could otherwise forge an HS256 token that passes (security review
// CF-18). A provider that lists no algorithms keeps the old behaviour.
func (p Provider) AllowsHS256() bool {
	if len(p.SigningAlgs) == 0 {
		return true
	}
	for _, a := range p.SigningAlgs {
		if a != "HS256" {
			return false
		}
	}
	return true
}

// AllowInsecureIssuer allows an http:// issuer on another host than
// loopback (CF_OIDC_ALLOW_HTTP). Discovery, keys and tokens then cross the
// network in clear text, so anyone on the path can sign in as any linked
// user; off by default (security review CF-18).
var AllowInsecureIssuer bool

func loopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Claims zijn de velden uit het ID-token die ClusterForge gebruikt.
type Claims struct {
	Subject           string   `json:"sub"`
	PreferredUsername string   `json:"preferred_username"`
	Email             string   `json:"email"`
	Name              string   `json:"name"`
	Groups            []string `json:"groups"`
	AMR               []string `json:"amr"`
	AuthTime          int64    `json:"auth_time"`
	Nonce             string   `json:"nonce"`
}

// MFA zegt of de identity provider meldt dat er een tweede factor gebruikt
// is. Authentik zet "mfa" in amr na een authenticator-validatiestap.
func (c Claims) MFA() bool {
	for _, m := range c.AMR {
		switch m {
		case "mfa", "otp", "hwk", "swk", "sc":
			return true
		}
	}
	return false
}

// Client praat met één identity provider. HTTP is de client voor alle
// aanroepen; nil = een client met 10 s time-out.
type Client struct {
	HTTP *http.Client
	Now  func() time.Time

	mu   sync.Mutex
	keys map[string]jwksCache
}

type jwksCache struct {
	keys    []jwk
	fetched time.Time
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Discover leest /.well-known/openid-configuration onder issuer. Authentik
// geeft als issuer https://<host>/application/o/<slug>/; een ontbrekende of
// extra slash op het einde wordt rechtgezet naar wat de provider zegt.
func (c *Client) Discover(ctx context.Context, issuer string) (Provider, error) {
	issuer = strings.TrimSpace(issuer)
	u, err := url.Parse(issuer)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return Provider{}, fmt.Errorf("issuer moet een http(s)-adres zijn, zoals https://auth.voorbeeld.be/application/o/clusterforge/")
	}
	if u.Scheme == "http" && !loopbackHost(u.Hostname()) && !AllowInsecureIssuer {
		return Provider{}, fmt.Errorf("issuer over http is alleen toegestaan op localhost; gebruik https:// (of zet CF_OIDC_ALLOW_HTTP=true als het netwerk vertrouwd is)")
	}
	wk := strings.TrimSuffix(issuer, "/") + "/.well-known/openid-configuration"
	var p Provider
	if err := c.getJSON(ctx, wk, &p); err != nil {
		return Provider{}, fmt.Errorf("discovery %s: %w", wk, err)
	}
	if strings.TrimSuffix(p.Issuer, "/") != strings.TrimSuffix(issuer, "/") {
		return Provider{}, fmt.Errorf("de provider noemt zich %q, niet %q", p.Issuer, issuer)
	}
	if p.AuthURL == "" || p.TokenURL == "" || p.JWKSURL == "" {
		return Provider{}, errors.New("discovery mist authorization_endpoint, token_endpoint of jwks_uri")
	}
	return p, nil
}

func (c *Client) getJSON(ctx context.Context, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	res, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
}

// RandomString geeft n willekeurige bytes als URL-veilige tekst.
func RandomString(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Challenge is de PKCE-S256-challenge bij een verifier.
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthRequest zijn de waarden voor de autorisatie-URL.
type AuthRequest struct {
	ClientID    string
	RedirectURL string
	State       string
	Nonce       string
	Verifier    string
	// Reauth vraagt opnieuw aanmelden, ook met een lopende sessie bij de
	// provider (prompt=login, max_age=0).
	Reauth bool
}

// AuthURL is het adres waar de browser naartoe gaat om aan te melden.
func (p Provider) AuthorizeURL(r AuthRequest) string {
	v := url.Values{}
	v.Set("response_type", "code")
	v.Set("client_id", r.ClientID)
	v.Set("redirect_uri", r.RedirectURL)
	v.Set("scope", "openid profile email")
	v.Set("state", r.State)
	v.Set("nonce", r.Nonce)
	v.Set("code_challenge", Challenge(r.Verifier))
	v.Set("code_challenge_method", "S256")
	if r.Reauth {
		v.Set("prompt", "login")
		v.Set("max_age", "0")
	}
	sep := "?"
	if strings.Contains(p.AuthURL, "?") {
		sep = "&"
	}
	return p.AuthURL + sep + v.Encode()
}

// Exchange ruilt een code in voor een ID-token. Zonder clientgeheim is het
// een publieke client en volstaat PKCE.
func (c *Client) Exchange(ctx context.Context, p Provider, clientID, secret, code, redirectURL, verifier string) (string, error) {
	v := url.Values{}
	v.Set("grant_type", "authorization_code")
	v.Set("code", code)
	v.Set("redirect_uri", redirectURL)
	v.Set("code_verifier", verifier)
	v.Set("client_id", clientID)
	if secret != "" {
		// client_secret_post: Authentik en de meeste providers aanvaarden het.
		v.Set("client_secret", secret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.TokenURL, strings.NewReader(v.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := c.http().Do(req)
	if err != nil {
		return "", fmt.Errorf("token-endpoint: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	var body struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
		Desc    string `json:"error_description"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body)
	if res.StatusCode != http.StatusOK {
		if body.Error != "" {
			return "", fmt.Errorf("token-endpoint: %s %s", body.Error, body.Desc)
		}
		return "", fmt.Errorf("token-endpoint: HTTP %d", res.StatusCode)
	}
	if body.IDToken == "" {
		return "", errors.New("token-endpoint gaf geen id_token (staat scope openid aan?)")
	}
	return body.IDToken, nil
}

// clockSkew is hoeveel de klokken van ClusterForge en de provider mogen
// verschillen.
const clockSkew = 2 * time.Minute

// Verify controleert handtekening, issuer, audience, geldigheid en nonce
// van een ID-token en geeft de claims terug.
func (c *Client) Verify(ctx context.Context, p Provider, raw, clientID, secret, nonce string) (Claims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return Claims{}, errors.New("ID-token is geen JWT")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := decodePart(parts[0], &hdr); err != nil {
		return Claims{}, fmt.Errorf("JWT-header: %w", err)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Claims{}, errors.New("JWT-handtekening onleesbaar")
	}
	signed := []byte(parts[0] + "." + parts[1])
	if err := c.verifySig(ctx, p, hdr.Alg, hdr.Kid, secret, signed, sig); err != nil {
		return Claims{}, err
	}
	var std struct {
		Iss string          `json:"iss"`
		Aud json.RawMessage `json:"aud"`
		Azp string          `json:"azp"`
		Exp float64         `json:"exp"`
		Iat float64         `json:"iat"`
	}
	if err := decodePart(parts[1], &std); err != nil {
		return Claims{}, fmt.Errorf("JWT-inhoud: %w", err)
	}
	var cl Claims
	if err := decodePart(parts[1], &cl); err != nil {
		return Claims{}, fmt.Errorf("JWT-inhoud: %w", err)
	}
	if std.Iss != p.Issuer {
		return Claims{}, fmt.Errorf("token komt van %q, verwacht %q", std.Iss, p.Issuer)
	}
	var auds []string
	var one string
	if json.Unmarshal(std.Aud, &one) == nil {
		auds = []string{one}
	} else if err := json.Unmarshal(std.Aud, &auds); err != nil {
		return Claims{}, errors.New("token zonder geldige aud")
	}
	if !slices.Contains(auds, clientID) {
		return Claims{}, errors.New("token is niet voor deze client (aud)")
	}
	if len(auds) > 1 && std.Azp != "" && std.Azp != clientID {
		return Claims{}, errors.New("token is niet voor deze client (azp)")
	}
	now := c.now()
	if std.Exp == 0 || now.After(time.Unix(int64(std.Exp), 0).Add(clockSkew)) {
		return Claims{}, errors.New("token is verlopen (klopt de klok?)")
	}
	if std.Iat != 0 && time.Unix(int64(std.Iat), 0).After(now.Add(clockSkew)) {
		return Claims{}, errors.New("token komt uit de toekomst (klopt de klok?)")
	}
	if !subtleEq(cl.Nonce, nonce) {
		return Claims{}, errors.New("nonce klopt niet")
	}
	if cl.Subject == "" {
		return Claims{}, errors.New("token zonder sub")
	}
	return cl, nil
}

func subtleEq(a, b string) bool {
	return a != "" && hmac.Equal([]byte(a), []byte(b))
}

func decodePart(s string, out any) error {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (c *Client) verifySig(ctx context.Context, p Provider, alg, kid, secret string, signed, sig []byte) error {
	switch alg {
	case "HS256":
		if !p.AllowsHS256() {
			return errors.New("token is met HS256 ondertekend, maar de provider ondertekent met een sleutel; HS256 wordt dan geweigerd")
		}
		if secret == "" {
			return errors.New("token is met HS256 ondertekend maar er is geen clientgeheim; kies in Authentik een signing key")
		}
		m := hmac.New(sha256.New, []byte(secret))
		m.Write(signed)
		if !hmac.Equal(m.Sum(nil), sig) {
			return errors.New("handtekening van het token klopt niet")
		}
		return nil
	case "RS256", "RS384", "RS512", "ES256", "ES384":
	default:
		return fmt.Errorf("handtekening %q wordt niet ondersteund", alg)
	}
	keys, err := c.jwks(ctx, p, false)
	if err != nil {
		return err
	}
	if !hasKid(keys, kid) {
		// Sleutel gewisseld bij de provider: één keer opnieuw ophalen.
		if keys, err = c.jwks(ctx, p, true); err != nil {
			return err
		}
	}
	for _, k := range keys {
		if kid != "" && k.Kid != "" && k.Kid != kid {
			continue
		}
		if k.verify(alg, signed, sig) {
			return nil
		}
	}
	return errors.New("handtekening van het token klopt niet")
}

func hasKid(keys []jwk, kid string) bool {
	if kid == "" {
		return len(keys) > 0
	}
	for _, k := range keys {
		if k.Kid == kid {
			return true
		}
	}
	return false
}

func (c *Client) jwks(ctx context.Context, p Provider, refresh bool) ([]jwk, error) {
	c.mu.Lock()
	cached, ok := c.keys[p.JWKSURL]
	c.mu.Unlock()
	// Niet vaker dan eens per 30 s opnieuw ophalen, ook bij een onbekende kid.
	if ok && (!refresh || c.now().Sub(cached.fetched) < 30*time.Second) && c.now().Sub(cached.fetched) < time.Hour {
		return cached.keys, nil
	}
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := c.getJSON(ctx, p.JWKSURL, &set); err != nil {
		return nil, fmt.Errorf("JWKS ophalen: %w", err)
	}
	c.mu.Lock()
	if c.keys == nil {
		c.keys = map[string]jwksCache{}
	}
	c.keys[p.JWKSURL] = jwksCache{keys: set.Keys, fetched: c.now()}
	c.mu.Unlock()
	return set.Keys, nil
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func (k jwk) verify(alg string, signed, sig []byte) bool {
	if k.Use != "" && k.Use != "sig" {
		return false
	}
	var h hash.Hash
	var ch crypto.Hash
	switch alg {
	case "RS256", "ES256":
		h, ch = sha256.New(), crypto.SHA256
	case "RS384", "ES384":
		h, ch = sha512.New384(), crypto.SHA384
	case "RS512":
		h, ch = sha512.New(), crypto.SHA512
	}
	h.Write(signed)
	digest := h.Sum(nil)
	switch {
	case strings.HasPrefix(alg, "RS") && k.Kty == "RSA":
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(e) > 4 {
			return false
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		return rsa.VerifyPKCS1v15(pub, ch, digest, sig) == nil
	case strings.HasPrefix(alg, "ES") && k.Kty == "EC":
		var curve elliptic.Curve
		size := 32
		switch k.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve, size = elliptic.P384(), 48
		default:
			return false
		}
		if (alg == "ES256") != (k.Crv == "P-256") || len(sig) != 2*size {
			return false
		}
		x, err1 := base64.RawURLEncoding.DecodeString(k.X)
		y, err2 := base64.RawURLEncoding.DecodeString(k.Y)
		if err1 != nil || err2 != nil {
			return false
		}
		if len(x) > size || len(y) > size {
			return false
		}
		point := make([]byte, 1+2*size)
		point[0] = 4
		copy(point[1+size-len(x):1+size], x)
		copy(point[1+2*size-len(y):], y)
		pub, err := ecdsa.ParseUncompressedPublicKey(curve, point)
		if err != nil {
			return false
		}
		r := new(big.Int).SetBytes(sig[:size])
		s := new(big.Int).SetBytes(sig[size:])
		return ecdsa.Verify(pub, digest, r, s)
	}
	return false
}
