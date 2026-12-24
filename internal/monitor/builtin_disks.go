package monitor

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// The health of the disks of a node as items. ClusterForge reads the disks
// of every Proxmox host through the API of Proxmox, and those of every
// other machine with disks of its own with smartctl, every six hours
// (internal/pvehost), and alerts itself when SMART fails or an SSD wears
// out. These items show that reading in the list of the host, with a
// history, next to its other checks:
//
//	cf.disk.discovery        the disks: {#DISK}, {#DISKNAME}, {#DISKTYPE}, {#DISKWEAR}
//	cf.disk[<disk>,health]   what SMART says: PASSED, OK, UNKNOWN, FAILED, ...
//	cf.disk[<disk>,used]     the part of its life an SSD has used, in percent
//	cf.disk[<disk>,path]     where the disk is now: /dev/sda
//
// <disk> is the serial number, or the path of a disk without one. The
// serial number stays the same when the kernel hands out the paths in
// another order, so a disk keeps its history and its problems.

// diskReadMax is how old a reading may be before the items say so instead
// of giving it as the value of now. The disks are read every six hours; a
// node that was offline at that moment waits for the next time. An old
// reading does not apply and is no error: a node that was off for days
// comes back with one, and that is not a check that fails. A problem that
// was open stays as it was.
const diskReadMax = 24 * time.Hour

// diskItems are the values cf.disk gives.
var diskItems = []string{"health", "used", "path"}

// nodeDisk is one disk of a node as it was last read.
type nodeDisk struct {
	key, path, model, serial, kind, health string
	// used is the part of its life that is used, nil when the disk does
	// not say.
	used   *int32
	readAt time.Time
}

// name is what the items of a disk are called after: its model and serial
// number, or its path when it has no serial number.
func (d nodeDisk) name() string {
	switch {
	case d.model != "" && d.serial != "":
		return d.model + " " + d.serial
	case d.model != "":
		return d.model + " " + d.path
	}
	return d.key
}

// nodeDisks gives the disks of the node of a host, in the order of their
// paths. A round reads them once for all nodes.
func (r *builtinRun) nodeDisks(h *engHost) ([]nodeDisk, error) {
	if h.nodeID == nil {
		return nil, errNoAgent
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.disksDone {
		r.disksDone = true
		r.disks, r.errs["disks"] = r.loadDisks()
	}
	return r.disks[*h.nodeID], r.errs["disks"]
}

func (r *builtinRun) loadDisks() (map[uuid.UUID][]nodeDisk, error) {
	rows, err := r.s.pool.Query(r.ctx, `SELECT node_id, disk_key, devpath, model, serial, disk_type, health, used_pct, read_at
		FROM disk_wear ORDER BY node_id, devpath, disk_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]nodeDisk{}
	for rows.Next() {
		var node uuid.UUID
		var d nodeDisk
		if err := rows.Scan(&node, &d.key, &d.path, &d.model, &d.serial, &d.kind, &d.health, &d.used, &d.readAt); err != nil {
			return nil, err
		}
		out[node] = append(out[node], d)
	}
	return out, rows.Err()
}

func diskItem(r *builtinRun, h *engHost, p []string) (string, error) {
	key, what := param(p, 0), param(p, 1)
	if key == "" || !slices.Contains(diskItems, what) {
		return "", invalid("geef een schijf en kies health, used of path: cf.disk[S5Y1NX0R123456,health]")
	}
	disks, err := r.nodeDisks(h)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(disks, func(d nodeDisk) bool { return d.key == key })
	if i < 0 {
		return "", notApplicable("ClusterForge leest deze schijf niet op deze node: ze zit er niet meer in")
	}
	d := disks[i]
	if old := r.now.Sub(d.readAt); old > diskReadMax {
		return "", notApplicable("de schijven van deze node zijn al " + displayDuration(old.Seconds()) + " niet meer gelezen")
	}
	switch what {
	case "health":
		// SMART that says nothing is not a disk that fails.
		if health := strings.ToUpper(strings.TrimSpace(d.health)); health != "" {
			return health, nil
		}
		return "UNKNOWN", nil
	case "used":
		if d.used == nil {
			return "", notApplicable("deze schijf meldt niet hoeveel van haar levensduur verbruikt is")
		}
		return strconv.Itoa(int(*d.used)), nil
	}
	return d.path, nil
}

func init() {
	const c = "clusterforge"
	addBuiltin("cf.disk", "cf.disk[<schijf>,health|used|path]", c, "Een schijf van de node zoals ClusterForge ze elke zes uur leest: wat SMART zegt (health: PASSED, OK, UNKNOWN, FAILED), het deel van de levensduur dat een SSD verbruikt heeft in procent (used), en waar de schijf nu zit (path). De schijf is haar serienummer, of haar pad als ze er geen heeft", "", "char", diskItem)
	addBuiltin("cf.disk.discovery", "cf.disk.discovery", c, "Ontdekking van de schijven van de node die ClusterForge leest: {#DISK} (serienummer, of het pad), {#DISKNAME} (model en serienummer), {#DISKTYPE} (ssd, hdd, nvme) en {#DISKWEAR} (1 als de schijf haar slijtage meldt)", "", "text",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			disks, err := r.nodeDisks(h)
			if err != nil {
				return "", err
			}
			var rows []map[string]string
			for _, d := range disks {
				rows = append(rows, map[string]string{"{#DISK}": d.key, "{#DISKNAME}": d.name(), "{#DISKTYPE}": d.kind, "{#DISKWEAR}": boolStr(d.used != nil)})
			}
			return lld(rows)
		})
}
