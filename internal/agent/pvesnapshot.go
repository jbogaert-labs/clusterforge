package agent

// Snapshot van een CT met een harde time-out (incident 7/12 op media3): pct
// snapshot bevriest de CT (cgroup.freeze); een FUSE-mount in de CT (de
// weed-mount van het mediaplatform) kan niet bevriezen, en de CT bleef met
// zijn VIP's 8 minuten bevroren. De agent neemt daarom geen snapshot van een
// CT met een FUSE-mount, stopt pct snapshot na pveSnapshotTimeout, en
// ontdooit de CT daarna altijd (cgroup.freeze = 0, pct unlock, de
// half-gemaakte snapshot weg).
//
// Productie 19/12: met Offline (updates en Toepassen vragen dat) neemt de
// agent zo'n CT toch mee: afsluiten, snapshot, weer starten. Een gestopte
// CT bevriest niet, dus de FUSE-mount hindert dan niet. De CT start ook
// weer als de snapshot mislukt.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// pveSnapshotTimeout is hoe lang pct snapshot van een CT mag duren.
var pveSnapshotTimeout = 60 * time.Second

func (r *RunExecutor) pveSnapshotLXC(ctx context.Context, p *protocol.PVERun, out io.Writer) (int, error) {
	id := strconv.Itoa(p.VMID)
	h := r.host()
	if mounts := r.lxcFUSEMounts(ctx, p.VMID); len(mounts) > 0 {
		if !p.Offline {
			return -1, fmt.Errorf("CT %d heeft een FUSE-mount (%s); een snapshot bevriest de CT en dat hangt bij FUSE, dus geen snapshot", p.VMID, strings.Join(mounts, ", "))
		}
		return r.pveSnapshotOffline(ctx, p, out, mounts)
	}
	argv := []string{"pct", "snapshot", id, p.Snapshot}
	if p.Description != "" {
		argv = append(argv, "--description", p.Description)
	}
	sctx, cancel := context.WithTimeout(ctx, pveSnapshotTimeout)
	code, err := r.step(sctx, out, nil, argv...)
	timedOut := errors.Is(sctx.Err(), context.DeadlineExceeded)
	cancel()
	if err == nil && code == 0 && !timedOut {
		return 0, nil
	}
	// Mislukt of te lang: de CT altijd ontdooien en de half-gemaakte
	// snapshot opruimen, ook als de taak zelf afgebroken wordt.
	cctx, ccancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer ccancel()
	for _, f := range []string{"/sys/fs/cgroup/lxc/" + id + "/ns/cgroup.freeze", "/sys/fs/cgroup/lxc/" + id + "/cgroup.freeze"} {
		if _, serr := os.Stat(h.path(f)); serr == nil {
			if werr := os.WriteFile(h.path(f), []byte("0\n"), 0o644); werr == nil {
				_, _ = fmt.Fprintf(out, "CT %d ontdooid (%s = 0)\n", p.VMID, f)
			}
		}
	}
	_, _ = r.step(cctx, out, nil, "pct", "unlock", id)
	_, _ = r.step(cctx, out, nil, "pct", "delsnapshot", id, p.Snapshot, "--force")
	if timedOut {
		return -1, fmt.Errorf("pct snapshot %d duurde langer dan %s; afgebroken, CT ontdooid en ontgrendeld", p.VMID, pveSnapshotTimeout)
	}
	if err == nil {
		err = &errStep{"pct snapshot", code}
	}
	return code, err
}

// lxcFUSEMounts geeft de FUSE-mounts in een draaiende CT (uit
// /proc/<init>/mounts); leeg als de CT niet draait of dat niet te lezen is.
func (r *RunExecutor) lxcFUSEMounts(ctx context.Context, vmid int) []string {
	b, _, err := r.capture(ctx, "lxc-info", "-n", strconv.Itoa(vmid), "-p", "-H")
	if err != nil {
		return nil
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return nil
	}
	data, err := os.ReadFile(r.host().path("/proc/" + strconv.Itoa(pid) + "/mounts"))
	if err != nil {
		return nil
	}
	var out []string
	for line := range strings.SplitSeq(string(data), "\n") {
		f := strings.Fields(line)
		// lxcfs (fuse.lxcfs) zit in elke CT en bevriest wel gewoon.
		if len(f) >= 3 && (f[2] == "fuse" || strings.HasPrefix(f[2], "fuse.")) && f[2] != "fuse.lxcfs" {
			out = append(out, f[1]+" ("+f[2]+")")
		}
	}
	return out
}

// pveSnapshotOffline neemt de snapshot van een CT met een FUSE-mount terwijl
// hij uit staat: netjes afsluiten (lukt dat niet, hard uitzetten), pct
// snapshot, en altijd weer starten.
func (r *RunExecutor) pveSnapshotOffline(ctx context.Context, p *protocol.PVERun, out io.Writer, mounts []string) (int, error) {
	id := strconv.Itoa(p.VMID)
	_, _ = fmt.Fprintf(out, "CT %d heeft een FUSE-mount (%s): een snapshot terwijl hij draait zou hangen, dus eerst afsluiten, dan de snapshot, dan weer starten\n",
		p.VMID, strings.Join(mounts, ", "))
	if code, err := r.step(ctx, out, nil, "pct", "shutdown", id, "--timeout", "120"); err != nil || code != 0 {
		_, _ = fmt.Fprintf(out, "CT %d sluit niet netjes af; hard uitzetten\n", p.VMID)
		if code, err := r.step(ctx, out, nil, "pct", "stop", id); err != nil || code != 0 {
			// Draait hij nog, dan geen snapshot; starten schaadt niet.
			_, _ = r.step(context.WithoutCancel(ctx), out, nil, "pct", "start", id)
			if err == nil {
				err = &errStep{"pct stop", code}
			}
			return code, err
		}
	}
	argv := []string{"pct", "snapshot", id, p.Snapshot}
	if p.Description != "" {
		argv = append(argv, "--description", p.Description)
	}
	code, err := r.step(ctx, out, nil, argv...)
	if err == nil && code != 0 {
		err = &errStep{"pct snapshot", code}
	}
	// Altijd weer starten, ook als de snapshot mislukte of de taak stopt.
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
	defer cancel()
	if scode, serr := r.step(sctx, out, nil, "pct", "start", id); serr != nil || scode != 0 {
		if serr == nil {
			serr = &errStep{"pct start", scode}
		}
		if err == nil {
			return scode, fmt.Errorf("snapshot %s gemaakt, maar CT %d start niet weer: %w", p.Snapshot, p.VMID, serr)
		}
		return code, errors.Join(err, serr)
	}
	_, _ = fmt.Fprintf(out, "CT %d draait weer\n", p.VMID)
	if err != nil {
		_, _ = r.step(sctx, out, nil, "pct", "delsnapshot", id, p.Snapshot, "--force")
	}
	return code, err
}
