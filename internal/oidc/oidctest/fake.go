// Package oidctest is een nagespeelde OIDC-provider (zoals Authentik) voor
// tests: discovery, JWKS en een token-endpoint dat PKCE controleert.
package oidctest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

// Fake is een provider met één RSA-sleutel.
type Fake struct {
	Srv      *httptest.Server
	Issuer   string
	ClientID string
	Secret   string
	Key      *rsa.PrivateKey

	mu      sync.Mutex
	pending map[string]pending
}

type pending struct {
	nonce, challenge, redirect string
	claims                     map[string]any
}

// New start de provider; issuer is <url>/application/o/clusterforge/ zoals
// bij Authentik.
func New(t *testing.T, clientID, secret string) *Fake {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &Fake{ClientID: clientID, Secret: secret, Key: key, pending: map[string]pending{}}
	mux := http.NewServeMux()
	f.Srv = httptest.NewServer(mux)
	t.Cleanup(f.Srv.Close)
	f.Issuer = f.Srv.URL + "/application/o/clusterforge/"
	mux.HandleFunc("/application/o/clusterforge/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 f.Issuer,
			"authorization_endpoint": f.Srv.URL + "/application/o/authorize/",
			"token_endpoint":         f.Srv.URL + "/application/o/token/",
			"jwks_uri":               f.Srv.URL + "/application/o/clusterforge/jwks/",
			"userinfo_endpoint":      f.Srv.URL + "/application/o/userinfo/",
			"end_session_endpoint":   f.Srv.URL + "/application/o/clusterforge/end-session/",
		})
	})
	mux.HandleFunc("/application/o/clusterforge/jwks/", func(w http.ResponseWriter, r *http.Request) {
		pub := key.PublicKey
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{
			"kty": "RSA", "kid": "k1", "use": "sig", "alg": "RS256",
			"n": b64(pub.N.Bytes()), "e": b64(big.NewInt(int64(pub.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/application/o/token/", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("client_id") != f.ClientID || (f.Secret != "" && r.PostForm.Get("client_secret") != f.Secret) {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client"})
			return
		}
		f.mu.Lock()
		p, ok := f.pending[r.PostForm.Get("code")]
		delete(f.pending, r.PostForm.Get("code"))
		f.mu.Unlock()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || b64(sum[:]) != p.challenge || r.PostForm.Get("redirect_uri") != p.redirect {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		claims := map[string]any{
			"iss": f.Issuer, "aud": f.ClientID, "exp": time.Now().Add(5 * time.Minute).Unix(),
			"iat": time.Now().Unix(), "auth_time": time.Now().Unix(), "nonce": p.nonce,
		}
		for k, v := range p.claims {
			claims[k] = v
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": f.Sign(claims)})
	})
	return f
}

// Authorize speelt het aanmelden na: neemt de autorisatie-URL en geeft de
// URL terug waarnaar Authentik de browser stuurt (redirect met code en
// state). claims komen in het ID-token (sub, preferred_username, groups,
// amr, ...).
func (f *Fake) Authorize(t *testing.T, authURL string, claims map[string]any) string {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("client_id") != f.ClientID || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("autorisatie-URL: %s", authURL)
	}
	code := b64([]byte(time.Now().String()))
	f.mu.Lock()
	f.pending[code] = pending{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), claims: claims}
	f.mu.Unlock()
	return q.Get("redirect_uri") + "?code=" + url.QueryEscape(code) + "&state=" + url.QueryEscape(q.Get("state"))
}

// Sign maakt een RS256-JWT.
func (f *Fake) Sign(claims map[string]any) string {
	hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1", "typ": "JWT"})
	body, _ := json.Marshal(claims)
	in := b64(hdr) + "." + b64(body)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.Key, crypto.SHA256, sum[:])
	if err != nil {
		panic(err)
	}
	return in + "." + b64(sig)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
