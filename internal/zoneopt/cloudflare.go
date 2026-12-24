package zoneopt

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Jonasz1996/clusterforge/internal/cloudflare"
)

// recordComment marks the DNS records this plugin creates.
const recordComment = "ClusterForge zone optimisation"

// maxOriginFailures is after how many failures the check of the origins stops:
// strict mode is blocked anyway and the list says enough.
const maxOriginFailures = 50

// Cloudflare is the provider for a zone at Cloudflare. Reading needs a token
// with Zone: Zone Settings: Read and Zone: DNS: Read; applying needs the
// matching Edit rights for the item (Zone Settings for TLS and SSL mode, DNS
// for CAA, DMARC and DNSSEC).
type Cloudflare struct {
	C      *cloudflare.Client
	ZoneID string
}

// Key implements Provider.
func (p *Cloudflare) Key() string { return "cloudflare" }

func (p *Cloudflare) zone(path string) string {
	return "/zones/" + url.PathEscape(p.ZoneID) + path
}

func (p *Cloudflare) setting(ctx context.Context, name string, out any) error {
	var env struct {
		Value json.RawMessage `json:"value"`
	}
	if err := p.C.Do(ctx, http.MethodGet, p.zone("/settings/"+name), nil, &env); err != nil {
		return err
	}
	return json.Unmarshal(env.Value, out)
}

func (p *Cloudflare) setSetting(ctx context.Context, name string, v any) error {
	return p.C.Do(ctx, http.MethodPatch, p.zone("/settings/"+name), map[string]any{"value": v}, nil)
}

// cfRecord is a DNS record with the structured data CAA needs.
type cfRecord struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content,omitempty"`
	Data    *CAA   `json:"data,omitempty"`
	TTL     int    `json:"ttl,omitempty"`
	Comment string `json:"comment,omitempty"`
}

func (p *Cloudflare) records(ctx context.Context, typ, name string) ([]cfRecord, error) {
	var rs []cfRecord
	err := p.C.Do(ctx, http.MethodGet, p.zone("/dns_records?per_page=100&type="+url.QueryEscape(typ)+"&name="+url.QueryEscape(name)), nil, &rs)
	return rs, err
}

// allRecords are the records of a type in the whole zone, page by page.
func (p *Cloudflare) allRecords(ctx context.Context, typ string) ([]cfRecord, error) {
	const perPage = 100
	var out []cfRecord
	for page := 1; ; page++ {
		var rs []cfRecord
		if err := p.C.Do(ctx, http.MethodGet, p.zone(fmt.Sprintf("/dns_records?per_page=%d&page=%d&type=%s", perPage, page, url.QueryEscape(typ))), nil, &rs); err != nil {
			return nil, err
		}
		out = append(out, rs...)
		if len(rs) < perPage {
			return out, nil
		}
	}
}

func (p *Cloudflare) create(ctx context.Context, r cfRecord) (cfRecord, error) {
	var out cfRecord
	r.Comment, r.TTL = recordComment, 1
	err := p.C.Do(ctx, http.MethodPost, p.zone("/dns_records"), r, &out)
	return out, err
}

func (p *Cloudflare) remove(ctx context.Context, id string) error {
	err := p.C.Do(ctx, http.MethodDelete, p.zone("/dns_records/"+url.PathEscape(id)), nil, nil)
	var ae *cloudflare.APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return nil // already gone
	}
	return err
}

type dnssecState struct {
	Status string `json:"status"`
	DS     string `json:"ds"`
	KeyTag int    `json:"key_tag"`
}

func (p *Cloudflare) dnssec(ctx context.Context) (dnssecState, error) {
	var d dnssecState
	err := p.C.Do(ctx, http.MethodGet, p.zone("/dnssec"), nil, &d)
	return d, err
}

// itemErr turns a read error into an item: a refused token is a matter of
// rights, the rest is shown as it is.
func itemErr(key string, err error) Item {
	it := Item{Key: key, State: StateError, Risk: RiskLow, Detail: []string{err.Error()}}
	var ae *cloudflare.APIError
	if errors.As(err, &ae) && (ae.Status == http.StatusForbidden || ae.Status == http.StatusUnauthorized) {
		it.Reason, it.Detail = ReasonRights, []string{ae.Msg}
	}
	return it
}

// Scan implements Provider.
func (p *Cloudflare) Scan(ctx context.Context, env Env) ([]Item, error) {
	var (
		mu    sync.Mutex
		items = map[string]Item{}
		wg    sync.WaitGroup
	)
	run := func(key string, f func(context.Context, Env) (Item, error)) {
		wg.Go(func() {
			it, err := f(ctx, env)
			if err != nil {
				it = itemErr(key, err)
			}
			it.Key = key
			mu.Lock()
			items[key] = it
			mu.Unlock()
		})
	}
	run(KeyMinTLS, p.scanMinTLS)
	run(KeySSLMode, p.scanSSLMode)
	run(KeyCAA, p.scanCAA)
	run(KeyDMARC, p.scanDMARC)
	run(KeyDNSSEC, p.scanDNSSEC)
	run(KeyHSTS, p.scanHSTS)
	run(KeyAlwaysHTTPS, p.scanAlwaysHTTPS)
	wg.Wait()
	out := make([]Item, 0, len(items))
	for _, k := range []string{KeyMinTLS, KeySSLMode, KeyCAA, KeyDMARC, KeyDNSSEC, KeyHSTS, KeyAlwaysHTTPS} {
		out = append(out, items[k])
	}
	return out, nil
}

func (p *Cloudflare) scanMinTLS(ctx context.Context, _ Env) (Item, error) {
	var v string
	if err := p.setting(ctx, "min_tls_version", &v); err != nil {
		return Item{}, err
	}
	it := Item{Current: v, Risk: RiskLow}
	if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 1.2 {
		it.State = StateOK
		return it, nil
	}
	it.State, it.Proposed = StateProposal, "1.2"
	return it, nil
}

func (p *Cloudflare) scanSSLMode(ctx context.Context, env Env) (Item, error) {
	var v string
	if err := p.setting(ctx, "ssl", &v); err != nil {
		return Item{}, err
	}
	it := Item{Current: v, Risk: RiskMedium}
	if v == "strict" || v == "origin_pull" {
		it.State = StateOK
		return it, nil
	}
	it.Proposed = "strict"
	if len(env.Names) == 0 || len(env.Origins) == 0 {
		it.State, it.Reason = StateBlocked, ReasonNoNames
		return it, nil
	}
	// Strict mode makes the edge refuse any origin certificate that is not
	// valid, so it is only proposed once every published name passes the
	// same check on every node of the reverse proxy.
	if bad := originCheck(ctx, env); len(bad) > 0 {
		it.State, it.Reason, it.Detail = StateBlocked, ReasonCertCheck, bad
		return it, nil
	}
	it.State = StateProposal
	return it, nil
}

// originCheck checks the certificate of every published name on every
// origin and returns one line per failure. No name is left out: strict mode
// breaks each one whose certificate is not valid.
func originCheck(ctx context.Context, env Env) []string {
	type job struct {
		o    Origin
		name string
	}
	var (
		mu  sync.Mutex
		bad []string
		wg  sync.WaitGroup
		sem = make(chan struct{}, 8)
	)
	for _, name := range env.Names {
		for _, o := range env.Origins {
			j := job{o, name}
			wg.Go(func() {
				sem <- struct{}{}
				defer func() { <-sem }()
				mu.Lock()
				enough := len(bad) >= maxOriginFailures
				mu.Unlock()
				if enough {
					return
				}
				if err := env.Net.OriginCert(ctx, j.o, j.name); err != nil {
					mu.Lock()
					bad = append(bad, j.name+" @ "+j.o.Host+": "+err.Error())
					mu.Unlock()
				}
			})
		}
	}
	wg.Wait()
	slices.Sort(bad)
	return bad
}

// wantCAA are the CAA records the zone should have: issue and issuewild for
// each allowed CA.
func wantCAA(issuers []string) []CAA {
	var out []CAA
	for _, ca := range issuers {
		out = append(out, CAA{Tag: "issue", Value: ca}, CAA{Tag: "issuewild", Value: ca})
	}
	return out
}

func caaKey(c CAA) string { return c.Tag + " " + strings.ToLower(c.Value) }

func (p *Cloudflare) scanCAA(ctx context.Context, env Env) (Item, error) {
	rs, err := p.records(ctx, "CAA", env.Zone)
	if err != nil {
		return Item{}, err
	}
	have := map[string]bool{}
	var cur []string
	for _, r := range rs {
		if r.Data != nil {
			have[caaKey(*r.Data)] = true
			cur = append(cur, r.Data.String())
		}
	}
	slices.Sort(cur)
	var add []string
	for _, w := range wantCAA(env.Issuers) {
		if !have[caaKey(w)] {
			add = append(add, w.String())
		}
	}
	it := Item{Current: strings.Join(cur, "\n"), Risk: RiskMedium}
	if len(add) == 0 {
		it.State = StateOK
		return it, nil
	}
	it.State, it.Proposed = StateProposal, strings.Join(add, "\n")
	return it, nil
}

// dmarcValue is the proposed DMARC policy. A zone that sends no mail (no MX
// and no SPF that allows a sender) rejects everything; a zone with mail
// starts with p=none so nothing legitimate is lost while reports come in.
func dmarcValue(sendsMail bool, report string) (string, string) {
	rua := ""
	if report != "" {
		rua = "; rua=mailto:" + report
	}
	if !sendsMail {
		return "v=DMARC1; p=reject; sp=reject; adkim=s; aspf=s" + rua, ReasonNoMail
	}
	return "v=DMARC1; p=none" + rua, ReasonMailInUse
}

// sendsMail looks at the whole zone: the policy on the zone also counts for
// every name below it.
func (p *Cloudflare) sendsMail(ctx context.Context) (bool, error) {
	mx, err := p.allRecords(ctx, "MX")
	if err != nil {
		return false, err
	}
	if len(mx) > 0 {
		return true, nil
	}
	txt, err := p.allRecords(ctx, "TXT")
	if err != nil {
		return false, err
	}
	for _, r := range txt {
		v := strings.ToLower(TXTValue(r.Content))
		if strings.HasPrefix(v, "v=spf1") && !strings.Contains(v, "v=spf1 -all") {
			return true, nil
		}
	}
	return false, nil
}

func (p *Cloudflare) scanDMARC(ctx context.Context, env Env) (Item, error) {
	rs, err := p.records(ctx, "TXT", "_dmarc."+env.Zone)
	if err != nil {
		return Item{}, err
	}
	it := Item{Risk: RiskLow}
	for _, r := range rs {
		v := TXTValue(r.Content)
		if strings.HasPrefix(strings.ToUpper(v), "V=DMARC1") {
			it.Current = v
		}
	}
	if it.Current != "" {
		it.State = StateOK
		if dmarcPolicy(it.Current) == "none" {
			it.State, it.Reason = StateInfo, ReasonDMARCNone
		}
		return it, nil
	}
	mail, err := p.sendsMail(ctx)
	if err != nil {
		return Item{}, err
	}
	it.State = StateProposal
	it.Proposed, it.Reason = dmarcValue(mail, env.DMARCReport)
	return it, nil
}

func dmarcPolicy(v string) string {
	for _, part := range strings.Split(v, ";") {
		k, val, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "p") {
			return strings.ToLower(strings.TrimSpace(val))
		}
	}
	return ""
}

func (p *Cloudflare) scanDNSSEC(ctx context.Context, env Env) (Item, error) {
	d, err := p.dnssec(ctx)
	if err != nil {
		return Item{}, err
	}
	it := Item{Current: d.Status, Risk: RiskHigh, Warn: true}
	switch d.Status {
	case "active":
		it.State = StateOK
		// An answer without DS, not a resolver that gave none.
		if ok, err := dsPublished(ctx, env, d.KeyTag); err == nil && !ok {
			it.State, it.Reason, it.Detail = StateInfo, ReasonDSMissing, nonEmpty(d.DS)
		}
	case "pending":
		it.State, it.Reason, it.Detail = StateInfo, ReasonDSMissing, nonEmpty(d.DS)
	default:
		it.State, it.Proposed = StateProposal, "active"
	}
	return it, nil
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

// dsPublished says whether the parent zone publishes a DS record for the
// zone (with this key tag when known).
func dsPublished(ctx context.Context, env Env, keyTag int) (bool, error) {
	r, err := env.Net.Lookup(ctx, env.Zone, TypeDS)
	if err != nil {
		return false, err
	}
	for _, a := range r.Answers {
		f := strings.Fields(a)
		if len(f) > 0 && (keyTag == 0 || f[0] == strconv.Itoa(keyTag)) {
			return true, nil
		}
	}
	return false, nil
}

func (p *Cloudflare) scanHSTS(ctx context.Context, _ Env) (Item, error) {
	var v struct {
		STS struct {
			Enabled bool `json:"enabled"`
			MaxAge  int  `json:"max_age"`
			Sub     bool `json:"include_subdomains"`
			Preload bool `json:"preload"`
		} `json:"strict_transport_security"`
	}
	if err := p.setting(ctx, "security_header", &v); err != nil {
		return Item{}, err
	}
	cur := "off"
	if v.STS.Enabled {
		cur = fmt.Sprintf("max-age=%d", v.STS.MaxAge)
		if v.STS.Sub {
			cur += "; includeSubDomains"
		}
		if v.STS.Preload {
			cur += "; preload"
		}
	}
	return Item{State: StateInfo, Current: cur, Risk: RiskHigh, Warn: true, Reason: ReasonNotTouched}, nil
}

func (p *Cloudflare) scanAlwaysHTTPS(ctx context.Context, _ Env) (Item, error) {
	var v string
	if err := p.setting(ctx, "always_use_https", &v); err != nil {
		return Item{}, err
	}
	return Item{State: StateInfo, Current: v, Risk: RiskMedium, Reason: ReasonNotTouched}, nil
}

// --- Apply, revert, verify --------------------------------------------------

type settingChange struct {
	Value string `json:"value"`
}

type recordsChange struct {
	IDs     []string `json:"ids"`
	Records []string `json:"records"`
}

type dnssecChange struct {
	Status string `json:"status"`
	DS     string `json:"ds,omitempty"`
	KeyTag int    `json:"key_tag,omitempty"`
}

// ErrNotApplicable means the item cannot be applied or reverted by this
// provider (an info item, or an unknown key).
var ErrNotApplicable = errors.New("dit onderdeel kan ClusterForge niet aanpassen")

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// Apply implements Provider.
func (p *Cloudflare) Apply(ctx context.Context, env Env, it Item) (json.RawMessage, json.RawMessage, error) {
	switch it.Key {
	case KeyMinTLS, KeySSLMode:
		name := map[string]string{KeyMinTLS: "min_tls_version", KeySSLMode: "ssl"}[it.Key]
		if err := p.setSetting(ctx, name, it.Proposed); err != nil {
			return nil, nil, err
		}
		return mustJSON(settingChange{it.Current}), mustJSON(settingChange{it.Proposed}), nil
	case KeyCAA:
		var ch recordsChange
		for _, line := range strings.Split(it.Proposed, "\n") {
			c, err := ParseCAA(line)
			if err != nil {
				return nil, nil, err
			}
			got, err := p.create(ctx, cfRecord{Type: "CAA", Name: env.Zone, Data: &c})
			if err != nil {
				// Leave nothing half done: take back what was created.
				for _, id := range ch.IDs {
					_ = p.remove(ctx, id)
				}
				return nil, nil, err
			}
			ch.IDs, ch.Records = append(ch.IDs, got.ID), append(ch.Records, c.String())
		}
		return mustJSON(recordsChange{}), mustJSON(ch), nil
	case KeyDMARC:
		got, err := p.create(ctx, cfRecord{Type: "TXT", Name: "_dmarc." + env.Zone, Content: `"` + it.Proposed + `"`})
		if err != nil {
			return nil, nil, err
		}
		return mustJSON(recordsChange{}), mustJSON(recordsChange{IDs: []string{got.ID}, Records: []string{it.Proposed}}), nil
	case KeyDNSSEC:
		var d dnssecState
		if err := p.C.Do(ctx, http.MethodPatch, p.zone("/dnssec"), map[string]any{"status": "active"}, &d); err != nil {
			return nil, nil, err
		}
		return mustJSON(dnssecChange{Status: it.Current}), mustJSON(dnssecChange(d)), nil
	}
	return nil, nil, ErrNotApplicable
}

// ErrDSStillPublished blocks turning DNSSEC off while the registrar still
// publishes the DS record: validating resolvers would then reject the whole
// zone. The DS record has to go first.
var ErrDSStillPublished = errors.New("de registrar publiceert nog een DS-record voor deze zone: haal het daar eerst weg en wacht tot de TTL verlopen is, anders is het domein onbereikbaar voor resolvers die DNSSEC controleren")

// Revert implements Provider.
func (p *Cloudflare) Revert(ctx context.Context, env Env, key string, before, after json.RawMessage) error {
	switch key {
	case KeyMinTLS, KeySSLMode:
		var b settingChange
		if err := json.Unmarshal(before, &b); err != nil || b.Value == "" {
			return ErrNotApplicable
		}
		name := map[string]string{KeyMinTLS: "min_tls_version", KeySSLMode: "ssl"}[key]
		return p.setSetting(ctx, name, b.Value)
	case KeyCAA, KeyDMARC:
		var a recordsChange
		if err := json.Unmarshal(after, &a); err != nil {
			return err
		}
		for _, id := range a.IDs {
			if err := p.remove(ctx, id); err != nil {
				return err
			}
		}
		return nil
	case KeyDNSSEC:
		var a dnssecChange
		_ = json.Unmarshal(after, &a)
		published, err := dsPublished(ctx, env, a.KeyTag)
		if err != nil {
			return fmt.Errorf("DS-record niet na te kijken via publieke DNS: %w", err)
		}
		if published {
			return ErrDSStillPublished
		}
		return p.C.Do(ctx, http.MethodPatch, p.zone("/dnssec"), map[string]any{"status": "disabled"}, nil)
	}
	return ErrNotApplicable
}

// Verify implements Provider.
func (p *Cloudflare) Verify(ctx context.Context, env Env, key string, after json.RawMessage) Verdict {
	switch key {
	case KeyMinTLS:
		return verifyMinTLS(ctx, env)
	case KeySSLMode:
		return verifySSL(ctx, env)
	case KeyCAA:
		var a recordsChange
		_ = json.Unmarshal(after, &a)
		return verifyCAA(ctx, env, a.Records)
	case KeyDMARC:
		var a recordsChange
		_ = json.Unmarshal(after, &a)
		return verifyDMARC(ctx, env, a.Records)
	case KeyDNSSEC:
		var a dnssecChange
		_ = json.Unmarshal(after, &a)
		return verifyDNSSEC(ctx, env, a)
	}
	return Verdict{OK: true}
}

// probeName is the name the TLS checks connect to: a published name, or the
// zone itself.
func probeName(env Env) string {
	if len(env.Names) > 0 {
		return env.Names[0]
	}
	return env.Zone
}

func verifyMinTLS(ctx context.Context, env Env) Verdict {
	name := probeName(env)
	if err := env.Net.Handshake(ctx, name, tls.VersionTLS12); err != nil {
		return Verdict{Detail: []string{name + ": TLS 1.2: " + err.Error()}}
	}
	if err := env.Net.Handshake(ctx, name, tls.VersionTLS11); err == nil {
		return Verdict{Detail: []string{name + ": TLS 1.1 wordt nog aanvaard"}}
	}
	return Verdict{OK: true, Detail: []string{name + ": TLS 1.1 geweigerd, TLS 1.2 werkt"}}
}

func verifySSL(ctx context.Context, env Env) Verdict {
	names := env.Names
	if len(names) > 10 {
		names = names[:10]
	}
	v := Verdict{OK: true}
	for _, n := range names {
		code, err := env.Net.Status(ctx, n)
		switch {
		case err != nil:
			v.OK = false
			v.Detail = append(v.Detail, n+": "+err.Error())
		case code == 525 || code == 526:
			// 525: handshake with the origin failed; 526: origin
			// certificate not valid. Both mean strict mode broke the site.
			v.OK = false
			v.Detail = append(v.Detail, fmt.Sprintf("%s: HTTP %d", n, code))
		default:
			v.Detail = append(v.Detail, fmt.Sprintf("%s: HTTP %d", n, code))
		}
	}
	return v
}

func verifyCAA(ctx context.Context, env Env, want []string) Verdict {
	r, err := env.Net.Lookup(ctx, env.Zone, TypeCAA)
	if err != nil {
		return Verdict{Detail: []string{err.Error()}}
	}
	have := map[string]bool{}
	for _, a := range r.Answers {
		if c, err := ParseCAA(a); err == nil {
			have[caaKey(c)] = true
		}
	}
	v := Verdict{OK: true}
	for _, w := range want {
		c, err := ParseCAA(w)
		if err != nil || !have[caaKey(c)] {
			v.OK = false
			v.Detail = append(v.Detail, "nog niet zichtbaar: "+w)
		}
	}
	return v
}

func verifyDMARC(ctx context.Context, env Env, want []string) Verdict {
	r, err := env.Net.Lookup(ctx, "_dmarc."+env.Zone, TypeTXT)
	if err != nil {
		return Verdict{Detail: []string{err.Error()}}
	}
	for _, a := range r.Answers {
		if slices.Contains(want, TXTValue(a)) {
			return Verdict{OK: true}
		}
	}
	return Verdict{Detail: []string{"nog niet zichtbaar: " + strings.Join(want, "")}}
}

func verifyDNSSEC(ctx context.Context, env Env, a dnssecChange) Verdict {
	ok, err := dsPublished(ctx, env, a.KeyTag)
	if err != nil {
		return Verdict{Detail: []string{err.Error()}}
	}
	if !ok {
		return Verdict{Detail: append([]string{"nog geen DS-record bij de registrar"}, nonEmpty(a.DS)...)}
	}
	r, err := env.Net.Lookup(ctx, env.Zone, TypeA)
	if err != nil {
		return Verdict{Detail: []string{err.Error()}}
	}
	if !r.AD {
		return Verdict{Detail: []string{"de publieke resolver valideert de zone nog niet (AD niet gezet)"}}
	}
	return Verdict{OK: true}
}
