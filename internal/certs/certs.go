// Package certs zet alle certificaten die ClusterForge kent in één lijst
// (module 18, certificaatbeheer): de servercertificaten die de agents op de
// nodes vinden, de certificaten in Nginx Proxy Manager en die van de
// Proxmox-koppelingen. Het leest alleen wat al bewaard is; er gaat niets
// naar de nodes.
package certs

import (
	"cmp"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/publish"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// De drempels, dezelfde als bij Gezondheid (risk): binnen een week is
// dringend, binnen dertig dagen is binnenkort.
const (
	Urgent = 7 * 24 * time.Hour
	Soon   = 30 * 24 * time.Hour
)

// Status van een certificaat.
const (
	StatusExpired = "expired"
	StatusUrgent  = "urgent"
	StatusSoon    = "soon"
	StatusOK      = "ok"
	StatusUnknown = "unknown"
)

// Bronnen.
const (
	SourceNode    = "node"
	SourceNPM     = "npm"
	SourceProxmox = "proxmox"
)

// Cluster is het cluster van een node.
type Cluster struct {
	ID          uuid.UUID
	Name, Slug  string
	Environment string
}

// Item is één certificaat op één plek.
type Item struct {
	Source string
	// Name is de eerste DNS-naam, anders het subject of de naam in NPM.
	Name     string
	DNSNames []string
	Issuer   string
	// Path is het bestand op de node; leeg bij NPM en Proxmox.
	Path string
	// Where is de node, de NPM-node of de Proxmox-koppeling.
	Where    string
	NodeID   *uuid.UUID
	Cluster  *Cluster
	NotAfter *time.Time
	Status   string
	// Days is hoeveel hele dagen het nog geldig is; negatief als het
	// verlopen is.
	Days int
	// SelfSigned: uitgever is het subject zelf.
	SelfSigned bool
	// LetsEncrypt: uitgegeven door Let's Encrypt (of in NPM via die
	// provider), dus normaal vernieuwt het zichzelf.
	LetsEncrypt bool
	// UsedBy zijn de proxy hosts die het NPM-certificaat gebruiken.
	UsedBy []string
	// SeenAt is wanneer ClusterForge het laatst las.
	SeenAt *time.Time
	// Link is de pagina in ClusterForge waar je het beheert.
	Link string
}

// Overview is de lijst met tellers per status.
type Overview struct {
	Items  []Item
	Counts map[string]int
}

// Sources leest de bewaarde gegevens; tests vullen ze zelf.
type Sources struct {
	Nodes   []store.ListCertNodesRow
	NPM     []publish.NPMCertUse
	NPMAt   time.Time
	Proxmox []store.ListRiskProxmoxRow
}

// Read leest alle bronnen. pub mag nil zijn.
func Read(ctx context.Context, q *store.Queries, pub *publish.Service) (Sources, error) {
	var src Sources
	var err error
	if src.Nodes, err = q.ListCertNodes(ctx); err != nil {
		return src, err
	}
	if src.Proxmox, err = q.ListRiskProxmox(ctx); err != nil {
		return src, err
	}
	if pub != nil {
		if src.NPM, src.NPMAt, err = pub.NPMCertificates(ctx); err != nil {
			return src, err
		}
	}
	return src, nil
}

// Build maakt de lijst: eerst wat het eerst verloopt, onbekend achteraan.
func Build(src Sources, now time.Time) Overview {
	var items []Item
	for _, n := range src.Nodes {
		var certs []protocol.Certificate
		_ = json.Unmarshal(n.Certificates, &certs)
		var cl *Cluster
		if n.ClusterID != nil {
			cl = &Cluster{ID: *n.ClusterID, Name: n.ClusterName, Slug: n.ClusterSlug, Environment: n.Environment}
		}
		seen := n.CollectedAt
		for _, c := range certs {
			name := c.Subject
			if len(c.DNSNames) > 0 {
				name = c.DNSNames[0]
			}
			na := c.NotAfter
			id := n.ID
			items = append(items, Item{
				Source: SourceNode, Name: cnOf(name), DNSNames: c.DNSNames, Issuer: c.Issuer, Path: c.Path,
				Where: n.Hostname, NodeID: &id, Cluster: cl, NotAfter: &na,
				SelfSigned:  c.Issuer != "" && c.Issuer == c.Subject,
				LetsEncrypt: isLetsEncrypt(c.Issuer),
				SeenAt:      &seen, Link: "/nodes/detail?id=" + n.ID.String(),
			})
		}
	}
	for _, c := range src.NPM {
		it := Item{
			Source: SourceNPM, Name: cmp.Or(firstOf(c.DomainNames), c.NiceName), DNSNames: c.DomainNames,
			Where: c.Node, UsedBy: c.Hosts, LetsEncrypt: c.Provider == "letsencrypt", Link: "/publicatie/npm",
		}
		if c.Provider == "letsencrypt" {
			it.Issuer = "Let's Encrypt"
		} else if c.Provider != "" {
			it.Issuer = "eigen certificaat (" + c.Provider + ")"
		}
		if t := c.Expires(); !t.IsZero() {
			it.NotAfter = &t
		}
		if !src.NPMAt.IsZero() {
			at := src.NPMAt
			it.SeenAt = &at
		}
		items = append(items, it)
	}
	for _, p := range src.Proxmox {
		it := Item{Source: SourceProxmox, Name: p.Name, Where: "Proxmox-koppeling " + p.Name, NotAfter: p.CertNotAfter, SeenAt: p.LastSyncAt, Link: "/proxmox/certificaten"}
		items = append(items, it)
	}
	ov := Overview{Counts: map[string]int{}}
	for i := range items {
		it := &items[i]
		it.Status = StatusUnknown
		if it.NotAfter != nil {
			left := it.NotAfter.Sub(now)
			it.Days = int(left / (24 * time.Hour))
			switch {
			case left <= 0:
				it.Status = StatusExpired
				if it.Days == 0 {
					it.Days = -1
				}
			case left < Urgent:
				it.Status = StatusUrgent
			case left < Soon:
				it.Status = StatusSoon
			default:
				it.Status = StatusOK
			}
		}
		ov.Counts[it.Status]++
	}
	slices.SortStableFunc(items, func(a, b Item) int {
		switch {
		case a.NotAfter == nil && b.NotAfter == nil:
			return cmp.Compare(a.Name, b.Name)
		case a.NotAfter == nil:
			return 1
		case b.NotAfter == nil:
			return -1
		}
		return cmp.Or(a.NotAfter.Compare(*b.NotAfter), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Where, b.Where))
	})
	ov.Items = items
	return ov
}

// cnOf haalt CN=… uit een subject als dat de vorm is; anders blijft het.
func cnOf(s string) string {
	for _, part := range strings.Split(s, ",") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "CN="); ok {
			return v
		}
	}
	return s
}

func firstOf(s []string) string {
	if len(s) > 0 {
		return s[0]
	}
	return ""
}

// leIntermediate zijn de tussencertificaten van Let's Encrypt (R10, R11,
// E5, E6 …); de agent geeft alleen de CN van de uitgever.
var leIntermediate = regexp.MustCompile(`^[RE][0-9]{1,2}$`)

func isLetsEncrypt(issuer string) bool {
	i := strings.ToLower(issuer)
	return strings.Contains(i, "let's encrypt") || strings.Contains(i, "letsencrypt") || leIntermediate.MatchString(issuer)
}
