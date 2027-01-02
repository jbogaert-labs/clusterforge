package drp

import (
	"context"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/risk"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// What goes along to the copy off-site, how much that is and how long the
// first copy takes.
//
// A backup server elsewhere fetches the backups from a backup server here,
// so what can go along is what stands on a Proxmox Backup Server on this
// site. Every app goes along until an administrator leaves it out. The size
// is that of the newest backup of every node there, as Proxmox lists it, and
// the time is that size over the line the administrator names. Choosing
// copies nothing: it says what the copy is to hold.
//
// A backup only leaves the site encrypted: Proxmox encrypts it on the host,
// before it goes to the backup server here, when the storage has a key. The
// view says which backups are not encrypted, because those stay behind.

// The bounds of the upload speed in kbit/s: 0.1 Mbit/s and 100 Gbit/s. Zero
// is a speed nobody gave.
const (
	MinUploadKbit = 100
	MaxUploadKbit = 100_000_000
)

// serverArchive recognises a backup on a Proxmox Backup Server by the name
// Proxmox gives it: pbs:backup/ct/102/2026-12-30T01:00:00Z. A backup in a
// file, such as local:backup/vzdump-lxc-102-….tar.zst, is not one.
const serverArchive = `:backup/(vm|ct)/`

// Why a node has nothing to send along, or that it has.
const (
	// SourceOK: a backup of the node stands on a backup server here.
	SourceOK = "ok"
	// SourceNone: the node has no backup at all.
	SourceNone = "none"
	// SourceFiles: its backups are files on a storage that is no backup
	// server, which a backup server elsewhere cannot fetch.
	SourceFiles = "files"
	// SourceOffsite: no backup of it stands on a backup server here, and
	// one stands off-site already.
	SourceOffsite = "offsite"
	// SourceUnread: the backups of its Proxmox connection were never read.
	SourceUnread = "unread"
)

// OffsiteNode is a node of an app with the backup that would go along.
type OffsiteNode struct {
	ID       uuid.UUID `json:"id"`
	Hostname string    `json:"hostname"`
	// Source is ok, none, files, offsite or unread.
	Source string `json:"source"`
	// Storage is the storage on a backup server here that holds the newest
	// backup of the node, BackupAt when that backup was made and Bytes its
	// size as Proxmox lists it. Empty, nil and zero without one.
	Storage  string     `json:"storage"`
	BackupAt *time.Time `json:"backup_at"`
	Bytes    int64      `json:"bytes"`
	// Encrypted says whether that backup was encrypted before it left the
	// Proxmox host: only then does it go off-site. Nil without a backup,
	// and while Proxmox was not asked yet.
	Encrypted *bool `json:"encrypted"`
}

// OffsiteApp is an app with whether it goes along and how much that is.
type OffsiteApp struct {
	Key         string    `json:"key"`
	Kind        string    `json:"kind"`
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	Environment string    `json:"environment"`
	System      string    `json:"system"`
	Tier        string    `json:"tier"`
	RPOHours    int       `json:"rpo_hours"`
	// Included says that the app goes along to the copy off-site.
	Included bool          `json:"included"`
	Nodes    []OffsiteNode `json:"nodes"`
	// Bytes adds up the newest backup of every node, and Minutes is how
	// long sending that takes; zero while nobody gave a speed.
	Bytes   int64 `json:"bytes"`
	Minutes int   `json:"minutes"`
	// Plain counts the nodes whose backup that would go along is not
	// encrypted.
	Plain int `json:"plain"`
}

// OffsiteOthers are the backups on a backup server here of guests that are
// no node of an app: guests nobody added to ClusterForge, and guests that
// are gone while their backups are still there.
type OffsiteOthers struct {
	Guests   int   `json:"guests"`
	Bytes    int64 `json:"bytes"`
	Minutes  int   `json:"minutes"`
	Included bool  `json:"included"`
	// Plain counts the guests whose newest backup there is not encrypted,
	// Unknown those of which Proxmox was not asked yet.
	Plain   int `json:"plain"`
	Unknown int `json:"encryption_unknown"`
}

// OffsiteSettings is what an administrator says about the copy as a whole.
type OffsiteSettings struct {
	// UploadKbit is how fast backups leave this site, in kbit/s; zero is
	// not given.
	UploadKbit int
	// Others says whether the backups of guests outside the plan go along.
	Others bool
}

// OffsiteView is what the page shows of what goes along.
type OffsiteView struct {
	// Apps are the apps of the plan that have nodes, the most important
	// first.
	Apps   []OffsiteApp  `json:"apps"`
	Others OffsiteOthers `json:"others"`
	// UploadKbit is the speed the times are worked out with; zero while
	// nobody gave one, and then every time is zero too.
	UploadKbit    int `json:"upload_kbit"`
	MinUploadKbit int `json:"min_upload_kbit"`
	MaxUploadKbit int `json:"max_upload_kbit"`
	// Included counts the apps that go along. Bytes and Minutes are the
	// total of what goes along: those apps, and the guests outside the plan
	// when they go along too.
	Included int   `json:"included"`
	Bytes    int64 `json:"bytes"`
	Minutes  int   `json:"minutes"`
	// Backups counts the backups that go along: one per node of an app
	// that goes along, and one per guest outside the plan when those go
	// along. Plain are the ones that are not encrypted: a copy off-site
	// only takes encrypted backups, so these stay behind. Unknown are the
	// ones of which Proxmox was not asked yet whether they are encrypted.
	Backups int `json:"backups"`
	Plain   int `json:"plain"`
	Unknown int `json:"encryption_unknown"`
}

// uploadMinutes is how long sending so many bytes takes at so many kbit/s,
// rounded up to a whole minute. Zero without a speed or without bytes.
func uploadMinutes(bytes int64, kbit int) int {
	if bytes <= 0 || kbit <= 0 {
		return 0
	}
	return int(min(math.Ceil(float64(bytes)*8/(float64(kbit)*1000*60)), math.MaxInt32))
}

// source finds the backup of a node that a backup server elsewhere can
// fetch: the newest one on a backup server on this site. Without one it
// says why.
func source(nf NodeFacts) (*Backup, string) {
	if nf.Unread {
		return nil, SourceUnread
	}
	why := SourceNone
	var newest *Backup
	for i := range nf.Backups {
		b := &nf.Backups[i]
		switch {
		case b.Offsite:
			// Off-site already, whatever kind of storage it stands on.
			why = SourceOffsite
		case !b.Server:
			if why == SourceNone {
				why = SourceFiles
			}
		case newest == nil || b.Time.After(newest.Time):
			newest = b
		}
	}
	if newest != nil {
		return newest, SourceOK
	}
	return nil, why
}

// OffsiteCopy works out what goes along to the copy off-site. It is a
// calculation on what the plan read: the apps, the backups in f with the
// apps that were left out, the guests outside the plan in others, and what
// was said about the copy as a whole.
func OffsiteCopy(apps []App, f Facts, others OffsiteOthers, set OffsiteSettings) OffsiteView {
	v := OffsiteView{Apps: []OffsiteApp{}, UploadKbit: set.UploadKbit, MinUploadKbit: MinUploadKbit, MaxUploadKbit: MaxUploadKbit}
	for _, a := range apps {
		if len(a.Nodes) == 0 {
			continue
		}
		oa := OffsiteApp{Key: a.Key, Kind: a.Kind, ID: a.ID, Name: a.Name, Slug: a.Slug, Environment: a.Environment, System: a.System,
			Tier: a.Tier, RPOHours: a.RPOHours, Included: !f.LeftOut[a.Key], Nodes: make([]OffsiteNode, 0, len(a.Nodes))}
		for _, n := range a.Nodes {
			on := OffsiteNode{ID: n.ID, Hostname: n.Hostname}
			var b *Backup
			sent, unknown := 0, 0
			if b, on.Source = source(f.Nodes[n.ID]); b != nil {
				at := b.Time
				on.Storage, on.BackupAt, on.Bytes, on.Encrypted = b.Storage, &at, b.Size, b.Encrypted
				sent = 1
				switch {
				case b.Encrypted == nil:
					unknown = 1
				case !*b.Encrypted:
					oa.Plain++
				}
			}
			oa.Bytes += on.Bytes
			oa.Nodes = append(oa.Nodes, on)
			if oa.Included {
				v.Backups += sent
				v.Unknown += unknown
			}
		}
		oa.Minutes = uploadMinutes(oa.Bytes, set.UploadKbit)
		if oa.Included {
			v.Included++
			v.Bytes += oa.Bytes
			v.Plain += oa.Plain
		}
		v.Apps = append(v.Apps, oa)
	}
	others.Included = set.Others
	others.Minutes = uploadMinutes(others.Bytes, set.UploadKbit)
	v.Others = others
	if others.Included {
		v.Bytes += others.Bytes
		v.Backups += others.Guests
		v.Plain += others.Plain
		v.Unknown += others.Unknown
	}
	v.Minutes = uploadMinutes(v.Bytes, set.UploadKbit)
	return v
}

// Offsite gives what goes along to the copy off-site, with its size and how
// long the first copy takes.
func (s *Service) Offsite(ctx context.Context) (OffsiteView, error) {
	w, _ := s.world(ctx)
	return s.offsite(ctx, s.pool, w)
}

func (s *Service) offsite(ctx context.Context, q querier, w *risk.WhatIfWorld) (OffsiteView, error) {
	apps, err := s.plan(ctx, q, w)
	if err != nil {
		return OffsiteView{}, err
	}
	f, err := readFacts(ctx, q)
	if err != nil {
		return OffsiteView{}, err
	}
	set, err := readOffsiteSettings(ctx, q)
	if err != nil {
		return OffsiteView{}, err
	}
	others, _, err := readOthers(ctx, q, apps)
	if err != nil {
		return OffsiteView{}, err
	}
	return OffsiteCopy(apps, f, others, set), nil
}

// readOffsiteSettings reads what was said about the copy as a whole. Without
// a row nobody gave a speed and everything goes along.
func readOffsiteSettings(ctx context.Context, q querier) (OffsiteSettings, error) {
	set := OffsiteSettings{Others: true}
	rows, err := q.Query(ctx, `SELECT upload_kbit, others FROM drp_offsite_settings`)
	if err != nil {
		return OffsiteSettings{}, err
	}
	_, err = pgx.ForEachRow(rows, []any{&set.UploadKbit, &set.Others}, func() error { return nil })
	return set, err
}

// readOthers adds up the newest backup on a backup server here of every
// guest that is no node of an app. With it how many of those backups stand
// on each storage.
func readOthers(ctx context.Context, q querier, apps []App) (OffsiteOthers, map[storageKey]int, error) {
	planned := map[uuid.UUID]bool{}
	for _, a := range apps {
		for _, n := range a.Nodes {
			planned[n.ID] = true
		}
	}
	rows, err := q.Query(ctx, `SELECT DISTINCT ON (b.connection_id, b.vmid) n.id, b.size_bytes, b.encrypted <> '', b.connection_id, b.storage
		FROM proxmox_backups b
		LEFT JOIN nodes n ON n.proxmox_id = b.connection_id AND n.pve_vmid = b.vmid AND n.lifecycle <> 'decommissioned'
		LEFT JOIN drp_storages s ON s.connection_id = b.connection_id AND s.storage = b.storage
		WHERE b.volid ~ $1 AND NOT coalesce(s.offsite, false)
		ORDER BY b.connection_id, b.vmid, b.ctime DESC`, serverArchive)
	if err != nil {
		return OffsiteOthers{}, nil, err
	}
	var o OffsiteOthers
	var node *uuid.UUID
	var size int64
	var encrypted *bool
	var at storageKey
	per := map[storageKey]int{}
	_, err = pgx.ForEachRow(rows, []any{&node, &size, &encrypted, &at.conn, &at.name}, func() error {
		if node == nil || !planned[*node] {
			o.Guests++
			o.Bytes += size
			per[at]++
			switch {
			case encrypted == nil:
				o.Unknown++
			case !*encrypted:
				o.Plain++
			}
		}
		return nil
	})
	return o, per, err
}

// SetOffsiteApp keeps whether an app goes along to the copy off-site. It
// changes nothing on a backup, a storage or a job.
func (s *Service) SetOffsiteApp(ctx context.Context, actor events.Actor, kind string, id uuid.UUID, included bool) (OffsiteView, error) {
	w, _ := s.world(ctx)
	var out OffsiteView
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		a, err := s.lock(ctx, tx, w, kind, id)
		if err != nil {
			return err
		}
		var tag pgconn.CommandTag
		switch {
		case included:
			tag, err = tx.Exec(ctx, `DELETE FROM drp_offsite_excluded WHERE cluster_id = $1 OR node_id = $1`, id)
		case kind == KindCluster:
			tag, err = tx.Exec(ctx, `INSERT INTO drp_offsite_excluded (cluster_id, updated_by) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, userID(actor))
		default:
			tag, err = tx.Exec(ctx, `INSERT INTO drp_offsite_excluded (node_id, updated_by) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, userID(actor))
		}
		if err != nil {
			return err
		}
		// Saying again what was there already changes nothing.
		if tag.RowsAffected() > 0 {
			if err := s.ev.Write(ctx, store.New(tx), appEvent(actor, a, "drp.offsite_app_updated",
				map[string]any{"name": a.Name, "included": included})); err != nil {
				return err
			}
		}
		out, err = s.offsite(ctx, tx, w)
		return err
	})
	return out, err
}

// SetOffsiteSettings keeps how fast backups leave this site and whether the
// backups of guests outside the plan go along.
func (s *Service) SetOffsiteSettings(ctx context.Context, actor events.Actor, set OffsiteSettings) (OffsiteView, error) {
	if set.UploadKbit != 0 && (set.UploadKbit < MinUploadKbit || set.UploadKbit > MaxUploadKbit) {
		return OffsiteView{}, &FieldError{"de uploadsnelheid ligt tussen 0,1 Mbit/s en 100 Gbit/s; 0 is niet opgegeven"}
	}
	w, _ := s.world(ctx)
	var out OffsiteView
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := writing(ctx, tx); err != nil {
			return err
		}
		before, err := readOffsiteSettings(ctx, tx)
		if err != nil {
			return err
		}
		if before != set {
			if _, err := tx.Exec(ctx, `INSERT INTO drp_offsite_settings (id, upload_kbit, others, updated_by) VALUES (true, $1, $2, $3)
				ON CONFLICT (id) DO UPDATE SET upload_kbit = EXCLUDED.upload_kbit, others = EXCLUDED.others,
					updated_by = EXCLUDED.updated_by, updated_at = now()`, set.UploadKbit, set.Others, userID(actor)); err != nil {
				return err
			}
			ev := events.Event{Actor: actor, SubjectType: "drp", SubjectID: "offsite"}
			if before.UploadKbit != set.UploadKbit {
				ev.Action, ev.Payload = "drp.offsite_speed_updated", map[string]any{"kbit": set.UploadKbit, "previous": before.UploadKbit}
				if err := s.ev.Write(ctx, store.New(tx), ev); err != nil {
					return err
				}
			}
			if before.Others != set.Others {
				ev.Action, ev.Payload = "drp.offsite_others_updated", map[string]any{"included": set.Others}
				if err := s.ev.Write(ctx, store.New(tx), ev); err != nil {
					return err
				}
			}
		}
		out, err = s.offsite(ctx, tx, w)
		return err
	})
	return out, err
}
