// Package cloudflare is de plugin "Extern publiceren via Cloudflare" (Jonas
// 13/12). Sinds 13/12 laat de firewall WAN 80/443 naar NPM alleen nog toe
// vanaf de adressen van Cloudflare (alias Cloudflare_IPs). Een app gaat dus
// alleen online via een proxied naam (oranje wolk) in Cloudflare. Deze
// plugin:
//
//   - maakt of controleert bij elke publicatie het record in Cloudflare
//     (proxied), en kijkt elke 6 uur na of alle gepubliceerde namen nog
//     proxied staan;
//   - zet op elke node van het NPM-cluster de real_ip van nginx: alleen de
//     reeksen van Cloudflare zijn vertrouwd en het echte client-IP komt uit
//     CF-Connecting-IP. De reeksen haalt ClusterForge elke dag op. Daardoor
//     zien NPM, zijn logs, CrowdSec en de apps (X-Real-IP) het echte IP;
//   - zet de reeksen van Cloudflare in de whitelist van CrowdSec op de
//     NPM-nodes, zodat een ban nooit Cloudflare zelf (en dus iedereen) raakt.
//
// RustDesk, TURN en torrent lopen niet via Cloudflare en veranderen niet.
package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// Plugin is de sleutel in de catalogus.
const Plugin = "cloudflare"

// Fallback zijn de reeksen van Cloudflare (cloudflare.com/ips-v4 en
// ips-v6, stand december 2026). Ze gelden tot de eerste geslaagde ophaling.
var (
	FallbackV4 = []string{
		"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
		"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",
		"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
	}
	FallbackV6 = []string{
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
		"2a06:98c0::/29", "2c0f:f248::/32",
	}
)

// Ranges zijn de reeksen van Cloudflare.
type Ranges struct {
	V4 []string `json:"v4"`
	V6 []string `json:"v6"`
}

// All geeft v4 en v6 samen.
func (r Ranges) All() []string { return append(slices.Clone(r.V4), r.V6...) }

// CheckRanges keurt een lijst: elk een geldig net van de juiste familie,
// geen te brede reeks (die zou iedereen het client-IP laten kiezen) en een
// redelijk aantal. Een lijst die niet klopt, komt er nooit in.
func CheckRanges(r Ranges) (Ranges, error) {
	clean := func(list []string, v4 bool, minBits int) ([]string, error) {
		var out []string
		for _, s := range list {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			p, err := netip.ParsePrefix(s)
			if err != nil {
				return nil, fmt.Errorf("%q is geen net", s)
			}
			if p.Addr().Is4() != v4 {
				return nil, fmt.Errorf("%q hoort niet bij deze familie", s)
			}
			if p.Bits() < minBits {
				return nil, fmt.Errorf("%q is te breed", s)
			}
			p = p.Masked()
			if !p.Addr().IsGlobalUnicast() || p.Addr().IsPrivate() {
				return nil, fmt.Errorf("%q is geen publiek net", s)
			}
			if !slices.Contains(out, p.String()) {
				out = append(out, p.String())
			}
		}
		return out, nil
	}
	v4, err := clean(r.V4, true, 8)
	if err != nil {
		return Ranges{}, err
	}
	v6, err := clean(r.V6, false, 16)
	if err != nil {
		return Ranges{}, err
	}
	if len(v4) < 5 || len(v4) > 100 || len(v6) < 2 || len(v6) > 100 {
		return Ranges{}, fmt.Errorf("onverwacht aantal reeksen (%d IPv4, %d IPv6)", len(v4), len(v6))
	}
	return Ranges{V4: v4, V6: v6}, nil
}

// FetchRanges haalt de reeksen op bij de API van Cloudflare (dezelfde lijst
// als cloudflare.com/ips-v4 en ips-v6, zonder token).
func FetchRanges(ctx context.Context, hc *http.Client, base string) (Ranges, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/ips", nil)
	if err != nil {
		return Ranges{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return Ranges{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return Ranges{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var env struct {
		Success bool `json:"success"`
		Result  struct {
			V4 []string `json:"ipv4_cidrs"`
			V6 []string `json:"ipv6_cidrs"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return Ranges{}, fmt.Errorf("antwoord niet te lezen: %w", err)
	}
	if !env.Success {
		return Ranges{}, errors.New("success=false in het antwoord van Cloudflare")
	}
	return CheckRanges(Ranges{V4: env.Result.V4, V6: env.Result.V6})
}
