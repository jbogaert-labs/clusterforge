package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
)

// Testronde 30/11, punt 15: SSD-slijtage per node met trend. Buiten de
// OpenAPI-spec, zoals /auto-brakes; de pagina is
// web/src/app/(app)/proxmox/slijtage.

type wearPoint struct {
	Day  string `json:"day"`
	Used int    `json:"used"`
}

type wearDisk struct {
	NodeID   uuid.UUID   `json:"node_id"`
	Hostname string      `json:"hostname"`
	Devpath  string      `json:"devpath"`
	Model    string      `json:"model,omitempty"`
	Serial   string      `json:"serial,omitempty"`
	Type     string      `json:"type,omitempty"`
	Size     int64       `json:"size"`
	Health   string      `json:"health,omitempty"`
	Healthy  bool        `json:"healthy"`
	Used     *int        `json:"used,omitempty"`
	ReadAt   time.Time   `json:"read_at"`
	History  []wearPoint `json:"history"`
	PerMonth *float64    `json:"per_month,omitempty"`
	DaysLeft *int        `json:"days_left,omitempty"`
}

func (s *Server) readDiskWear(ctx context.Context, history bool) ([]wearDisk, error) {
	rows, err := s.q.ListDiskWear(ctx)
	if err != nil {
		return nil, err
	}
	type k struct {
		n uuid.UUID
		d string
	}
	hist := map[k][]wearPoint{}
	if history {
		hs, err := s.q.ListDiskWearHistory(ctx, pgtype.Date{Time: time.Now().AddDate(0, -6, 0), Valid: true})
		if err != nil {
			return nil, err
		}
		for _, h := range hs {
			hist[k{h.NodeID, h.DiskKey}] = append(hist[k{h.NodeID, h.DiskKey}], wearPoint{Day: h.Day.Time.Format("2006-01-02"), Used: int(h.UsedPct)})
		}
	}
	out := make([]wearDisk, 0, len(rows))
	for _, r := range rows {
		d := wearDisk{NodeID: r.NodeID, Hostname: r.Hostname, Devpath: r.Devpath, Model: r.Model, Serial: r.Serial, Type: r.DiskType, Size: r.SizeBytes,
			Health: r.Health, Healthy: pvehost.DiskHealthy(r.Health), ReadAt: r.ReadAt, History: hist[k{r.NodeID, r.DiskKey}]}
		if d.History == nil {
			d.History = []wearPoint{}
		}
		if r.UsedPct != nil {
			u := int(*r.UsedPct)
			d.Used = &u
		}
		if len(d.History) > 1 {
			days := make([]time.Time, len(d.History))
			used := make([]int, len(d.History))
			for i, p := range d.History {
				days[i], _ = time.Parse("2006-01-02", p.Day)
				used[i] = p.Used
			}
			if pm, left, ok := pvehost.WearTrend(days, used); ok {
				d.PerMonth = &pm
				if left > 0 {
					d.DaysLeft = &left
				}
			}
		}
		out = append(out, d)
	}
	return out, nil
}

func (s *Server) ListDiskWear(w http.ResponseWriter, r *http.Request) {
	list, err := s.readDiskWear(r.Context(), true)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list, "warn": pvehost.DiskWearWarn, "every_hours": int(pvehost.DiskWearEvery / time.Hour)})
}

// diskWearAttention: rood bij een SMART-fout of vanaf 90% verbruikt, oranje
// vanaf 70%.
func (s *Server) diskWearAttention(ctx context.Context) []gen.AttentionItem {
	list, err := s.readDiskWear(ctx, false)
	if err != nil {
		s.log.WarnContext(ctx, "schijfslijtage lezen", "err", err)
		return nil
	}
	var red, amber []string
	for _, d := range list {
		name := d.Hostname + ": " + d.Devpath
		if d.Model != "" {
			name += " " + d.Model
		}
		switch {
		case !d.Healthy:
			red = append(red, name+" SMART "+d.Health)
		case d.Used != nil && *d.Used >= 90:
			red = append(red, fmt.Sprintf("%s %d%%", name, *d.Used))
		case d.Used != nil && *d.Used >= pvehost.DiskWearWarn:
			amber = append(amber, fmt.Sprintf("%s %d%%", name, *d.Used))
		}
	}
	help := ptr("Een SSD heeft een beperkte levensduur; SMART zegt hoeveel ervan verbruikt is. Vanaf 70% plan je een vervanging, vanaf 90% kan hij elk moment alleen-lezen worden of uitvallen. Een SMART-fout betekent: nu vervangen. Proxmox → Opslag → Slijtage toont de trend en hoe lang hij nog meegaat.")
	var out []gen.AttentionItem
	if len(red) > 0 {
		out = append(out, gen.AttentionItem{Id: "disk-wear-red", Tone: gen.AttentionItemToneRed, Count: len(red), Href: "/proxmox/slijtage",
			Title: plural(len(red), "schijf moet", "schijven moeten") + " dringend vervangen worden", Detail: names(red), Help: help})
	}
	if len(amber) > 0 {
		out = append(out, gen.AttentionItem{Id: "disk-wear", Tone: gen.AttentionItemToneAmber, Count: len(amber), Href: "/proxmox/slijtage",
			Title: plural(len(amber), "SSD is", "SSD's zijn") + fmt.Sprintf(" voor meer dan %d%% versleten", pvehost.DiskWearWarn), Detail: names(amber), Help: help})
	}
	return out
}
