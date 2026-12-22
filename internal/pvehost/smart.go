package pvehost

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Backlog 11: SMART en SSD-slijtage ook voor gewone nodes (databaseservers,
// Docker-hosts …). Proxmox-hosts leest ClusterForge via de Proxmox-API;
// voor de rest draait smartctl op de node, alleen lezend. Zonder
// smartmontools op de node komt er niets: ClusterForge installeert niets
// vanzelf.

// smartPrefix staat voor elke regel van het script die ClusterForge leest.
const smartPrefix = "CFSMART\t"

// smartScript zoekt de schijven met smartctl --scan en leest van elk de
// uitslag als JSON op één regel. Geen invoer van buiten.
const smartScript = `command -v smartctl >/dev/null 2>&1 || { printf 'CFSMART\tnone\n'; exit 0; }
smartctl --scan 2>/dev/null | sed 's/ *#.*//' | while read -r dev opts; do
  [ -n "$dev" ] || continue
  printf 'CFSMART\t%s\t' "$dev"
  smartctl -j -H -i -A $opts "$dev" 2>/dev/null | tr -d '\n'
  printf '\n'
done
exit 0`

// smartNode is een node waar smartctl draait.
type smartNode struct {
	ID       uuid.UUID
	Hostname string
}

// smartNodes geeft de gewone nodes die online zijn: geen Proxmox-host, geen
// container of VM (die hebben geen eigen schijven), niet afgebouwd.
func (s *Service) smartNodes(ctx context.Context) ([]smartNode, error) {
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.hostname FROM nodes n
		JOIN node_facts f ON f.node_id = n.id
		JOIN node_status st ON st.node_id = n.id
		JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
		WHERE jsonb_typeof(f.facts -> 'proxmox') IS DISTINCT FROM 'object'
		  AND coalesce(f.facts ->> 'virtualization', '') IN ('', 'none')
		  AND n.lifecycle <> 'decommissioned'
		  AND st.heartbeat_at > $1
		ORDER BY n.hostname`, time.Now().Add(-status.HeartbeatLate))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []smartNode
	for rows.Next() {
		var n smartNode
		if err := rows.Scan(&n.ID, &n.Hostname); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// CollectNodeSmart leest SMART op elke gewone node. Een node die faalt,
// houdt de rest niet tegen.
func (s *Service) CollectNodeSmart(ctx context.Context) error {
	if s.Run == nil {
		return nil
	}
	nodes, err := s.smartNodes(ctx)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		disks, ok, err := s.readSmart(ctx, n.ID)
		if err != nil {
			s.log.Warn("reading SMART failed", "node", n.Hostname, "err", err)
			continue
		}
		if !ok {
			continue
		}
		if err := s.storeDiskWear(ctx, n.ID, n.Hostname, disks, time.Now()); err != nil {
			return err
		}
	}
	return nil
}

// readSmart draait het script; ok is false als smartctl er niet staat.
func (s *Service) readSmart(ctx context.Context, nodeID uuid.UUID) ([]wearDisk, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	c := &smartCapture{}
	spec := protocol.RunSpec{ID: "smart-" + uuid.NewString(), Kind: protocol.RunScript, Title: "SMART lezen", TimeoutSeconds: 120, Script: smartScript}
	res, err := s.Run.DoWith(ctx, c, &memState{}, nodeID, spec)
	if err != nil {
		return nil, false, err
	}
	if res.State != protocol.RunOK {
		return nil, false, nil
	}
	disks, ok := parseSmart(c.lines)
	return disks, ok, nil
}

type smartCapture struct{ lines []string }

func (c *smartCapture) Logf(format string, args ...any) {
	for _, l := range strings.Split(strings.TrimRight(fmt.Sprintf(format, args...), "\n"), "\n") {
		if strings.HasPrefix(l, smartPrefix) {
			c.lines = append(c.lines, l)
		}
	}
}

func (c *smartCapture) Flush(context.Context) error { return nil }

// smartJSON is het deel van smartctl -j dat ClusterForge leest.
type smartJSON struct {
	Device struct {
		Type string `json:"type"`
	} `json:"device"`
	ModelName    string `json:"model_name"`
	ModelFamily  string `json:"model_family"`
	SerialNumber string `json:"serial_number"`
	UserCapacity struct {
		Bytes int64 `json:"bytes"`
	} `json:"user_capacity"`
	NVMeCapacity int64 `json:"nvme_total_capacity"`
	RotationRate *int  `json:"rotation_rate"`
	SmartStatus  *struct {
		Passed bool `json:"passed"`
	} `json:"smart_status"`
	NVMeLog *struct {
		PercentageUsed *int `json:"percentage_used"`
	} `json:"nvme_smart_health_information_log"`
	ATA *struct {
		Table []struct {
			ID    int `json:"id"`
			Value int `json:"value"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
}

// wearAttrs zijn de ATA-attributen waarvan de genormaliseerde waarde de
// resterende levensduur is (100 = nieuw), in volgorde van voorkeur.
var wearAttrs = []int{231, 233, 177, 202, 169}

// parseSmart zet de regels van het script om. ok is false als smartctl op
// de node ontbreekt.
func parseSmart(lines []string) ([]wearDisk, bool) {
	var out []wearDisk
	for _, l := range lines {
		f := strings.SplitN(strings.TrimPrefix(l, smartPrefix), "\t", 2)
		if f[0] == "none" {
			return nil, false
		}
		if len(f) != 2 || strings.TrimSpace(f[1]) == "" {
			continue
		}
		var j smartJSON
		if json.Unmarshal([]byte(f[1]), &j) != nil {
			continue
		}
		// Zonder model en serienummer is het geen echte schijf (een RAID-
		// controller of een USB-brug zonder SMART).
		if j.ModelName == "" && j.SerialNumber == "" {
			continue
		}
		d := wearDisk{DevPath: f[0], Model: j.ModelName, Serial: j.SerialNumber, Size: j.UserCapacity.Bytes}
		if d.Size == 0 {
			d.Size = j.NVMeCapacity
		}
		switch {
		case j.Device.Type == "nvme":
			d.Type = "nvme"
		case j.RotationRate != nil && *j.RotationRate == 0:
			d.Type = "ssd"
		case j.RotationRate != nil:
			d.Type = "hdd"
		}
		switch {
		case j.SmartStatus == nil:
			d.Health = "UNKNOWN"
		case j.SmartStatus.Passed:
			d.Health = "PASSED"
		default:
			d.Health = "FAILED"
		}
		d.Used = smartUsed(j, d.Type)
		out = append(out, d)
	}
	return out, true
}

func smartUsed(j smartJSON, typ string) *int32 {
	if j.NVMeLog != nil && j.NVMeLog.PercentageUsed != nil {
		v := int32(min(max(*j.NVMeLog.PercentageUsed, 0), 100))
		return &v
	}
	if typ == "hdd" || j.ATA == nil {
		return nil
	}
	for _, id := range wearAttrs {
		for _, a := range j.ATA.Table {
			if a.ID == id && a.Value >= 0 && a.Value <= 100 {
				v := int32(100 - a.Value)
				return &v
			}
		}
	}
	return nil
}
