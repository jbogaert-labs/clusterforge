package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Testronde 30/11, punt 14: back-up-overlap. Krijgen twee nodes van
// hetzelfde cluster op verschillende Proxmox-hosts tegelijk een back-up,
// dan staan ze tegelijk onder druk (snapshot) of tegelijk stil (stop- en
// pauzemodus). ClusterForge kijkt naar de back-ups van de laatste week:
// twee back-ups van verschillende leden die binnen overlapWindow van elkaar
// starten, tellen als overlap. Plannen gaat op de pagina Back-ups
// (Clusterleden gespreid plannen), met bevestiging.

const (
	overlapWindow = 20 * time.Minute
	overlapSince  = 7 * 24 * time.Hour
)

// BackupOverlap is een paar leden van een cluster dat tegelijk een back-up
// kreeg.
type BackupOverlap struct {
	ClusterID   uuid.UUID `json:"cluster_id"`
	ClusterName string    `json:"cluster_name"`
	Environment string    `json:"environment"`
	Nodes       [2]string `json:"nodes"`
	Count       int       `json:"count"`
	Last        time.Time `json:"last"`
}

// backupOverlaps zoekt de overlap in back-ups, gesorteerd per cluster en
// tijd zoals ListClusterMemberBackups ze geeft.
func backupOverlaps(rows []store.ListClusterMemberBackupsRow) []BackupOverlap {
	type key struct {
		c    uuid.UUID
		a, b string
	}
	by := map[key]*BackupOverlap{}
	var order []key
	for i, x := range rows {
		for j := i + 1; j < len(rows); j++ {
			y := rows[j]
			if y.ClusterID != x.ClusterID || y.Ctime.Sub(x.Ctime) > overlapWindow {
				break
			}
			// Op dezelfde host lopen back-ups na elkaar (vzdump houdt een
			// slot per host); alleen verschillende hosts lopen tegelijk.
			if y.NodeID == x.NodeID || x.PveNode == "" || y.PveNode == "" || x.PveNode == y.PveNode {
				continue
			}
			a, b := x.Hostname, y.Hostname
			if b < a {
				a, b = b, a
			}
			k := key{x.ClusterID, a, b}
			o, ok := by[k]
			if !ok {
				o = &BackupOverlap{ClusterID: x.ClusterID, ClusterName: x.ClusterName, Environment: string(x.ClusterEnv), Nodes: [2]string{a, b}}
				by[k] = o
				order = append(order, k)
			}
			// Eén keer per back-uprondje: een tweede storage of een
			// derde lid in hetzelfde venster telt niet opnieuw.
			if o.Count == 0 || x.Ctime.Sub(o.Last) > overlapWindow {
				o.Count++
			}
			if x.Ctime.After(o.Last) {
				o.Last = x.Ctime
			}
		}
	}
	out := make([]BackupOverlap, 0, len(order))
	for _, k := range order {
		out = append(out, *by[k])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ClusterName < out[j].ClusterName })
	return out
}

func (s *Server) readBackupOverlaps(ctx context.Context) ([]BackupOverlap, error) {
	rows, err := s.q.ListClusterMemberBackups(ctx, time.Now().Add(-overlapSince))
	if err != nil {
		return nil, err
	}
	return backupOverlaps(rows), nil
}

// backupPlan geeft de overlap en de clusterleden die Proxmox-gast zijn, voor
// "Clusterleden gespreid plannen" op de pagina Back-ups.
func (s *Server) GetBackupPlan(w http.ResponseWriter, r *http.Request) {
	overlaps, err := s.readBackupOverlaps(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	rows, err := s.q.ListClusterGuests(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	type member struct {
		Hostname     string    `json:"hostname"`
		ConnectionID uuid.UUID `json:"connection_id"`
		VMID         int       `json:"vmid"`
		PVENode      string    `json:"pve_node"`
	}
	type cluster struct {
		ID          uuid.UUID `json:"id"`
		Name        string    `json:"name"`
		Environment string    `json:"environment"`
		Members     []member  `json:"members"`
	}
	clusters := []*cluster{}
	idx := map[uuid.UUID]*cluster{}
	for _, x := range rows {
		c, ok := idx[x.ClusterID]
		if !ok {
			c = &cluster{ID: x.ClusterID, Name: x.ClusterName, Environment: string(x.ClusterEnv)}
			idx[x.ClusterID] = c
			clusters = append(clusters, c)
		}
		c.Members = append(c.Members, member{Hostname: x.Hostname, ConnectionID: x.ConnectionID, VMID: int(x.Vmid), PVENode: x.PveNode})
	}
	writeJSON(w, http.StatusOK, map[string]any{"overlaps": overlaps, "clusters": clusters, "window_minutes": int(overlapWindow / time.Minute)})
}

// backupOverlapAttention: één regel als clusterleden de laatste week
// tegelijk een back-up kregen.
func (s *Server) backupOverlapAttention(ctx context.Context) []gen.AttentionItem {
	list, err := s.readBackupOverlaps(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "back-up-overlap lezen", "err", err)
		return nil
	}
	if len(list) == 0 {
		return nil
	}
	var parts []string
	seen := map[uuid.UUID]bool{}
	for _, o := range list {
		seen[o.ClusterID] = true
		parts = append(parts, fmt.Sprintf("%s: %s en %s (%d×)", o.ClusterName, o.Nodes[0], o.Nodes[1], o.Count))
	}
	return []gen.AttentionItem{{
		Id: "backup-overlap", Tone: gen.AttentionItemToneAmber, Count: len(seen), Href: "/proxmox/backups",
		Title:  plural(len(seen), "cluster kreeg", "clusters kregen") + " deze week back-ups van meerdere nodes tegelijk",
		Detail: names(parts),
		Help: ptr("Twee nodes van hetzelfde cluster op verschillende Proxmox-hosts kregen binnen " + fmt.Sprint(int(overlapWindow/time.Minute)) +
			" minuten van elkaar een back-up. In snapshotmodus staan ze dan tegelijk onder druk, in stop- of pauzemodus liggen ze tegelijk stil. " +
			"Spreid ze: Proxmox → Back-ups → Clusterleden gespreid plannen maakt per node een eigen job op een ander uur (met bevestiging)."),
	}}
}
