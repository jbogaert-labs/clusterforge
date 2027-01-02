package drp

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/risk"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Where the backups stand. A backup on this site is gone with the site, and
// a backup that a server here can delete is gone when that server is taken
// over. The plan cannot see either, so an administrator says it per storage.
// Until then a storage counts as standing here and within reach.

// BackupStorage is a storage that holds backups, as Proxmox names it.
type BackupStorage struct {
	ConnectionID uuid.UUID `json:"connection_id"`
	Connection   string    `json:"connection"`
	Name         string    `json:"name"`
	// Type is the kind of storage as Proxmox names it, such as pbs, nfs or
	// dir; empty when the infrastructure does not know the storage.
	Type string `json:"type"`
	// Shared says that every host of the connection reaches the storage.
	// Hosts are the hosts a storage that is not shared holds backups on.
	Shared bool     `json:"shared"`
	Hosts  []string `json:"hosts"`
	// Offsite says that the storage stands somewhere else: its backups
	// survive what takes this site, such as a fire or a theft.
	Offsite bool `json:"offsite"`
	// Immutable says that no server on this site can delete or overwrite
	// its backups: they survive ransomware.
	Immutable bool `json:"immutable"`
	// Backups counts the backups on the storage, Nodes the nodes that have
	// one there, and Newest is when the newest was made.
	Backups int        `json:"backups"`
	Nodes   int        `json:"nodes"`
	Newest  *time.Time `json:"newest"`
}

// StorageMarks is what an administrator says about a storage.
type StorageMarks struct {
	Offsite   bool `json:"offsite"`
	Immutable bool `json:"immutable"`
}

// StoragesView is what the page shows about where the backups stand.
type StoragesView struct {
	Storages []BackupStorage `json:"storages"`
	// Apps counts the apps of the plan that have nodes and go along to the
	// copy off-site. AppsOffsite are those of which every node has a backup
	// off-site, AppsImmutable those of which every node has one that cannot
	// be deleted from here. AppsLeftOut are the apps with nodes that an
	// administrator left out of the copy: they count in none of the three.
	Apps          int `json:"apps"`
	AppsOffsite   int `json:"apps_offsite"`
	AppsImmutable int `json:"apps_immutable"`
	AppsLeftOut   int `json:"apps_left_out"`
	// Unread names the Proxmox connections whose backups were never read or
	// not the last time: a storage of theirs can be missing from the list.
	Unread []string `json:"unread"`
}

// ErrNoStorage: the plan knows no storage with backups by that name.
var ErrNoStorage = errors.New("deze opslag met back-ups bestaat niet (meer)")

// maxStorageName is the longest name of a storage the plan keeps.
const maxStorageName = 100

// Storages lists the storages that hold backups, with what was said about
// each.
func (s *Service) Storages(ctx context.Context) (StoragesView, error) {
	w, _ := s.world(ctx)
	return s.storages(ctx, s.pool, w)
}

func (s *Service) storages(ctx context.Context, q querier, w *risk.WhatIfWorld) (StoragesView, error) {
	list, err := readStorages(ctx, q, w)
	if err != nil {
		return StoragesView{}, err
	}
	v := StoragesView{Storages: list, Unread: []string{}}
	rows, err := q.Query(ctx, `SELECT name FROM proxmox_connections WHERE backup_checked_at IS NULL OR backup_error <> '' ORDER BY lower(name)`)
	if err != nil {
		return StoragesView{}, err
	}
	if v.Unread, err = pgx.AppendRows(v.Unread, rows, pgx.RowTo[string]); err != nil {
		return StoragesView{}, err
	}
	apps, err := s.plan(ctx, q, w)
	if err != nil {
		return StoragesView{}, err
	}
	f, err := readFacts(ctx, q)
	if err != nil {
		return StoragesView{}, err
	}
	for _, a := range apps {
		if len(a.Nodes) == 0 {
			continue
		}
		if f.LeftOut[a.Key] {
			v.AppsLeftOut++
			continue
		}
		v.Apps++
		if every(a, f, func(b Backup) bool { return b.Offsite }) {
			v.AppsOffsite++
		}
		if every(a, f, func(b Backup) bool { return b.Immutable }) {
			v.AppsImmutable++
		}
	}
	return v, nil
}

// every says whether every node of an app has a backup that is ok.
func every(a App, f Facts, ok func(Backup) bool) bool {
	for _, n := range a.Nodes {
		if !slices.ContainsFunc(f.Nodes[n.ID].Backups, ok) {
			return false
		}
	}
	return true
}

type storageKey struct {
	conn uuid.UUID
	name string
}

// readStorages reads the storages that hold a backup or that were marked,
// and adds what the infrastructure knows about them.
func readStorages(ctx context.Context, q querier, w *risk.WhatIfWorld) ([]BackupStorage, error) {
	by := map[storageKey]*BackupStorage{}
	var keys []storageKey
	get := func(conn uuid.UUID, connName, name string) *BackupStorage {
		k := storageKey{conn, name}
		if by[k] == nil {
			by[k] = &BackupStorage{ConnectionID: conn, Connection: connName, Name: name, Hosts: []string{}}
			keys = append(keys, k)
		}
		return by[k]
	}

	rows, err := q.Query(ctx, `SELECT b.connection_id, c.name, b.storage, count(*)::integer, count(DISTINCT n.id)::integer, max(b.ctime),
			array_agg(DISTINCT b.pve_node ORDER BY b.pve_node)
		FROM proxmox_backups b
		JOIN proxmox_connections c ON c.id = b.connection_id
		LEFT JOIN nodes n ON n.proxmox_id = b.connection_id AND n.pve_vmid = b.vmid AND n.lifecycle <> 'decommissioned'
		GROUP BY b.connection_id, c.name, b.storage`)
	if err != nil {
		return nil, err
	}
	var (
		conn           uuid.UUID
		connName, name string
		backups, nodes int
		newest         time.Time
		hosts          []string
	)
	if _, err := pgx.ForEachRow(rows, []any{&conn, &connName, &name, &backups, &nodes, &newest, &hosts}, func() error {
		st := get(conn, connName, name)
		at := newest
		st.Backups, st.Nodes, st.Newest, st.Hosts = backups, nodes, &at, slices.Clone(hosts)
		return nil
	}); err != nil {
		return nil, err
	}

	rows, err = q.Query(ctx, `SELECT s.connection_id, c.name, s.storage, s.offsite, s.immutable
		FROM drp_storages s JOIN proxmox_connections c ON c.id = s.connection_id`)
	if err != nil {
		return nil, err
	}
	var m StorageMarks
	if _, err := pgx.ForEachRow(rows, []any{&conn, &connName, &name, &m.Offsite, &m.Immutable}, func() error {
		// A storage that was marked stays in the list when its backups are
		// gone, so the mark can still be taken off. One that was only ever
		// said to be an ordinary storage here does not.
		if m != (StorageMarks{}) || by[storageKey{conn, name}] != nil {
			st := get(conn, connName, name)
			st.Offsite, st.Immutable = m.Offsite, m.Immutable
		}
		return nil
	}); err != nil {
		return nil, err
	}

	out := make([]BackupStorage, 0, len(keys))
	for _, k := range keys {
		st := *by[k]
		known := false
		if w != nil {
			for _, ts := range w.Topo.Storages {
				if ts.Conn == st.ConnectionID && ts.Name == st.Name {
					known, st.Type, st.Shared = true, ts.Type, st.Shared || ts.Shared
				}
			}
		}
		// On which host a backup stands, only a storage that is not shared
		// says: a shared one is read along any host.
		if !known || st.Shared {
			st.Hosts = []string{}
		}
		out = append(out, st)
	}
	slices.SortFunc(out, func(a, b BackupStorage) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Connection), strings.ToLower(b.Connection)),
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Name, b.Name))
	})
	return out, nil
}

// SetStorage keeps what an administrator says about a storage. Only a
// storage the plan lists can be marked: one that holds backups, or that was
// marked before. It changes nothing on the storage itself.
func (s *Service) SetStorage(ctx context.Context, actor events.Actor, conn uuid.UUID, name string, m StorageMarks) (StoragesView, error) {
	if name == "" || len(name) > maxStorageName {
		return StoragesView{}, ErrNoStorage
	}
	w, _ := s.world(ctx)
	var out StoragesView
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := writing(ctx, tx); err != nil {
			return err
		}
		list, err := readStorages(ctx, tx, w)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(list, func(st BackupStorage) bool { return st.ConnectionID == conn && st.Name == name })
		if i < 0 {
			return ErrNoStorage
		}
		before := list[i]
		if (StorageMarks{Offsite: before.Offsite, Immutable: before.Immutable}) != m {
			if _, err := tx.Exec(ctx, `INSERT INTO drp_storages (connection_id, storage, offsite, immutable, updated_by) VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (connection_id, storage) DO UPDATE SET offsite = EXCLUDED.offsite, immutable = EXCLUDED.immutable,
					updated_by = EXCLUDED.updated_by, updated_at = now()`,
				conn, name, m.Offsite, m.Immutable, userID(actor)); err != nil {
				return err
			}
			if err := s.ev.Write(ctx, store.New(tx), events.Event{Actor: actor, SubjectType: "proxmox", SubjectID: conn.String(),
				Action: "drp.storage_updated", Payload: map[string]any{"storage": name, "name": before.Connection,
					"offsite": m.Offsite, "immutable": m.Immutable}}); err != nil {
				return err
			}
		}
		out, err = s.storages(ctx, tx, w)
		return err
	})
	return out, err
}
