package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// The CSRF token of a session follows from the session token, which only the
// browser has. The database keeps its SHA-256, as it does for the session
// token itself, so a copy of the database gives no usable token.

// csrfHashPrefix marks a hash; a value without it is a token an older server
// stored.
const csrfHashPrefix = "sha256:"

func csrfToken(session string) string {
	m := hmac.New(sha256.New, []byte(session))
	m.Write([]byte("clusterforge csrf"))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func csrfStored(token string) string {
	h := sha256.Sum256([]byte(token))
	return csrfHashPrefix + hex.EncodeToString(h[:])
}

// CheckCSRF says whether got is the CSRF token of the session. A page that
// was open during the update still sends the token from before; its hash is
// in the database until the session ends.
func (p Principal) CheckCSRF(got string) bool {
	if got == "" {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(p.CSRFToken)) == 1 {
		return true
	}
	stored := p.csrfStored
	if stored == "" {
		return false
	}
	if !strings.HasPrefix(stored, csrfHashPrefix) {
		stored = csrfStored(stored)
	}
	return subtle.ConstantTimeCompare([]byte(csrfStored(got)), []byte(stored)) == 1
}

// HashCSRFTokens replaces the tokens an older server stored by their hash.
func (s *Service) HashCSRFTokens(ctx context.Context) (int64, error) { return s.q.HashCSRFTokens(ctx) }
