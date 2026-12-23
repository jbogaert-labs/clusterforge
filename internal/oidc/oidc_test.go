package oidc_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/oidc"
	"github.com/Jonasz1996/clusterforge/internal/oidc/oidctest"
)

func TestDiscoverAndVerify(t *testing.T) {
	f := oidctest.New(t, "cf", "geheim")
	ctx := context.Background()
	var c oidc.Client
	// Zonder slash op het einde vindt hij de issuer ook.
	p, err := c.Discover(ctx, strings.TrimSuffix(f.Issuer, "/"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Issuer != f.Issuer {
		t.Fatalf("issuer %q", p.Issuer)
	}
	base := func() map[string]any {
		return map[string]any{
			"iss": f.Issuer, "aud": "cf", "sub": "abc", "nonce": "n1", "preferred_username": "morgan",
			"groups": []string{"cf-admins"}, "amr": []string{"pwd", "mfa"},
			"exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(),
		}
	}
	cl, err := c.Verify(ctx, p, f.Sign(base()), "cf", "", "n1")
	if err != nil {
		t.Fatal(err)
	}
	if cl.Subject != "abc" || cl.PreferredUsername != "morgan" || !cl.MFA() || len(cl.Groups) != 1 {
		t.Fatalf("claims: %+v", cl)
	}
	cases := map[string]func(m map[string]any){
		"andere nonce":  func(m map[string]any) { m["nonce"] = "n2" },
		"andere aud":    func(m map[string]any) { m["aud"] = "iets-anders" },
		"andere issuer": func(m map[string]any) { m["iss"] = "https://elders/" },
		"verlopen":      func(m map[string]any) { m["exp"] = time.Now().Add(-time.Hour).Unix() },
		"zonder sub":    func(m map[string]any) { delete(m, "sub") },
	}
	for name, mut := range cases {
		m := base()
		mut(m)
		if _, err := c.Verify(ctx, p, f.Sign(m), "cf", "", "n1"); err == nil {
			t.Errorf("%s: geen fout", name)
		}
	}
	// Geknoeid met de inhoud: handtekening klopt niet meer.
	tok := f.Sign(base())
	parts := strings.Split(tok, ".")
	m := base()
	m["groups"] = []string{"cf-admins", "nog-iets"}
	b, _ := json.Marshal(m)
	parts[1] = base64.RawURLEncoding.EncodeToString(b)
	if _, err := c.Verify(ctx, p, strings.Join(parts, "."), "cf", "", "n1"); err == nil {
		t.Error("geknoeid token aanvaard")
	}
	// Zonder mfa in amr: geen MFA.
	m = base()
	m["amr"] = []string{"pwd"}
	if cl, err := c.Verify(ctx, p, f.Sign(m), "cf", "", "n1"); err != nil || cl.MFA() {
		t.Fatalf("pwd: %v %v", err, cl.MFA())
	}
}

func TestVerifyHS256(t *testing.T) {
	f := oidctest.New(t, "cf", "geheim")
	ctx := context.Background()
	var c oidc.Client
	p, err := c.Discover(ctx, f.Issuer)
	if err != nil {
		t.Fatal(err)
	}
	sign := func(secret string) string {
		hdr, _ := json.Marshal(map[string]string{"alg": "HS256"})
		body, _ := json.Marshal(map[string]any{"iss": f.Issuer, "aud": []string{"cf"}, "sub": "x", "nonce": "n", "exp": time.Now().Add(time.Minute).Unix()})
		in := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(body)
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(in))
		return in + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	}
	if _, err := c.Verify(ctx, p, sign("geheim"), "cf", "geheim", "n"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Verify(ctx, p, sign("fout"), "cf", "geheim", "n"); err == nil {
		t.Fatal("verkeerd geheim aanvaard")
	}
	// Zonder clientgeheim geen HS256 (anders kan iedereen tokens maken).
	if _, err := c.Verify(ctx, p, sign(""), "cf", "", "n"); err == nil {
		t.Fatal("HS256 zonder geheim aanvaard")
	}
	// CF-18: a provider that signs with a key refuses HS256 tokens, which
	// anyone with the client secret could forge.
	p.SigningAlgs = []string{"RS256", "HS256"}
	if _, err := c.Verify(ctx, p, sign("geheim"), "cf", "geheim", "n"); err == nil {
		t.Fatal("HS256 accepted from a provider that signs with RS256")
	}
	p.SigningAlgs = []string{"HS256"}
	if _, err := c.Verify(ctx, p, sign("geheim"), "cf", "geheim", "n"); err != nil {
		t.Fatalf("HS256-only provider: %v", err)
	}
}

// TestDiscoverRefusesHTTPIssuer: http:// only for loopback (CF-18).
func TestDiscoverRefusesHTTPIssuer(t *testing.T) {
	var c oidc.Client
	if _, err := c.Discover(context.Background(), "http://192.0.2.1/application/o/cf/"); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("http issuer on another host: %v", err)
	}
}

func TestAuthorizeURL(t *testing.T) {
	p := oidc.Provider{AuthURL: "https://auth/application/o/authorize/"}
	u := p.AuthorizeURL(oidc.AuthRequest{ClientID: "cf", RedirectURL: "https://cf/cb", State: "s", Nonce: "n", Verifier: "v", Reauth: true})
	for _, want := range []string{"code_challenge=" + oidc.Challenge("v"), "prompt=login", "max_age=0", "scope=openid+profile+email", "state=s"} {
		if !strings.Contains(u, want) {
			t.Errorf("%s mist %s", u, want)
		}
	}
}
