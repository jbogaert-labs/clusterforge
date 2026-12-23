package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// DefaultAPI is de API van Cloudflare.
const DefaultAPI = "https://api.cloudflare.com/client/v4"

// Client praat met de API van Cloudflare met een API-token (Zone: DNS:
// Edit en Zone: Zone: Read op de zone).
type Client struct {
	Base  string
	Token string
	HTTP  *http.Client
}

// Record is een DNS-record in Cloudflare.
type Record struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
	TTL     int    `json:"ttl,omitempty"`
	Comment string `json:"comment,omitempty"`
}

// APIError is een fout van Cloudflare.
type APIError struct {
	Status int
	Msg    string
}

func (e *APIError) Error() string {
	switch e.Status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return "Cloudflare weigert het token (" + e.Msg + "); het token heeft Zone: DNS: Edit en Zone: Zone: Read nodig op de zone"
	}
	return fmt.Sprintf("Cloudflare HTTP %d: %s", e.Status, e.Msg)
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Base, "/")+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var env struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
	}
	_ = json.Unmarshal(raw, &env)
	if resp.StatusCode/100 != 2 || !env.Success {
		var msgs []string
		for _, e := range env.Errors {
			msgs = append(msgs, fmt.Sprintf("%d %s", e.Code, e.Message))
		}
		if len(msgs) == 0 {
			msgs = append(msgs, http.StatusText(resp.StatusCode))
		}
		return &APIError{Status: resp.StatusCode, Msg: strings.Join(msgs, "; ")}
	}
	if out != nil {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return fmt.Errorf("antwoord van Cloudflare niet te lezen: %w", err)
		}
	}
	return nil
}

// Do calls the Cloudflare API with an arbitrary method and path; other
// packages (the zone optimisation plugin) use it for endpoints this client
// has no helper for.
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	return c.do(ctx, method, path, in, out)
}

// MinTLS leest de minimale TLS-versie van de zone ("1.0" .. "1.3").
func (c *Client) MinTLS(ctx context.Context, zoneID string) (string, error) {
	var out struct {
		Value string `json:"value"`
	}
	err := c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/settings/min_tls_version", nil, &out)
	return out.Value, err
}

// SetMinTLS zet de minimale TLS-versie van de zone; het token heeft daarvoor
// Zone: Zone Settings: Edit nodig.
func (c *Client) SetMinTLS(ctx context.Context, zoneID, v string) error {
	return c.do(ctx, http.MethodPatch, "/zones/"+url.PathEscape(zoneID)+"/settings/min_tls_version", map[string]any{"value": v}, nil)
}

// ZoneID zoekt de zone op naam.
func (c *Client) ZoneID(ctx context.Context, zone string) (string, error) {
	var zs []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := c.do(ctx, http.MethodGet, "/zones?name="+url.QueryEscape(zone), nil, &zs); err != nil {
		return "", err
	}
	for _, z := range zs {
		if strings.EqualFold(z.Name, zone) {
			return z.ID, nil
		}
	}
	return "", fmt.Errorf("de zone %s staat niet in Cloudflare (of het token mag haar niet zien)", zone)
}

// Records geeft de records met precies deze naam.
func (c *Client) Records(ctx context.Context, zoneID, name string) ([]Record, error) {
	var rs []Record
	err := c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/dns_records?per_page=100&name="+url.QueryEscape(name), nil, &rs)
	return rs, err
}

// Create maakt een record.
func (c *Client) Create(ctx context.Context, zoneID string, r Record) (Record, error) {
	var out Record
	err := c.do(ctx, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/dns_records", r, &out)
	return out, err
}

// SetProxied zet de oranje wolk van een record aan.
func (c *Client) SetProxied(ctx context.Context, zoneID, id string) (Record, error) {
	var out Record
	err := c.do(ctx, http.MethodPatch, "/zones/"+url.PathEscape(zoneID)+"/dns_records/"+url.PathEscape(id), map[string]any{"proxied": true}, &out)
	return out, err
}

// Decision is wat er met een naam moet gebeuren.
type Decision struct {
	// Op: ok (staat proxied, ook via een proxied wildcard), proxy (bestaat
	// maar zonder oranje wolk), create (bestaat niet) of conflict (zelf
	// doen, zoals een TXT-record waar geen CNAME naast mag).
	Op     string
	Proxy  []Record
	Create *Record
	Why    string
}

func addrRecord(r Record) bool {
	switch strings.ToUpper(r.Type) {
	case "A", "AAAA", "CNAME":
		return true
	}
	return false
}

// NewRecord is het record dat ClusterForge voor name maakt: naar target
// (een IPv4/IPv6-adres geeft A/AAAA, een naam een CNAME; leeg = de zone).
func NewRecord(name, zone, target string) Record {
	r := Record{Name: name, Proxied: true, TTL: 1, Comment: "ClusterForge publicatie"}
	target = strings.TrimSuffix(strings.TrimSpace(target), ".")
	if target == "" {
		target = zone
	}
	if a, err := netip.ParseAddr(target); err == nil {
		r.Type, r.Content = "A", a.String()
		if a.Is6() {
			r.Type = "AAAA"
		}
		return r
	}
	r.Type, r.Content = "CNAME", target
	return r
}

// Decide is puur: wat er moet gebeuren met name, gegeven de records met die
// naam (exact) en die van de wildcard erboven.
func Decide(name, zone, target string, exact, wildcard []Record) Decision {
	var addr, off []Record
	for _, r := range exact {
		if addrRecord(r) {
			addr = append(addr, r)
			if !r.Proxied {
				off = append(off, r)
			}
		}
	}
	if len(addr) > 0 {
		if len(off) == 0 {
			return Decision{Op: "ok", Why: fmt.Sprintf("%s %s staat proxied", addr[0].Type, addr[0].Content)}
		}
		return Decision{Op: "proxy", Proxy: off, Why: fmt.Sprintf("%s %s staat zonder oranje wolk (DNS only)", off[0].Type, off[0].Content)}
	}
	nr := NewRecord(name, zone, target)
	if len(exact) > 0 && nr.Type == "CNAME" {
		return Decision{Op: "conflict", Why: fmt.Sprintf("%s heeft al een %s-record; een CNAME mag daar niet naast. Zet in Cloudflare zelf een proxied A-record, of kies bij Doel van nieuwe records een IP-adres", name, exact[0].Type)}
	}
	var wild []Record
	for _, r := range wildcard {
		if addrRecord(r) {
			wild = append(wild, r)
		}
	}
	if len(wild) > 0 && !containsUnproxied(wild) {
		return Decision{Op: "ok", Why: "valt onder de proxied wildcard " + wild[0].Name}
	}
	why := "bestaat niet in Cloudflare"
	if len(wild) > 0 {
		why = "valt alleen onder de wildcard " + wild[0].Name + ", die niet proxied staat"
	}
	return Decision{Op: "create", Create: &nr, Why: why}
}

func containsUnproxied(rs []Record) bool {
	for _, r := range rs {
		if !r.Proxied {
			return true
		}
	}
	return false
}

// Under zegt of name onder zone valt (de zone zelf telt ook).
func Under(name, zone string) bool {
	name, zone = strings.ToLower(strings.TrimSuffix(name, ".")), strings.ToLower(strings.TrimSuffix(zone, "."))
	return zone != "" && (name == zone || strings.HasSuffix(name, "."+zone))
}

// WildcardOf is de wildcard die name zou dekken (*.b.zone voor a.b.zone).
func WildcardOf(name string) string {
	_, parent, ok := strings.Cut(name, ".")
	if !ok {
		return ""
	}
	return "*." + parent
}
