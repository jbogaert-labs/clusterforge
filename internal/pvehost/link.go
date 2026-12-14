package pvehost

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Bug 8/12 (punt 6): "Meestarten" meldde "jbogaertmedia2: geen
// Proxmox-gast die ClusterForge kent". Een node die van een bestaande
// machine overgenomen is, heeft geen koppeling met zijn gast (proxmox_id,
// pve_vmid). LinkNode zoekt die gast zelf op de Proxmox-hosts met een agent
// en een koppeling: eerst op naam (de naam in Proxmox is de hostname), dan
// op het vaste adres van een CT. Alleen bij precies één treffer.

// GuestMatch is een gast die bij een node past.
type GuestMatch struct {
	ConnectionID uuid.UUID
	Host         string
	Guest        protocol.PVEGuest
}

// MatchGuest kiest de gast van een node uit de gasten per host: één
// treffer op naam, anders één op adres. Sjablonen tellen niet mee.
func MatchGuest(hostname, address string, guests []GuestMatch) (GuestMatch, bool, string) {
	for _, match := range []func(g protocol.PVEGuest) bool{
		func(g protocol.PVEGuest) bool { return strings.EqualFold(g.Name, hostname) },
		func(g protocol.PVEGuest) bool {
			short, _, _ := strings.Cut(hostname, ".")
			return short != hostname && strings.EqualFold(g.Name, short)
		},
		func(g protocol.PVEGuest) bool { return address != "" && ctAddress(g) == address },
	} {
		var found []GuestMatch
		for _, x := range guests {
			if !x.Guest.Template && match(x.Guest) {
				found = append(found, x)
			}
		}
		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0], true, ""
		default:
			var names []string
			for _, f := range found {
				names = append(names, fmt.Sprintf("%s %d op %s", f.Guest.Name, f.Guest.VMID, f.Host))
			}
			return GuestMatch{}, false, "meer dan één gast past: " + strings.Join(names, ", ")
		}
	}
	return GuestMatch{}, false, "geen gast met die naam of dat adres op de Proxmox-hosts met een agent"
}

// LinkNode koppelt een node aan zijn gast als dat nog niet gebeurd is.
// linked is true als de node (nu) gekoppeld is; why zegt anders waarom niet.
func (s *Service) LinkNode(ctx context.Context, nodeID uuid.UUID) (linked bool, why string, err error) {
	var conn *uuid.UUID
	var vmid *int32
	var hostname, addr string
	if err := s.pool.QueryRow(ctx, `SELECT proxmox_id, pve_vmid, hostname, coalesce(host(primary_ip), '') FROM nodes WHERE id = $1`, nodeID).
		Scan(&conn, &vmid, &hostname, &addr); err != nil {
		return false, "", err
	}
	if conn != nil && vmid != nil {
		return true, "", nil
	}
	hosts, _, err := s.Hosts(ctx)
	if err != nil {
		return false, "", err
	}
	var guests []GuestMatch
	var skipped []string
	for _, h := range hosts {
		if h.ConnectionID == nil || h.NodeID == nodeID {
			continue
		}
		if r := h.Ready(); r != "" {
			skipped = append(skipped, r)
			continue
		}
		inv, err := s.Inventory(ctx, h.NodeID)
		if err != nil {
			skipped = append(skipped, h.Hostname+": "+err.Error())
			continue
		}
		for _, g := range inv.Guests {
			guests = append(guests, GuestMatch{ConnectionID: *h.ConnectionID, Host: h.PVENode, Guest: g})
		}
	}
	m, ok, why := MatchGuest(hostname, addr, guests)
	if !ok {
		if len(skipped) > 0 {
			why += " (niet nagekeken: " + strings.Join(skipped, "; ") + ")"
		}
		return false, why, nil
	}
	if _, err := s.pool.Exec(ctx, `UPDATE nodes SET proxmox_id = $1, pve_vmid = $2, updated_at = now()
		WHERE id = $3 AND (proxmox_id IS NULL OR pve_vmid IS NULL)`, m.ConnectionID, m.Guest.VMID, nodeID); err != nil {
		return false, "", err
	}
	if s.log != nil {
		s.log.Info("node aan zijn Proxmox-gast gekoppeld", "node", hostname, "vmid", m.Guest.VMID, "host", m.Host)
	}
	return true, "", nil
}
