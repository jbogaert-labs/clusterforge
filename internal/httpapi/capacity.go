package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/Jonasz1996/clusterforge/internal/capacity"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// Capaciteitsplanning (backlog 4): per schijf de groei en wanneer hij vol
// zit, en de drempel in weken.

func (s *Server) GetCapacity(w http.ResponseWriter, r *http.Request) {
	items, weeks, err := s.capacity.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if items == nil {
		items = []capacity.Item{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"weeks": weeks, "window_days": capacity.Window, "items": items})
}

func (s *Server) SetCapacitySettings(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	var in struct {
		Weeks int `json:"weeks"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.capacity.SetWeeks(r.Context(), in.Weeks); errors.Is(err, capacity.ErrWeeks) {
		writeError(w, http.StatusBadRequest, "invalid", err.Error())
		return
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.GetCapacity(w, r)
}

// capacityAttention: schijven die binnen de drempel vol zitten; rood als
// het binnen een week is.
func (s *Server) capacityAttention(ctx context.Context) []gen.AttentionItem {
	if s.capacity == nil {
		return nil
	}
	items, weeks, err := s.capacity.List(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "capaciteit lezen", "err", err)
		return nil
	}
	var soon, week, mem, cpu []string
	memRed, cpuRed := false, false
	for _, it := range items {
		if !it.Soon || it.DaysLeft == nil {
			continue
		}
		line := it.Label + " (" + capacity.DaysText(*it.DaysLeft) + ")"
		if it.Kind == capacity.KindMemory {
			mem = append(mem, line)
			memRed = memRed || *it.DaysLeft <= 7
			continue
		}
		if it.Kind == capacity.KindCPU {
			if it.VCPUs != nil && it.Cores != nil && *it.Cores > 0 {
				line = it.Label + " (" + capacity.DaysText(*it.DaysLeft) + ", " + strconv.Itoa(*it.VCPUs) + " vCPU op " + strconv.Itoa(*it.Cores) + " cores)"
			}
			cpu = append(cpu, line)
			cpuRed = cpuRed || *it.DaysLeft <= 7
			continue
		}
		if *it.DaysLeft <= 7 {
			week = append(week, line)
		} else {
			soon = append(soon, line)
		}
	}
	var out []gen.AttentionItem
	help := ptr("Volgens de trend van de laatste weken zit deze schijf vol binnen de drempel van Capaciteit. Maak ruimte vrij of vergroot de schijf op tijd; de drempel stel je in op die pagina.")
	if len(week) > 0 {
		out = append(out, gen.AttentionItem{Id: "capacity-week", Tone: gen.AttentionItemToneRed, Count: len(week), Href: "/onderhoud/capaciteit",
			Title: plural(len(week), "schijf zit", "schijven zitten") + " binnen een week vol", Detail: names(week), Help: help})
	}
	if len(soon) > 0 {
		out = append(out, gen.AttentionItem{Id: "capacity", Tone: gen.AttentionItemToneAmber, Count: len(soon), Href: "/onderhoud/capaciteit",
			Title: plural(len(soon), "schijf zit", "schijven zitten") + " binnen " + plural(weeks, "week", "weken") + " vol", Detail: names(soon), Help: help})
	}
	if len(mem) > 0 {
		tone := gen.AttentionItemToneAmber
		if memRed {
			tone = gen.AttentionItemToneRed
		}
		out = append(out, gen.AttentionItem{Id: "capacity-memory", Tone: tone, Count: len(mem), Href: "/onderhoud/capaciteit",
			Title:  plural(len(mem), "Proxmox-host loopt", "Proxmox-hosts lopen") + " vol in geheugen",
			Detail: names(mem),
			Help: ptr("Volgens de piek van elke dag zit het geheugen van deze host binnen de drempel op 90 %. Verhuis een VM of container naar een andere host, " +
				"verklein het geheugen van gasten die het niet gebruiken, of beperk de ZFS-cache (zfs_arc_max).")})
	}
	if len(cpu) > 0 {
		tone := gen.AttentionItemToneAmber
		if cpuRed {
			tone = gen.AttentionItemToneRed
		}
		out = append(out, gen.AttentionItem{Id: "capacity-cpu", Tone: tone, Count: len(cpu), Href: "/onderhoud/capaciteit#cpu",
			Title:  plural(len(cpu), "Proxmox-host loopt", "Proxmox-hosts lopen") + " vol in CPU",
			Detail: names(cpu),
			Help: ptr("Volgens de piekbelasting van elke dag (gemiddeld over een kwartier) zit de CPU van deze host binnen de drempel op 90 %. " +
				"Verhuis een drukke VM of container naar een andere host, of geef gasten die het niet nodig hebben minder vCPU's.")})
	}
	return out
}
