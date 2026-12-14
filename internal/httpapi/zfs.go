package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/zfstune"
)

// ZFS-instellingen van de Proxmox-hosts (plugin zfs, bugs 7/12 punt 2); de
// pagina is web/src/app/(app)/proxmox/zfs.

func (s *Server) GetZfsTuning(w http.ResponseWriter, r *http.Request) {
	if s.zfs == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	v, err := s.zfs.View(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) SetZfsHostTuning(w http.ResponseWriter, r *http.Request, nodeID uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.zfs == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	var in gen.SetZfsHostTuningJSONBody
	if !decode(w, r, &in) {
		return
	}
	pct := zfstune.Recommended
	if in.DnodeLimitPercent != nil {
		pct = *in.DnodeLimitPercent
	}
	h, err := s.zfs.Set(r.Context(), events.User(p.User.ID), &p.User.ID, nodeID, string(in.Mode), pct)
	var fe *zfstune.FieldError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "validation", fe.Msg)
	case errors.Is(err, zfstune.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case err != nil:
		s.internalError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, h)
	}
}

// zfsAttention: een arc_prune-alarm (rood) of een beheerde host waar de
// limiet niet toegepast raakt (oranje).
func (s *Server) zfsAttention(ctx context.Context) []gen.AttentionItem {
	if s.zfs == nil || (s.plugins != nil && !s.plugins.Enabled("zfs")) {
		return nil
	}
	var red, amber []string
	for _, n := range s.zfs.Notices(ctx) {
		if n.Level == "crit" {
			red = append(red, n.Text)
		} else {
			amber = append(amber, n.Text)
		}
	}
	help := ptr("De ARC van ZFS houdt metadata van bestanden (dnodes) bij tot een limiet: zfs_arc_dnode_limit_percent van de ARC. Met veel CT's en Docker-lagen is de standaard 10% te laag; dan draait arc_prune continu en eet het de CPU van de host op. Proxmox → Opslag → ZFS zet de limiet (aangeraden 30%) en houdt hem zo.")
	var out []gen.AttentionItem
	if len(red) > 0 {
		out = append(out, gen.AttentionItem{Id: "zfs-arc-prune", Tone: gen.AttentionItemToneRed, Count: len(red), Href: "/proxmox/zfs",
			Title: plural(len(red), "Proxmox-host waar arc_prune de CPU opeet", "Proxmox-hosts waar arc_prune de CPU opeet"), Detail: names(red), Help: help})
	}
	if len(amber) > 0 {
		out = append(out, gen.AttentionItem{Id: "zfs-pending", Tone: gen.AttentionItemToneAmber, Count: len(amber), Href: "/proxmox/zfs",
			Title: plural(len(amber), "ZFS-limiet niet toegepast", "ZFS-limieten niet toegepast"), Detail: names(amber), Help: help})
	}
	return out
}
