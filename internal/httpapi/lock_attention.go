package httpapi

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Testronde 30/11, punt 12: sloten die blijven hangen. Proxmox zet een lock
// (backup, migrate, snapshot, ...) op een VM of container zolang een taak
// loopt; breekt die taak af, dan blijft het slot staan en weigert Proxmox
// starten, back-ups en verhuizen. Een back-up mag lang duren; andere sloten
// horen na een uur weg te zijn.
const (
	lockBackupAfter = 6 * time.Hour
	lockOtherAfter  = time.Hour
)

const lockHelp = "Proxmox zet een slot zolang een back-up, verhuizing of snapshot loopt. Breekt die taak af, dan blijft het slot staan en weigert Proxmox starten, back-ups en verhuizen. Kijk eerst bij Taken of er nog iets loopt; is dat niet zo, open de gast en kies Slot vrijgeven. ClusterForge weigert zolang Proxmox nog een taak voor de gast heeft."

// lockAttention geeft één regel met alle gasten waarvan het slot te lang
// staat.
func (s *Server) lockAttention(ctx context.Context) []gen.AttentionItem {
	now := time.Now()
	rows, err := s.q.ListHangingLocks(ctx, store.ListHangingLocksParams{BeforeBackup: now.Add(-lockBackupAfter), BeforeOther: now.Add(-lockOtherAfter)})
	if err != nil {
		s.log.WarnContext(ctx, "hangende sloten lezen", "err", err)
		return nil
	}
	if len(rows) == 0 {
		return nil
	}
	var parts []string
	for _, r := range rows {
		parts = append(parts, lockLabel(r, now))
	}
	// Gasten, niet één gast: de gastpagina vraagt het datacenter (de
	// Proxmox-clusternaam), en die kent proxmox_resources niet.
	href := "/proxmox/gasten"
	return []gen.AttentionItem{{
		Id: "locks-hanging", Tone: gen.AttentionItemToneAmber, Count: len(rows), Href: href,
		Title:  plural(len(rows), "VM of container heeft", "VM's of containers hebben") + " een slot dat blijft hangen",
		Detail: names(parts), Help: ptr(lockHelp),
	}}
}

func lockLabel(r store.ListHangingLocksRow, now time.Time) string {
	name := r.Name
	if r.Vmid != nil {
		name += " (" + strconv.Itoa(int(*r.Vmid)) + ")"
	}
	return fmt.Sprintf("%s: %s sinds %s", name, r.Lock, lockAge(now.Sub(r.LockSince)))
}

func lockAge(d time.Duration) string {
	if d >= 48*time.Hour {
		return strconv.Itoa(int(d/(24*time.Hour))) + " dagen"
	}
	if d >= 2*time.Hour {
		return strconv.Itoa(int(d/time.Hour)) + " uur"
	}
	return strconv.Itoa(int(d/time.Minute)) + " min"
}
