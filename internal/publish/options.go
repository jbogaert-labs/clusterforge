package publish

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
)

// NPM options per publication. ClusterForge writes them as server-level
// directives in a marked block of its own in Advanced, next to the user's
// own lines. A directive the user already set by hand stays theirs: the
// block leaves it out, and the overview shows it as set by hand. A change
// goes through the usual plan (with the diff of Advanced), the copy of NPM,
// nginx -t and the revert when a check fails, and the sync to the other NPM
// nodes.

const (
	optionsBegin = "# clusterforge-options begin (managed by ClusterForge)"
	optionsEnd   = "# clusterforge-options end"
	optionsJSON  = "# cf-options "
	// ActOptions sets the options of one host, a list, or every host.
	ActOptions = "options"
)

// HostOptions are the options of one publication. Empty means "as NPM does
// by default".
type HostOptions struct {
	// Gzip compresses text answers (HTML, CSS, JavaScript, JSON, SVG).
	Gzip bool `json:"gzip,omitempty"`
	// MaxBody is client_max_body_size: "0" (no limit) or a size like 50m.
	MaxBody string `json:"max_body,omitempty"`
	// Timeouts in seconds; 0 keeps the NPM default.
	ConnectTimeout int `json:"connect_timeout,omitempty"`
	ReadTimeout    int `json:"read_timeout,omitempty"`
	SendTimeout    int `json:"send_timeout,omitempty"`
	// AllowOnly: only these networks (CIDR) reach the host; the rest gets
	// 403. Behind Cloudflare this is the real visitor address.
	AllowOnly []string `json:"allow_only,omitempty"`
	// SecurityHeaders adds nosniff and a referrer policy.
	SecurityHeaders bool `json:"security_headers,omitempty"`
	// FrameAncestors: who may show the host in a frame, as in CSP
	// ('self', 'none', or origins).
	FrameAncestors string `json:"frame_ancestors,omitempty"`
	// Permissions is a Permissions-Policy, such as camera=(), microphone=().
	Permissions string `json:"permissions,omitempty"`
}

// OptionPreset is a named starting point in the screen.
type OptionPreset struct {
	Key     string      `json:"key"`
	Options HostOptions `json:"options"`
}

// OptionPresets: what most publications need.
var OptionPresets = []OptionPreset{
	{Key: "default", Options: HostOptions{Gzip: true, SecurityHeaders: true}},
	{Key: "uploads", Options: HostOptions{Gzip: true, SecurityHeaders: true, MaxBody: "0", ReadTimeout: 600, SendTimeout: 600}},
	{Key: "media", Options: HostOptions{SecurityHeaders: true, MaxBody: "0", ReadTimeout: 3600, SendTimeout: 3600}},
	{Key: "internal", Options: HostOptions{Gzip: true, SecurityHeaders: true, AllowOnly: []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"}}},
	{Key: "fail_fast", Options: HostOptions{Gzip: true, ConnectTimeout: 2}},
}

var (
	sizeRe   = regexp.MustCompile(`^(0|[1-9][0-9]{0,5}[kKmMgG]?)$`)
	originRe = regexp.MustCompile(`^('self'|'none'|https?://[a-z0-9.*-]+(:[0-9]{1,5})?)$`)
	permRe   = regexp.MustCompile(`^[a-z-]+=\((self|\*|"[^"\s]+"|\s)*\)$`)
)

// Validate refuses values that would break nginx or let a visitor in that
// should not get in.
func (o *HostOptions) Validate() error {
	o.MaxBody = strings.TrimSpace(o.MaxBody)
	if o.MaxBody != "" && !sizeRe.MatchString(o.MaxBody) {
		return invalid("grootte %q: gebruik 0 (geen grens) of een getal met k, m of g, zoals 50m", o.MaxBody)
	}
	for _, t := range []int{o.ConnectTimeout, o.ReadTimeout, o.SendTimeout} {
		if t < 0 || t > 86400 {
			return invalid("een time-out ligt tussen 1 en 86400 seconden (0 = standaard van NPM)")
		}
	}
	if o.ConnectTimeout > 75 {
		return invalid("proxy_connect_timeout kan hoogstens 75 seconden zijn")
	}
	var nets []string
	for _, n := range o.AllowOnly {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		_, ipn, err := net.ParseCIDR(n)
		if err != nil {
			ip := net.ParseIP(n)
			if ip == nil {
				return invalid("%q is geen netwerk (CIDR) of adres", n)
			}
			n = ip.String()
		} else {
			if ones, _ := ipn.Mask.Size(); ones == 0 {
				return invalid("%s laat iedereen toe; laat de lijst dan leeg", n)
			}
			n = ipn.String()
		}
		if !slices.Contains(nets, n) {
			nets = append(nets, n)
		}
	}
	o.AllowOnly = nets
	o.FrameAncestors = strings.Join(strings.Fields(o.FrameAncestors), " ")
	for _, f := range strings.Fields(o.FrameAncestors) {
		if !originRe.MatchString(f) {
			return invalid("frame-ancestors %q: gebruik 'self', 'none' of een adres zoals https://example.com", f)
		}
	}
	o.Permissions = strings.TrimSpace(o.Permissions)
	if o.Permissions != "" {
		for _, p := range strings.Split(o.Permissions, ",") {
			if !permRe.MatchString(strings.TrimSpace(p)) {
				return invalid("Permissions-Policy %q: gebruik zoals camera=(), microphone=(self)", strings.TrimSpace(p))
			}
		}
	}
	return nil
}

// Empty is true when no option is set.
func (o HostOptions) Empty() bool {
	return !o.Gzip && o.MaxBody == "" && o.ConnectTimeout == 0 && o.ReadTimeout == 0 && o.SendTimeout == 0 &&
		len(o.AllowOnly) == 0 && !o.SecurityHeaders && o.FrameAncestors == "" && o.Permissions == ""
}

// directive is one line of the block with the name nginx knows it by.
type directive struct{ name, line string }

func (o HostOptions) directives() []directive {
	var d []directive
	if o.Gzip {
		d = append(d, directive{"gzip", "gzip on;"},
			directive{"gzip_vary", "gzip_vary on;"},
			directive{"gzip_proxied", "gzip_proxied any;"},
			directive{"gzip_types", "gzip_types text/plain text/css text/xml application/json application/javascript application/xml application/rss+xml image/svg+xml;"})
	}
	if o.MaxBody != "" {
		d = append(d, directive{"client_max_body_size", "client_max_body_size " + o.MaxBody + ";"})
	}
	if o.ConnectTimeout > 0 {
		d = append(d, directive{"proxy_connect_timeout", fmt.Sprintf("proxy_connect_timeout %ds;", o.ConnectTimeout)})
	}
	if o.ReadTimeout > 0 {
		d = append(d, directive{"proxy_read_timeout", fmt.Sprintf("proxy_read_timeout %ds;", o.ReadTimeout)})
	}
	if o.SendTimeout > 0 {
		d = append(d, directive{"proxy_send_timeout", fmt.Sprintf("proxy_send_timeout %ds;", o.SendTimeout)},
			directive{"send_timeout", fmt.Sprintf("send_timeout %ds;", o.SendTimeout)})
	}
	if len(o.AllowOnly) > 0 {
		for _, n := range o.AllowOnly {
			d = append(d, directive{"allow", "allow " + n + ";"})
		}
		d = append(d, directive{"deny", "deny all;"})
	}
	if o.SecurityHeaders {
		d = append(d, directive{"header X-Content-Type-Options", `more_set_headers "X-Content-Type-Options: nosniff";`},
			directive{"header Referrer-Policy", `more_set_headers "Referrer-Policy: strict-origin-when-cross-origin";`})
	}
	if o.FrameAncestors != "" {
		d = append(d, directive{"header Content-Security-Policy", `more_set_headers "Content-Security-Policy: frame-ancestors ` + o.FrameAncestors + `";`})
	}
	if o.Permissions != "" {
		d = append(d, directive{"header Permissions-Policy", `more_set_headers "Permissions-Policy: ` + o.Permissions + `";`})
	}
	return d
}

// optionsBlock is the block for these options, without the directives the
// user set by hand. Empty when nothing is left.
func optionsBlock(o HostOptions, manual map[string]string) string {
	var lines []string
	for _, d := range o.directives() {
		if _, ok := manual[d.name]; ok {
			continue
		}
		// allow/deny by hand: leave access control to the user entirely.
		if _, ok := manual["allow"]; ok && (d.name == "allow" || d.name == "deny") {
			continue
		}
		lines = append(lines, d.line)
	}
	if len(lines) == 0 {
		return ""
	}
	b, _ := json.Marshal(o)
	return optionsBegin + "\n" + optionsJSON + string(b) + "\n" + strings.Join(lines, "\n") + "\n" + optionsEnd
}

// optionsOf reads the block of a host: the options and the block itself.
func optionsOf(adv string) (HostOptions, string) {
	i := strings.Index(adv, optionsBegin)
	if i < 0 {
		return HostOptions{}, ""
	}
	j := strings.Index(adv[i:], optionsEnd)
	if j < 0 {
		return HostOptions{}, ""
	}
	block := adv[i : i+j+len(optionsEnd)]
	var o HostOptions
	for _, l := range strings.Split(block, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(l), optionsJSON); ok {
			_ = json.Unmarshal([]byte(rest), &o)
		}
	}
	return o, block
}

// withoutOptions removes the block.
func withoutOptions(adv string) string {
	_, block := optionsOf(adv)
	if block == "" {
		return adv
	}
	i := strings.Index(adv, block)
	return joinLines(strings.TrimRight(adv[:i], "\n"), strings.TrimLeft(adv[i+len(block):], "\n"))
}

// managedNames are the directives the options can set.
var managedNames = func() []string {
	all := HostOptions{Gzip: true, MaxBody: "1m", ConnectTimeout: 1, ReadTimeout: 1, SendTimeout: 1, AllowOnly: []string{"10.0.0.0/8"},
		SecurityHeaders: true, FrameAncestors: "'self'", Permissions: "camera=()"}
	var out []string
	for _, d := range all.directives() {
		if !slices.Contains(out, d.name) {
			out = append(out, d.name)
		}
	}
	return out
}()

var (
	directiveLine = regexp.MustCompile(`^\s*([a-z_]+)\s+([^;{}]*);`)
	addHeaderArgs = regexp.MustCompile(`^"?([A-Za-z-]+)"?\s+(.*)$`)
	moreSetArgs   = regexp.MustCompile(`^(?:-[st]\s+\S+\s+)*["']([A-Za-z-]+)\s*:\s*([^"']*)["']`)
)

// manualOptions are the managed directives that the user's own lines set at
// server level (outside any block of ClusterForge and outside a location),
// with their value as written. Headers count whether they were set with
// add_header or more_set_headers. The block sets headers with
// more_set_headers (headers-more, part of the NPM image): unlike add_header
// it is not dropped in a location that has add_header lines of its own,
// such as NPM's location / when HSTS is on.
func manualOptions(adv string) map[string]string {
	own := withoutOptions(ownAdvanced(adv))
	out := map[string]string{}
	depth := 0
	for _, l := range strings.Split(own, "\n") {
		code := stripComment(l)
		if depth == 0 {
			if m := directiveLine.FindStringSubmatch(code); m != nil {
				name, val := m[1], strings.TrimSpace(m[2])
				switch name {
				case "add_header":
					if h := addHeaderArgs.FindStringSubmatch(val); h != nil {
						name, val = "header "+canonicalHeader(h[1]), h[2]
					}
				case "more_set_headers":
					if h := moreSetArgs.FindStringSubmatch(val); h != nil {
						name, val = "header "+canonicalHeader(h[1]), h[2]
					}
				}
				if slices.Contains(managedNames, name) {
					out[name] = val
				}
			}
		}
		depth += strings.Count(code, "{") - strings.Count(code, "}")
		if depth < 0 {
			depth = 0
		}
	}
	return out
}

func canonicalHeader(h string) string {
	for _, n := range managedNames {
		if rest, ok := strings.CutPrefix(n, "header "); ok && strings.EqualFold(rest, h) {
			return rest
		}
	}
	return h
}

// withOptions puts the block for o in adv, after the user's own lines; an
// empty o removes it.
func withOptions(adv string, o HostOptions) string {
	base := withoutOptions(adv)
	block := ""
	if !o.Empty() {
		block = optionsBlock(o, manualOptions(base))
	}
	if block == "" {
		return base
	}
	return joinLines(strings.TrimRight(base, "\n"), block)
}

// keepOptions keeps the options block on every host in a plan whose
// Advanced changes for another reason (and on a later Advanced, such as
// the one that follows Authentik).
func keepOptions(byID map[int]NPMHost, p *Plan) {
	for i := range p.Hosts {
		ph := &p.Hosts[i]
		h, ok := byID[ph.HostID]
		if !ok {
			continue
		}
		o, block := optionsOf(h.AdvancedConfig)
		if block == "" {
			continue
		}
		if ph.Advanced != "" {
			ph.Advanced = withOptions(ph.Advanced, o)
		}
		adv, ok := ph.Body["advanced_config"].(string)
		if !ok {
			continue
		}
		// Rebuilt, so a directive the user now sets by hand leaves the block.
		if want := withOptions(adv, o); want != adv {
			ph.Body["advanced_config"] = want
		}
	}
}

// planOptions sets the options on the chosen hosts.
func (s *Service) planOptions(npm *NPMRead, a Action, p *Plan) error {
	if a.Options == nil {
		return invalid("geen opties meegegeven")
	}
	o := *a.Options
	if err := o.Validate(); err != nil {
		return err
	}
	ids := a.Hosts
	if a.HostID != 0 {
		ids = append(slices.Clone(ids), a.HostID)
	}
	p.Title = "NPM-opties instellen"
	same := 0
	for _, h := range npm.Hosts {
		if len(h.DomainNames) == 0 || (len(ids) > 0 && !slices.Contains(ids, h.ID)) {
			continue
		}
		want := withOptions(h.AdvancedConfig, o)
		if want == h.AdvancedConfig {
			same++
			continue
		}
		name := strings.ToLower(h.DomainNames[0])
		p.Hosts = append(p.Hosts, PlannedHost{HostID: h.ID, Domain: name, Scheme: schemeOf(h),
			Body: map[string]any{"advanced_config": want}, Old: map[string]any{"advanced_config": h.AdvancedConfig}})
		if o.Empty() {
			p.Lines = append(p.Lines, fmt.Sprintf("%s: opties van ClusterForge weghalen", name))
		} else {
			p.Lines = append(p.Lines, fmt.Sprintf("%s: NPM-opties %s", name, o.Summary()))
		}
		for k, v := range manualOptions(h.AdvancedConfig) {
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s: %s staat met de hand in Advanced (%s) en blijft zo; ClusterForge zet het niet", name, k, v))
		}
	}
	if len(p.Hosts) == 0 {
		return invalid("geen host om aan te passen: de gekozen hosts hebben deze opties al")
	}
	if same > 0 {
		p.Lines = append(p.Lines, fmt.Sprintf("%d hosts blijven zoals ze zijn", same))
	}
	if len(p.Hosts) > 1 {
		p.Lines = append(p.Lines, fmt.Sprintf("Host voor host, elk met een eigen kopie en controle; mislukt er een, dan gaat alleen die terug en gaan de andere door (%d hosts)", len(p.Hosts)))
	}
	return nil
}

// Summary is the options in one line for a plan.
func (o HostOptions) Summary() string {
	var parts []string
	if o.Gzip {
		parts = append(parts, "gzip")
	}
	if o.MaxBody != "" {
		parts = append(parts, fmt.Sprintf("uploads tot %s", o.MaxBody))
	}
	if o.ConnectTimeout > 0 {
		parts = append(parts, fmt.Sprintf("verbinden %d s", o.ConnectTimeout))
	}
	if o.ReadTimeout > 0 {
		parts = append(parts, fmt.Sprintf("lezen %d s", o.ReadTimeout))
	}
	if o.SendTimeout > 0 {
		parts = append(parts, fmt.Sprintf("sturen %d s", o.SendTimeout))
	}
	if len(o.AllowOnly) > 0 {
		parts = append(parts, fmt.Sprintf("alleen %s", strings.Join(o.AllowOnly, ", ")))
	}
	if o.SecurityHeaders {
		parts = append(parts, "beveiligingsheaders")
	}
	if o.FrameAncestors != "" {
		parts = append(parts, fmt.Sprintf("frame-ancestors %s", o.FrameAncestors))
	}
	if o.Permissions != "" {
		parts = append(parts, "Permissions-Policy")
	}
	return strings.Join(parts, ", ")
}

// newHostOptions are the options of a new publication: gzip, and for the
// host that serves the CSS theme a 2-second connect timeout, so a page
// does not hang on its stylesheet when that app is down.
func (s *Service) newHostOptions(ctx context.Context, domain string) HostOptions {
	o := HostOptions{Gzip: true}
	if t, err := s.Theme(ctx); err == nil && t.CSSDefault != "" && strings.EqualFold(hostOf(t.CSSDefault), domain) {
		o.ConnectTimeout = 2
	}
	return o
}

// hostOf is the host name of an address like https://css.example.com/a.css.
func hostOf(u string) string {
	u = strings.TrimSpace(u)
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
	}
	if i := strings.IndexAny(u, "/:?#"); i >= 0 {
		u = u[:i]
	}
	return strings.ToLower(u)
}

// joinLines puts two parts on separate lines, skipping an empty one.
func joinLines(a, b string) string {
	switch {
	case strings.TrimSpace(a) == "":
		return b
	case b == "":
		return a
	}
	return a + "\n" + b
}
