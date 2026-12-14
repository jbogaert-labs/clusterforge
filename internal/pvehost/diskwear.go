package pvehost

// Testronde 30/11, punt 15: SSD-slijtage. ClusterForge leest elke zes uur
// /nodes/<host>/disks/list van elke Proxmox-host met een agent, bewaart per
// schijf de SMART-uitslag en de verbruikte levensduur, en per dag één
// meting voor de trend. Vanaf 70% verbruikt (en opnieuw bij 80 en 90) en bij
// een SMART-fout komt er één melding per schijf.

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

const (
	// DiskWearEvery is hoe vaak de schijven gelezen worden.
	DiskWearEvery = 6 * time.Hour
	// DiskWearWarn is de eerste drempel (verbruikte levensduur in %).
	DiskWearWarn = 70
)

// diskWearLevels zijn de drempels die elk één melding geven.
var diskWearLevels = []int{90, 80, DiskWearWarn}

// WearLevel geeft de hoogste drempel die used haalt, of 0.
func WearLevel(used int) int {
	for _, l := range diskWearLevels {
		if used >= l {
			return l
		}
	}
	return 0
}

var diskOK = regexp.MustCompile(`(?i)^(PASSED|OK|UNKNOWN)?$`)

// DiskHealthy zegt of een SMART-uitslag in orde is ("PASSED" bij ATA, "OK"
// bij SAS/NVMe); onbekend of leeg telt niet als fout. Zoals diskHealthy in
// web/src/lib/pve.ts.
func DiskHealthy(h string) bool { return diskOK.MatchString(strings.TrimSpace(h)) }

// pveDisk is een regel uit /nodes/<host>/disks/list.
type pveDisk struct {
	DevPath string          `json:"devpath"`
	Model   string          `json:"model"`
	Serial  string          `json:"serial"`
	Type    string          `json:"type"`
	Size    int64           `json:"size"`
	Health  string          `json:"health"`
	Wearout json.RawMessage `json:"wearout"`
}

// usedPct is de verbruikte levensduur: Proxmox geeft wearout als wat er nog
// over is (100 = nieuw) of "N/A".
func (d pveDisk) usedPct() *int32 {
	s := strings.Trim(strings.TrimSpace(string(d.Wearout)), `"`)
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 || f > 100 {
		return nil
	}
	v := int32(100 - f + 0.5)
	return &v
}

// wearDisk is één schijf met zijn SMART-uitslag, van Proxmox of van
// smartctl op een gewone node.
type wearDisk struct {
	DevPath, Model, Serial, Type, Health string
	Size                                 int64
	Used                                 *int32
}

func (d pveDisk) wear() wearDisk {
	return wearDisk{DevPath: d.DevPath, Model: d.Model, Serial: d.Serial, Type: d.Type, Health: d.Health, Size: d.Size, Used: d.usedPct()}
}

// DiskWearLoop leest de schijven nu en daarna elke DiskWearEvery.
func (s *Service) DiskWearLoop(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Minute):
	}
	t := time.NewTicker(DiskWearEvery)
	defer t.Stop()
	for {
		if err := s.CollectDiskWear(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("schijfslijtage lezen mislukt", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// CollectDiskWear leest de schijven van alle Proxmox-hosts die online zijn.
func (s *Service) CollectDiskWear(ctx context.Context) error {
	hosts, _, err := s.Hosts(ctx)
	if err != nil {
		return err
	}
	for _, h := range hosts {
		if h.Ready() != "" {
			continue
		}
		var disks []pveDisk
		if err := s.GetInto(ctx, dcID(h), "/nodes/"+h.PVENode+"/disks/list", nil, &disks); err != nil {
			s.log.Warn("schijven lezen mislukt", "host", h.Hostname, "err", err)
			continue
		}
		wd := make([]wearDisk, 0, len(disks))
		for _, d := range disks {
			wd = append(wd, d.wear())
		}
		if err := s.storeDiskWear(ctx, h.NodeID, h.Hostname, wd, time.Now()); err != nil {
			return err
		}
	}
	// Backlog 11: ook de gewone nodes, via smartctl.
	return s.CollectNodeSmart(ctx)
}

func (s *Service) storeDiskWear(ctx context.Context, nodeID uuid.UUID, hostname string, disks []wearDisk, now time.Time) error {
	h := Host{NodeID: nodeID, Hostname: hostname}
	day := pgtype.Date{Time: time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC), Valid: true}
	for _, d := range disks {
		key := strings.TrimSpace(d.Serial)
		if key == "" {
			key = d.DevPath
		}
		used := d.Used
		prev, err := s.q.UpsertDiskWear(ctx, store.UpsertDiskWearParams{NodeID: h.NodeID, DiskKey: key, Devpath: d.DevPath, Model: strings.TrimSpace(d.Model),
			Serial: strings.TrimSpace(d.Serial), DiskType: d.Type, SizeBytes: d.Size, Health: d.Health, UsedPct: used, ReadAt: now})
		if err != nil {
			return err
		}
		if used != nil {
			if err := s.q.UpsertDiskWearDay(ctx, store.UpsertDiskWearDayParams{NodeID: h.NodeID, DiskKey: key, Day: day, UsedPct: *used}); err != nil {
				return err
			}
		}
		alerted, healthAlerted := prev.AlertedPct, prev.HealthAlerted
		label := d.DevPath
		if m := strings.TrimSpace(d.Model); m != "" {
			label += " (" + m + ")"
		}
		if used != nil {
			if l := WearLevel(int(*used)); l > int(alerted) {
				alerted = int32(l)
				s.diskEvent(ctx, h, "disk.wear_high", map[string]any{"host": h.Hostname, "disk": label, "used": int(*used), "level": l})
			}
		}
		bad := !DiskHealthy(d.Health)
		if bad && !healthAlerted {
			s.diskEvent(ctx, h, "disk.smart_failed", map[string]any{"host": h.Hostname, "disk": label, "health": d.Health})
		}
		healthAlerted = bad
		if alerted != prev.AlertedPct || healthAlerted != prev.HealthAlerted {
			if err := s.q.SetDiskWearAlerted(ctx, store.SetDiskWearAlertedParams{NodeID: h.NodeID, DiskKey: key, AlertedPct: alerted, HealthAlerted: healthAlerted}); err != nil {
				return err
			}
		}
	}
	return s.q.DeleteStaleDiskWear(ctx, store.DeleteStaleDiskWearParams{NodeID: h.NodeID, ReadAt: now})
}

func (s *Service) diskEvent(ctx context.Context, h Host, action string, payload map[string]any) {
	if err := s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: h.NodeID.String(), Action: action, Payload: payload}); err != nil {
		s.log.Warn("event schrijven mislukt", "action", action, "err", err)
	}
}

// WearTrend geeft de stijging in procentpunten per 30 dagen uit de
// dagmetingen (oudste eerst), en over hoeveel dagen de schijf op 100% zit.
// ok is false met minder dan 14 dagen ertussen of zonder stijging.
func WearTrend(days []time.Time, used []int) (perMonth float64, daysLeft int, ok bool) {
	if len(days) < 2 || len(days) != len(used) {
		return 0, 0, false
	}
	span := days[len(days)-1].Sub(days[0]).Hours() / 24
	if span < 14 {
		return 0, 0, false
	}
	rise := float64(used[len(used)-1] - used[0])
	perMonth = rise / span * 30
	if rise <= 0 {
		return perMonth, 0, perMonth >= 0
	}
	left := float64(100 - used[len(used)-1])
	return perMonth, int(left / (rise / span)), true
}
