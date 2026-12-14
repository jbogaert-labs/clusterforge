package pbs

// Testronde 30/11, punt 8: verweesde back-ups. Een groep vm/<id> of ct/<id>
// op een PBS waarvan de gast in geen enkele gekoppelde Proxmox meer
// bestaat. ClusterForge stelt ze voor met vinkjes; verwijderen gebeurt
// alleen als je ze aanvinkt en bevestigt, nooit vanzelf.
//
// Wat nooit voorgesteld wordt:
//   - een groep waarvan de nieuwste back-up nog binnen de bewaartermijn
//     van de prune-jobs van die datastore valt (prune respecteren: wat
//     prune nog wil houden, blijft);
//   - een groep met een tag (standaard "archief") in de notitie van de
//     groep of van een snapshot.
//
// Beschermde snapshots blijven altijd staan (error-on-protected=0).

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// OrphanTags sluiten een groep uit als ze in een notitie staan.
var OrphanTags = []string{"archief", "archive", "bewaren", "keep"}

// OrphanMinDays is de bewaartermijn als een datastore geen prune-job heeft.
const OrphanMinDays = 30

// Orphan is een verweesde groep.
type Orphan struct {
	ServerID  uuid.UUID `json:"server_id"`
	Server    string    `json:"server"`
	Store     string    `json:"store"`
	NS        string    `json:"ns"`
	Type      string    `json:"backup_type"`
	ID        string    `json:"backup_id"`
	Count     int       `json:"count"`
	Last      time.Time `json:"last"`
	Comment   string    `json:"comment,omitempty"`
	Protected int       `json:"protected"`
	KeepDays  int       `json:"keep_days"`
	SizeBytes int64     `json:"size_bytes"`
}

// Skipped is een groep zonder gast die toch niet voorgesteld wordt.
type Skipped struct {
	Server string `json:"server"`
	Store  string `json:"store"`
	NS     string `json:"ns"`
	Type   string `json:"backup_type"`
	ID     string `json:"backup_id"`
	Why    string `json:"why"`
}

// Orphans is het voorstel.
type Orphans struct {
	At          time.Time `json:"at"`
	Items       []Orphan  `json:"items"`
	Skipped     []Skipped `json:"skipped"`
	Connections int       `json:"connections"`
	Tags        []string  `json:"tags"`
	Errors      []string  `json:"errors"`
}

type orphanGroup struct {
	Type    string `json:"backup-type"`
	ID      string `json:"backup-id"`
	Last    int64  `json:"last-backup"`
	Count   int    `json:"backup-count"`
	Comment string `json:"comment"`
}

type orphanSnap struct {
	Comment   string `json:"comment"`
	Protected bool   `json:"protected"`
	Size      int64  `json:"size"`
}

type pruneJob struct {
	Store   string `json:"store"`
	Disable bool   `json:"disable"`
	Hourly  int    `json:"keep-hourly"`
	Daily   int    `json:"keep-daily"`
	Weekly  int    `json:"keep-weekly"`
	Monthly int    `json:"keep-monthly"`
	Yearly  int    `json:"keep-yearly"`
}

// keepDays is hoe ver terug een prune-job back-ups houdt, in dagen.
func keepDays(j pruneJob) int {
	return max((j.Hourly+23)/24, j.Daily, j.Weekly*7, j.Monthly*31, j.Yearly*365)
}

// tagged geeft de eerste tag die in een van de teksten staat.
func tagged(texts ...string) string {
	for _, t := range texts {
		l := strings.ToLower(t)
		for _, tag := range OrphanTags {
			if strings.Contains(l, tag) {
				return tag
			}
		}
	}
	return ""
}

// Orphans zoekt de verweesde groepen op alle PBS'en.
func (s *Service) Orphans(ctx context.Context) (Orphans, error) {
	out := Orphans{At: s.Now(), Items: []Orphan{}, Skipped: []Skipped{}, Tags: OrphanTags, Errors: []string{}}
	guests := map[string]bool{}
	ids, err := s.q.ListGuestVMIDs(ctx)
	if err != nil {
		return out, err
	}
	for _, id := range ids {
		guests[strconv.Itoa(int(id))] = true
	}
	n, err := s.q.CountProxmoxConnections(ctx)
	if err != nil {
		return out, err
	}
	out.Connections = int(n)
	if out.Connections == 0 {
		out.Errors = append(out.Errors, "geen Proxmox gekoppeld: zonder weet ClusterForge niet welke gasten bestaan")
		return out, nil
	}
	servers, err := s.Servers(ctx)
	if err != nil {
		return out, err
	}
	now := s.Now()
	for _, v := range servers {
		if v.Why != "" {
			out.Errors = append(out.Errors, v.Hostname+": "+v.Why)
			continue
		}
		var jobs []pruneJob
		if err := s.GetInto(ctx, v.NodeID, "/config/prune", nil, &jobs); err != nil {
			out.Errors = append(out.Errors, fmt.Sprintf("%s: prune-jobs lezen: %v", v.Hostname, err))
			continue
		}
		for _, store := range v.Datastores {
			keep := 0
			for _, j := range jobs {
				if j.Store == store && !j.Disable {
					keep = max(keep, keepDays(j))
				}
			}
			if keep == 0 {
				keep = OrphanMinDays
			}
			var nss []struct {
				NS string `json:"ns"`
			}
			if err := s.GetInto(ctx, v.NodeID, "/admin/datastore/"+store+"/namespace", map[string]string{"max-depth": "7"}, &nss); err != nil || len(nss) == 0 {
				nss = []struct {
					NS string `json:"ns"`
				}{{}}
			}
			for _, n := range nss {
				var params map[string]string
				if n.NS != "" {
					params = map[string]string{"ns": n.NS}
				}
				var groups []orphanGroup
				if err := s.GetInto(ctx, v.NodeID, "/admin/datastore/"+store+"/groups", params, &groups); err != nil {
					out.Errors = append(out.Errors, fmt.Sprintf("%s/%s: %v", v.Hostname, store, err))
					continue
				}
				for _, g := range groups {
					if (g.Type != "vm" && g.Type != "ct") || guests[g.ID] {
						continue
					}
					sk := Skipped{Server: v.Hostname, Store: store, NS: n.NS, Type: g.Type, ID: g.ID}
					last := time.Unix(g.Last, 0).UTC()
					if now.Sub(last) < time.Duration(keep)*24*time.Hour {
						sk.Why = fmt.Sprintf("nieuwste back-up is jonger dan de bewaartermijn van %d dagen", keep)
						out.Skipped = append(out.Skipped, sk)
						continue
					}
					sp := map[string]string{"backup-type": g.Type, "backup-id": g.ID}
					if n.NS != "" {
						sp["ns"] = n.NS
					}
					var snaps []orphanSnap
					if err := s.GetInto(ctx, v.NodeID, "/admin/datastore/"+store+"/snapshots", sp, &snaps); err != nil {
						out.Errors = append(out.Errors, fmt.Sprintf("%s/%s %s/%s: %v", v.Hostname, store, g.Type, g.ID, err))
						continue
					}
					texts := []string{g.Comment}
					o := Orphan{ServerID: v.NodeID, Server: v.Hostname, Store: store, NS: n.NS, Type: g.Type, ID: g.ID,
						Count: g.Count, Last: last, Comment: g.Comment, KeepDays: keep}
					for _, sn := range snaps {
						texts = append(texts, sn.Comment)
						if sn.Protected {
							o.Protected++
						}
						o.SizeBytes += sn.Size
					}
					if tag := tagged(texts...); tag != "" {
						sk.Why = "tag " + tag + " in een notitie"
						out.Skipped = append(out.Skipped, sk)
						continue
					}
					out.Items = append(out.Items, o)
				}
			}
		}
	}
	sort.Slice(out.Items, func(i, j int) bool { return out.Items[i].Last.Before(out.Items[j].Last) })
	return out, nil
}

// OrphanRef wijst een groep aan om te verwijderen.
type OrphanRef struct {
	ServerID uuid.UUID `json:"server_id"`
	Store    string    `json:"store"`
	NS       string    `json:"ns"`
	Type     string    `json:"backup_type"`
	ID       string    `json:"backup_id"`
}

// ErrNotOrphan: een aangevinkte groep is (niet meer) verweesd.
var ErrNotOrphan = errors.New("niet meer verweesd")

// DeleteOrphans verwijdert de aangevinkte groepen, elk als eigen taak.
// Alleen wat nu nog in het voorstel staat, gaat weg: een gast die intussen
// terug is of een nieuwe tag kreeg, blijft.
func (s *Service) DeleteOrphans(ctx context.Context, actor events.Actor, refs []OrphanRef) ([]store.Job, error) {
	if len(refs) == 0 {
		return nil, ValidationError{"vink minstens één groep aan"}
	}
	cur, err := s.Orphans(ctx)
	if err != nil {
		return nil, err
	}
	key := func(server uuid.UUID, store, ns, typ, id string) string {
		return strings.Join([]string{server.String(), store, ns, typ, id}, "|")
	}
	ok := map[string]bool{}
	for _, o := range cur.Items {
		ok[key(o.ServerID, o.Store, o.NS, o.Type, o.ID)] = true
	}
	for _, r := range refs {
		if !ok[key(r.ServerID, r.Store, r.NS, r.Type, r.ID)] {
			return nil, ValidationError{fmt.Sprintf("%s/%s in %s is %s; lees het voorstel opnieuw", r.Type, r.ID, r.Store, ErrNotOrphan)}
		}
	}
	var out []store.Job
	for _, r := range refs {
		p := map[string]string{"backup-type": r.Type, "backup-id": r.ID, "error-on-protected": "0"}
		if r.NS != "" {
			p["ns"] = r.NS
		}
		j, err := s.StartCall(ctx, actor, r.ServerID, Call{Method: "delete", Path: "/admin/datastore/" + r.Store + "/groups", Params: p, Confirm: r.ID})
		if err != nil {
			return out, err
		}
		out = append(out, j)
	}
	return out, nil
}
