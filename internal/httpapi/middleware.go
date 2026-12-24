package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"golang.org/x/time/rate"

	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/webui"
)

const (
	sessionCookie = "cf_session"
	csrfHeader    = "X-CSRF-Token"
)

type ctxKey int

const principalKey ctxKey = iota

func principalFrom(ctx context.Context) (auth.Principal, bool) {
	p, ok := ctx.Value(principalKey).(auth.Principal)
	return p, ok
}

// publicRoutes hebben geen sessie nodig.
var publicRoutes = map[string]bool{
	"GET /api/v1/health":             true,
	"GET /api/v1/health/monitoring":  true,
	"GET /api/v1/auth/oidc":          true,
	"GET /api/v1/locale":             true,
	"GET /api/v1/branding":           true,
	"GET /api/v1/auth/oidc/start":    true,
	"GET /api/v1/auth/oidc/callback": true,
	"POST /api/v1/auth/login":        true,
	"POST /api/v1/auth/recovery":     true,
	"POST /api/v1/agents/enroll":     true,
	"POST /api/v1/agents/claim":      true,
	// A button in a notification: the phone has no session, the key of
	// the button is the permission (plugin meldknoppen).
	"POST /api/v1/notify/button": true,
}

// requireSession laat alleen requests met een geldige sessie door en eist
// een CSRF-token op alles wat iets kan wijzigen.
func (s *Server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if publicRoutes[r.Method+" "+r.URL.Path] {
			next.ServeHTTP(w, r.WithContext(events.WithRequest(r.Context(), clientIP(r), nil)))
			return
		}
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "niet ingelogd")
			return
		}
		actx, cancel := context.WithTimeout(r.Context(), s.sessionTimeout)
		p, err := s.auth.Authenticate(actx, c.Value)
		cancel()
		if err != nil {
			if err != auth.ErrNoSession {
				s.internalError(w, r, fmt.Errorf("sessie controleren: %w", err))
				return
			}
			s.clearSessionCookie(w, r)
			writeError(w, http.StatusUnauthorized, "unauthenticated", "sessie verlopen")
			return
		}
		if !isSafeMethod(r.Method) {
			if !p.CheckCSRF(r.Header.Get(csrfHeader)) {
				writeError(w, http.StatusForbidden, "csrf", "ontbrekende of onjuiste CSRF-token")
				return
			}
		}
		// Via Authentik is het lokale wachtwoord en de lokale TOTP niet nodig.
		if p.AuthMethod != auth.MethodOIDC && auth.SetupPending(p.User) && !setupRoute(p.User, r.Method+" "+r.URL.Path) {
			writeError(w, http.StatusForbidden, "account_setup_required", auth.ErrSetupRequired.Error())
			return
		}
		if p.Refreshed {
			s.setSessionCookie(w, r, c.Value, p.ExpiresAt)
		}
		// Elk event van deze request krijgt het IP en de sessie mee.
		ctx := events.WithRequest(context.WithValue(r.Context(), principalKey, p), clientIP(r), p.SessionID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// setupRoute zegt welke calls mogen zolang een gebruiker na een reset nog
// geen nieuw wachtwoord of geen nieuwe TOTP heeft: eerst het wachtwoord,
// dan de TOTP.
func setupRoute(u store.User, route string) bool {
	switch route {
	case "GET /api/v1/auth/me", "POST /api/v1/auth/logout":
		return true
	case "POST /api/v1/auth/reset/password":
		return u.MustChangePassword
	case "POST /api/v1/auth/totp/setup", "POST /api/v1/auth/totp/enable":
		return !u.MustChangePassword
	}
	return false
}

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// secureCookie: the Secure flag when the setting asks for it, and always on
// a request that came in over TLS (the server's own HTTPS listener).
func (s *Server) secureCookie(r *http.Request) bool {
	return s.cfg.SecureCookies || (r != nil && r.TLS != nil)
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   s.secureCookie(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.secureCookie(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		// Webcheck 14/12 (securityheaders B): HSTS en Permissions-Policy.
		// HSTS telt alleen over https (achter NPM); een browser negeert het
		// over http.
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		// Zonder inline scripts; de pagina's van de webinterface krijgen
		// van webui hun eigen beleid met de hashes van hun scripts.
		h.Set("Content-Security-Policy", webui.BaseCSP)
		// API answers carry session-bound data (settings, tokens, audit):
		// never keep them in a browser or proxy cache. Handlers that serve
		// cacheable files set their own Cache-Control and override this.
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// logPath is the request path for the log, without the one-time move key
// of the old /selfexport/{token}/{what} form (security review CF-08).
func logPath(r *http.Request) string {
	p := r.URL.Path
	if rest, ok := strings.CutPrefix(p, "/selfexport/"); ok {
		if i := strings.LastIndexByte(rest, '/'); i >= 0 {
			p = "/selfexport/[redacted]" + rest[i:]
		}
	}
	// No line breaks from the request in the log.
	return strings.NewReplacer("\n", "", "\r", "").Replace(p)
}

// slowRequest is hoe lang een request mag lopen voor er een waarschuwing in
// de log komt. Zonder die regel is een request die blijft hangen (bijv. op
// een volle databasepool) volledig onzichtbaar: de gewone regel komt pas na
// afloop, en alleen op debugniveau.
const slowRequest = 30 * time.Second

func requestLogger(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			start := time.Now()
			// Streams (live-updates, assistent, console) blijven bewust lang open.
			if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") && !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				method, path, ip := r.Method, logPath(r), clientIP(r)
				slow := time.AfterFunc(slowRequest, func() {
					log.LogAttrs(context.Background(), slog.LevelWarn, "request loopt nog na 30 s",
						slog.String("method", method),
						slog.String("path", path),
						slog.String("ip", ip),
					)
				})
				defer slow.Stop()
			}
			next.ServeHTTP(ww, r)
			log.LogAttrs(r.Context(), slog.LevelDebug, "request",
				slog.String("method", r.Method),
				slog.String("path", logPath(r)),
				slog.Int("status", ww.Status()),
				slog.Duration("duration", time.Since(start)),
				slog.String("ip", clientIP(r)),
			)
		})
	}
}

// forwardedClientIP neemt het client-IP over uit X-Forwarded-For. Alleen het
// laatste adres telt: dat heeft de eigen reverse proxy toegevoegd, de
// adressen ervoor kan de client zelf verzinnen. With trusted proxies
// (CF_TRUSTED_PROXIES) the header counts only on requests that come from
// one of them; otherwise anyone who reaches the server directly could pick
// the address that throttling and the audit log see (security review CF-10).
func forwardedClientIP(trusted []netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if xff := r.Header.Get("X-Forwarded-For"); xff != "" && fromTrustedProxy(r, trusted) {
				parts := strings.Split(xff, ",")
				if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
					r.RemoteAddr = net.JoinHostPort(ip.String(), "0")
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// fromTrustedProxy says whether the direct peer is a trusted proxy; an
// empty list trusts every peer (CF_TRUST_PROXY_HEADERS alone, as before).
func fromTrustedProxy(r *http.Request, trusted []netip.Prefix) bool {
	if len(trusted) == 0 {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ipLimiter beperkt het aantal inlogpogingen per IP-adres.
type ipLimiter struct {
	mu      sync.Mutex
	every   rate.Limit
	burst   int
	entries map[string]*limiterEntry
}

type limiterEntry struct {
	lim  *rate.Limiter
	seen time.Time
}

func newIPLimiter(every time.Duration, burst int) *ipLimiter {
	return &ipLimiter{every: rate.Every(every), burst: burst, entries: map[string]*limiterEntry{}}
}

func (l *ipLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.entries) > 10000 {
		for k, e := range l.entries {
			if now.Sub(e.seen) > time.Hour {
				delete(l.entries, k)
			}
		}
	}
	e, ok := l.entries[ip]
	if !ok {
		e = &limiterEntry{lim: rate.NewLimiter(l.every, l.burst)}
		l.entries[ip] = e
	}
	e.seen = now
	return e.lim.Allow()
}
