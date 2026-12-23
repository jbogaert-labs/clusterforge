// Package zoneopt is the zone optimisation plugin: it reads the security
// settings of a public DNS zone at its provider (Cloudflare first), shows per
// item the current value, the proposed value, why and the risk, and applies
// an item only after an administrator approves it. Every applied change keeps
// its previous value so it can be reverted, and is verified afterwards
// through public DNS and TLS rather than through the provider's own API.
//
// The package is built around the Provider interface so other DNS or CDN
// providers can be added without touching the service, the API or the page.
package zoneopt

import (
	"context"
	"encoding/json"
	"time"
)

// Plugin is the key in the plugin catalog.
const Plugin = "zone-optimalisatie"

// Item states.
const (
	// StateOK: the item already has the recommended value.
	StateOK = "ok"
	// StateProposal: a change is proposed and can be applied.
	StateProposal = "proposal"
	// StateBlocked: a change would help, but a precondition is not met
	// (Reason says which); nothing can be applied.
	StateBlocked = "blocked"
	// StateInfo: shown for awareness only; ClusterForge never changes it.
	StateInfo = "info"
	// StateError: the provider could not be read for this item.
	StateError = "error"
)

// Risk levels of applying an item.
const (
	RiskLow    = "low"
	RiskMedium = "medium"
	RiskHigh   = "high"
)

// Item keys. The page has a title, an explanation and a risk text per key.
const (
	KeyMinTLS      = "min_tls"
	KeySSLMode     = "ssl_mode"
	KeyCAA         = "caa"
	KeyDMARC       = "dmarc"
	KeyDNSSEC      = "dnssec"
	KeyHSTS        = "hsts"
	KeyAlwaysHTTPS = "always_https"
)

// Reason codes for blocked and info items; the page explains each.
const (
	ReasonCertCheck  = "cert_check"  // the origin certificate check failed
	ReasonNoNames    = "no_names"    // no published names to check
	ReasonNotTouched = "not_touched" // never changed by ClusterForge
	ReasonDSMissing  = "ds_missing"  // DNSSEC signs, but no DS at the registrar
	ReasonDMARCNone  = "dmarc_none"  // DMARC only monitors (p=none)
	ReasonRights     = "rights"      // the token may not read this item
	ReasonMailInUse  = "mail_in_use" // the zone sends mail: start with p=none
	ReasonNoMail     = "no_mail"     // the zone sends no mail: reject all
)

// Item is one setting of the zone.
type Item struct {
	Key      string `json:"key"`
	State    string `json:"state"`
	Current  string `json:"current"`
	Proposed string `json:"proposed,omitempty"`
	Risk     string `json:"risk"`
	// Warn marks items with a lasting effect that is hard to undo (HSTS,
	// DNSSEC); the page shows a warning next to them.
	Warn   bool   `json:"warn,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Detail holds extra lines: the names that failed the certificate
	// check, the DS record to add at the registrar, or an error.
	Detail []string `json:"detail,omitempty"`
}

// Origin is one address of the reverse proxy behind the provider.
type Origin struct {
	Host string `json:"host"`
	Addr string `json:"addr"`
}

// Env is what a provider needs besides its credentials.
type Env struct {
	Zone string
	// Names are the published names inside the zone.
	Names []string
	// Origins are the reverse proxy nodes the provider connects to.
	Origins []Origin
	// Issuers are the certificate authorities allowed in CAA.
	Issuers []string
	// DMARCReport is an optional mailbox for aggregate DMARC reports.
	DMARCReport string
	Net         *Net
}

// Verdict is the result of a public verification.
type Verdict struct {
	OK     bool     `json:"ok"`
	Detail []string `json:"detail,omitempty"`
}

// Provider is a DNS or CDN provider that holds the zone.
type Provider interface {
	// Key names the provider ("cloudflare").
	Key() string
	// Scan reads every item. It never changes anything; an item that
	// cannot be read is returned with StateError, not as an error.
	Scan(ctx context.Context, env Env) ([]Item, error)
	// Apply sets one item to its proposed value. The caller has checked
	// that the item is a proposal. before and after are opaque to the
	// service and are given back to Revert and Verify.
	Apply(ctx context.Context, env Env, it Item) (before, after json.RawMessage, err error)
	// Revert undoes an applied change.
	Revert(ctx context.Context, env Env, key string, before, after json.RawMessage) error
	// Verify checks an applied change from the outside: public DNS and TLS.
	Verify(ctx context.Context, env Env, key string, after json.RawMessage) Verdict
}

// Grace is how long a failed verification counts as pending: DNS caches
// and the provider's edge need time. DNSSEC waits for the DS record at the
// registrar, which a person adds by hand.
func Grace(key string) time.Duration {
	if key == KeyDNSSEC {
		return 7 * 24 * time.Hour
	}
	return time.Hour
}
