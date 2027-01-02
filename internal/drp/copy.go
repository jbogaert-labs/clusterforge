package drp

import (
	"cmp"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/risk"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// A backup server elsewhere fetches the backups itself.
//
// The copy off-site is made by a Proxmox Backup Server on another site that
// pulls: it signs in on the backup server here with a token that can only
// read, and takes what the plan says goes along. No server here gets a way
// in to the server elsewhere, so nothing here can delete the copy. That is
// also why ClusterForge does not manage that server: it writes a script an
// administrator runs there, and keeps the settings of that script per
// storage. The script holds no secret: it asks for the secret of the token
// when it runs. Keeping the settings and writing the script change nothing
// on a backup server, a storage or a job.

// ErrNoCopy: nobody set up a copy of that storage.
var ErrNoCopy = errors.New("voor deze opslag is geen kopie buitenshuis ingesteld")

// The bounds of what a copy keeps: so many backups per day, week or month
// at most.
const MaxCopyKeep = 999

// Copy is how a backup server elsewhere fetches the backups of one storage
// here. Nothing in it is a secret.
type Copy struct {
	// Host is the address on which the server elsewhere reaches the backup
	// server here, and Port its port; zero is the usual one, 8007.
	Host string `json:"host"`
	Port int    `json:"port"`
	// Fingerprint is that of the certificate of the backup server here;
	// empty when a public authority signed it.
	Fingerprint string `json:"fingerprint"`
	// Datastore and Namespace are where the storage keeps its backups on
	// the backup server here; an empty namespace is the root.
	Datastore string `json:"datastore"`
	Namespace string `json:"namespace"`
	// AuthID names the token the server elsewhere reads with, such as
	// offsite@pbs!pull. Its secret is never kept.
	AuthID string `json:"auth_id"`
	// TargetDatastore and TargetNamespace are where the server elsewhere
	// keeps the copy. The namespace is the copy's own, so that pruning the
	// copy never touches another backup in that datastore.
	TargetDatastore string `json:"target_datastore"`
	TargetNamespace string `json:"target_namespace"`
	// SyncAt is when the server elsewhere fetches, every day: HH:MM by its
	// own clock.
	SyncAt string `json:"sync_at"`
	// How many backups of a guest the server elsewhere keeps: one per day,
	// per week and per month. Zero leaves that rule out.
	KeepDaily   int `json:"keep_daily"`
	KeepWeekly  int `json:"keep_weekly"`
	KeepMonthly int `json:"keep_monthly"`
	// RateKbit is how fast it fetches at most, in kbit/s; zero is no limit.
	RateKbit int `json:"rate_kbit"`
}

// copyProposal is what the plan proposes for a copy nobody set up yet. What
// only the administrator knows stays empty.
var copyProposal = Copy{AuthID: "cf-offsite@pbs!pull", TargetNamespace: "clusterforge", SyncAt: "05:00", KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6}

var (
	copyDNSName     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)
	copyFingerprint = regexp.MustCompile(`^([0-9a-f]{2}:){31}[0-9a-f]{2}$`)
	copyDatastore   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{2,31}$`)
	copyNamespace   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,31}(/[A-Za-z0-9_][A-Za-z0-9._-]{0,31}){0,6}$`)
	copyOwnSpace    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,31}$`)
	copyAuthID      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}@[A-Za-z0-9][A-Za-z0-9_.-]{0,31}![A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	copyTime        = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	// A storage as Proxmox names it. Its name becomes part of the names on
	// the server elsewhere and of the script.
	copyStorage = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,99}$`)
)

// check tidies what was typed and says what is wrong with it. Every value
// ends up in a script that runs as root, so nothing passes that is not a
// plain name, address or number.
func (c *Copy) check() error {
	c.Host = strings.TrimSpace(c.Host)
	c.Fingerprint = strings.ToLower(strings.TrimSpace(c.Fingerprint))
	c.Datastore, c.Namespace = strings.TrimSpace(c.Datastore), strings.Trim(strings.TrimSpace(c.Namespace), "/")
	c.AuthID = strings.TrimSpace(c.AuthID)
	c.TargetDatastore, c.TargetNamespace = strings.TrimSpace(c.TargetDatastore), strings.TrimSpace(c.TargetNamespace)
	c.SyncAt = strings.TrimSpace(c.SyncAt)
	switch {
	case len(c.Host) > 253 || (net.ParseIP(c.Host) == nil && !copyDNSName.MatchString(c.Host)):
		return &FieldError{"geef het adres op waarop de server elders de back-upserver hier bereikt: een naam of een IP-adres, zonder https en zonder poort"}
	case c.Port < 0 || c.Port > 65535:
		return &FieldError{"de poort ligt tussen 1 en 65535; 0 is de gewone poort 8007"}
	case c.Fingerprint != "" && !copyFingerprint.MatchString(c.Fingerprint):
		return &FieldError{"de vingerafdruk van het certificaat bestaat uit 32 paren van twee tekens met dubbelepunten ertussen; laat ze leeg als een publieke autoriteit het certificaat tekende"}
	case !copyDatastore.MatchString(c.Datastore):
		return &FieldError{"geef de naam van de datastore op de back-upserver hier op: 3 tot 32 letters, cijfers, punten, - en _"}
	case c.Namespace != "" && !copyNamespace.MatchString(c.Namespace):
		return &FieldError{"de namespace op de back-upserver hier bestaat uit namen met letters, cijfers, punten, - en _, met / ertussen; laat ze leeg voor de bovenste"}
	case !copyAuthID.MatchString(c.AuthID):
		return &FieldError{"geef het token op waarmee de server elders leest, zoals cf-offsite@pbs!pull"}
	case !copyDatastore.MatchString(c.TargetDatastore):
		return &FieldError{"geef de naam van de datastore op de back-upserver elders op: 3 tot 32 letters, cijfers, punten, - en _"}
	case !copyOwnSpace.MatchString(c.TargetNamespace):
		return &FieldError{"geef de kopie een eigen namespace op de back-upserver elders: één naam van letters, cijfers, punten, - en _"}
	case !copyTime.MatchString(c.SyncAt):
		return &FieldError{"geef het uur van de dagelijkse kopie op als uu:mm, zoals 05:00"}
	case c.KeepDaily < 0 || c.KeepDaily > MaxCopyKeep || c.KeepWeekly < 0 || c.KeepWeekly > MaxCopyKeep || c.KeepMonthly < 0 || c.KeepMonthly > MaxCopyKeep:
		return &FieldError{"de kopie bewaart per dag, per week en per maand 0 tot 999 back-ups"}
	case c.KeepDaily+c.KeepWeekly+c.KeepMonthly == 0:
		return &FieldError{"bewaar minstens één back-up per dag, per week of per maand: zonder termijn groeit de kopie zonder einde"}
	case c.RateKbit != 0 && (c.RateKbit < MinUploadKbit || c.RateKbit > MaxUploadKbit):
		return &FieldError{"de limiet voor de kopie ligt tussen 0,1 Mbit/s en 100 Gbit/s; 0 is geen limiet"}
	}
	return nil
}

// CopySource is a storage on a backup server here, with how a backup server
// elsewhere fetches its backups.
type CopySource struct {
	ConnectionID uuid.UUID `json:"connection_id"`
	Connection   string    `json:"connection"`
	Storage      string    `json:"storage"`
	// Backups counts the backups that go along from it: the newest one of
	// every node of an app that goes along, and of every guest outside the
	// plan when those go along.
	Backups int `json:"backups"`
	// Name is what the script calls the remote on the server elsewhere;
	// its three jobs carry that name with -sync, -prune and -verify.
	Name string `json:"name"`
	// Copy is nil while nobody set the copy up.
	Copy *Copy `json:"copy"`
}

// CopiesView is what the card of the backup server elsewhere shows.
type CopiesView struct {
	Sources []CopySource `json:"sources"`
	// Proposal holds the values the plan proposes for a copy that is not
	// set up yet; what only an administrator knows is empty.
	Proposal Copy `json:"proposal"`
	// The bounds of a copy.
	MaxKeep     int `json:"max_keep"`
	MinRateKbit int `json:"min_rate_kbit"`
	MaxRateKbit int `json:"max_rate_kbit"`
}

// copyName is the name of the remote a copy gets on the server elsewhere.
// It does not change when the storage or its connection is renamed here,
// so running the script again updates what it made before, and two
// storages with one name get two names.
func copyName(conn uuid.UUID, storage string) string {
	sum := sha256.Sum256([]byte(conn.String() + "/" + storage))
	return "cf-" + storage[:min(len(storage), 14)] + "-" + hex.EncodeToString(sum[:3])
}

// Copies gives the storages on a backup server here with how a backup
// server elsewhere fetches from each.
func (s *Service) Copies(ctx context.Context) (CopiesView, error) {
	w, _ := s.world(ctx)
	return s.copies(ctx, s.pool, w)
}

func (s *Service) copies(ctx context.Context, q querier, w *risk.WhatIfWorld) (CopiesView, error) {
	apps, err := s.plan(ctx, q, w)
	if err != nil {
		return CopiesView{}, err
	}
	f, err := readFacts(ctx, q)
	if err != nil {
		return CopiesView{}, err
	}
	set, err := readOffsiteSettings(ctx, q)
	if err != nil {
		return CopiesView{}, err
	}
	sources, err := readCopySources(ctx, q, apps, f, set)
	if err != nil {
		return CopiesView{}, err
	}
	return CopiesView{Sources: sources, Proposal: copyProposal, MaxKeep: MaxCopyKeep, MinRateKbit: MinUploadKbit, MaxRateKbit: MaxUploadKbit}, nil
}

// readCopySources reads the storages on a backup server here that do not
// stand off-site themselves, and the copies that were set up, with how many
// backups go along from each.
func readCopySources(ctx context.Context, q querier, apps []App, f Facts, set OffsiteSettings) ([]CopySource, error) {
	by := map[storageKey]*CopySource{}
	get := func(conn uuid.UUID, connName, name string) *CopySource {
		k := storageKey{conn, name}
		if by[k] == nil {
			by[k] = &CopySource{ConnectionID: conn, Connection: connName, Storage: name}
		}
		return by[k]
	}
	var (
		conn           uuid.UUID
		connName, name string
	)
	rows, err := q.Query(ctx, `SELECT DISTINCT b.connection_id, c.name, b.storage
		FROM proxmox_backups b
		JOIN proxmox_connections c ON c.id = b.connection_id
		LEFT JOIN drp_storages s ON s.connection_id = b.connection_id AND s.storage = b.storage
		WHERE b.volid ~ $1 AND NOT coalesce(s.offsite, false)`, serverArchive)
	if err != nil {
		return nil, err
	}
	if _, err := pgx.ForEachRow(rows, []any{&conn, &connName, &name}, func() error {
		get(conn, connName, name)
		return nil
	}); err != nil {
		return nil, err
	}

	// A copy that was set up stays in the list when its storage holds
	// nothing to fetch any more, so that it can still be read and removed.
	rows, err = q.Query(ctx, `SELECT k.connection_id, c.name, k.storage, k.host, k.port, k.fingerprint, k.datastore, k.namespace, k.auth_id,
			k.target_datastore, k.target_namespace, k.sync_at, k.keep_daily, k.keep_weekly, k.keep_monthly, k.rate_kbit
		FROM drp_offsite_copies k JOIN proxmox_connections c ON c.id = k.connection_id`)
	if err != nil {
		return nil, err
	}
	var c Copy
	if _, err := pgx.ForEachRow(rows, []any{&conn, &connName, &name, &c.Host, &c.Port, &c.Fingerprint, &c.Datastore, &c.Namespace, &c.AuthID,
		&c.TargetDatastore, &c.TargetNamespace, &c.SyncAt, &c.KeepDaily, &c.KeepWeekly, &c.KeepMonthly, &c.RateKbit}, func() error {
		kept := c
		get(conn, connName, name).Copy = &kept
		return nil
	}); err != nil {
		return nil, err
	}

	// What goes along from each: the backup the card of the choice counts.
	for _, a := range apps {
		if f.LeftOut[a.Key] {
			continue
		}
		for _, n := range a.Nodes {
			if b, _ := source(f.Nodes[n.ID]); b != nil {
				if src := by[storageKey{b.Conn, b.Storage}]; src != nil {
					src.Backups++
				}
			}
		}
	}
	if set.Others {
		_, perStorage, err := readOthers(ctx, q, apps)
		if err != nil {
			return nil, err
		}
		for k, guests := range perStorage {
			if src := by[k]; src != nil {
				src.Backups += guests
			}
		}
	}

	out := make([]CopySource, 0, len(by))
	for _, src := range by {
		// A name Proxmox would not give a storage cannot go into a script.
		if !copyStorage.MatchString(src.Storage) {
			continue
		}
		src.Name = copyName(src.ConnectionID, src.Storage)
		out = append(out, *src)
	}
	slices.SortFunc(out, func(a, b CopySource) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Connection), strings.ToLower(b.Connection)),
			cmp.Compare(strings.ToLower(a.Storage), strings.ToLower(b.Storage)), cmp.Compare(a.Storage, b.Storage),
			cmp.Compare(a.ConnectionID.String(), b.ConnectionID.String()))
	})
	return out, nil
}

// findCopySource finds a storage in the list.
func findCopySource(list []CopySource, conn uuid.UUID, storage string) (CopySource, bool) {
	i := slices.IndexFunc(list, func(src CopySource) bool { return src.ConnectionID == conn && src.Storage == storage })
	if i < 0 {
		return CopySource{}, false
	}
	return list[i], true
}

// SetCopy keeps how a backup server elsewhere fetches the backups of a
// storage here. Only a storage the list holds can be set up. It changes
// nothing on a backup server, a storage or a job: the script does that, on
// the server elsewhere, when an administrator runs it there.
func (s *Service) SetCopy(ctx context.Context, actor events.Actor, conn uuid.UUID, storage string, c Copy) (CopiesView, error) {
	if err := c.check(); err != nil {
		return CopiesView{}, err
	}
	w, _ := s.world(ctx)
	var out CopiesView
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := writing(ctx, tx); err != nil {
			return err
		}
		before, err := s.copies(ctx, tx, w)
		if err != nil {
			return err
		}
		src, ok := findCopySource(before.Sources, conn, storage)
		if !ok {
			return ErrNoStorage
		}
		if src.Copy != nil && *src.Copy == c {
			out = before
			return nil
		}
		for _, other := range before.Sources {
			if other.Copy != nil && (other.ConnectionID != conn || other.Storage != storage) &&
				other.Copy.TargetDatastore == c.TargetDatastore && other.Copy.TargetNamespace == c.TargetNamespace {
				return &FieldError{"de kopie van een andere opslag gebruikt die namespace in die datastore al; geef deze kopie een eigen namespace"}
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO drp_offsite_copies (connection_id, storage, host, port, fingerprint, datastore, namespace, auth_id,
				target_datastore, target_namespace, sync_at, keep_daily, keep_weekly, keep_monthly, rate_kbit, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
			ON CONFLICT (connection_id, storage) DO UPDATE SET host = EXCLUDED.host, port = EXCLUDED.port, fingerprint = EXCLUDED.fingerprint,
				datastore = EXCLUDED.datastore, namespace = EXCLUDED.namespace, auth_id = EXCLUDED.auth_id,
				target_datastore = EXCLUDED.target_datastore, target_namespace = EXCLUDED.target_namespace, sync_at = EXCLUDED.sync_at,
				keep_daily = EXCLUDED.keep_daily, keep_weekly = EXCLUDED.keep_weekly, keep_monthly = EXCLUDED.keep_monthly,
				rate_kbit = EXCLUDED.rate_kbit, updated_by = EXCLUDED.updated_by, updated_at = now()`,
			conn, storage, c.Host, c.Port, c.Fingerprint, c.Datastore, c.Namespace, c.AuthID, c.TargetDatastore, c.TargetNamespace,
			c.SyncAt, c.KeepDaily, c.KeepWeekly, c.KeepMonthly, c.RateKbit, userID(actor)); err != nil {
			return err
		}
		if err := s.ev.Write(ctx, store.New(tx), events.Event{Actor: actor, SubjectType: "proxmox", SubjectID: conn.String(),
			Action: "drp.offsite_copy_updated", Payload: map[string]any{"storage": storage, "name": src.Connection, "host": c.Host,
				"datastore": c.Datastore, "target_datastore": c.TargetDatastore, "target_namespace": c.TargetNamespace, "sync_at": c.SyncAt,
				"keep_daily": c.KeepDaily, "keep_weekly": c.KeepWeekly, "keep_monthly": c.KeepMonthly, "first": src.Copy == nil}}); err != nil {
			return err
		}
		out, err = s.copies(ctx, tx, w)
		return err
	})
	return out, err
}

// RemoveCopy forgets how a backup server elsewhere fetches the backups of a
// storage. It changes nothing on that server: what the script made there
// stays until an administrator removes it there.
func (s *Service) RemoveCopy(ctx context.Context, actor events.Actor, conn uuid.UUID, storage string) (CopiesView, error) {
	w, _ := s.world(ctx)
	var out CopiesView
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := writing(ctx, tx); err != nil {
			return err
		}
		before, err := s.copies(ctx, tx, w)
		if err != nil {
			return err
		}
		src, ok := findCopySource(before.Sources, conn, storage)
		if !ok || src.Copy == nil {
			return ErrNoCopy
		}
		var tag pgconn.CommandTag
		if tag, err = tx.Exec(ctx, `DELETE FROM drp_offsite_copies WHERE connection_id = $1 AND storage = $2`, conn, storage); err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			if err := s.ev.Write(ctx, store.New(tx), events.Event{Actor: actor, SubjectType: "proxmox", SubjectID: conn.String(),
				Action: "drp.offsite_copy_removed", Payload: map[string]any{"storage": storage, "name": src.Connection}}); err != nil {
				return err
			}
		}
		out, err = s.copies(ctx, tx, w)
		return err
	})
	return out, err
}

// How the sync job of a copy chooses.
const (
	// CopyAll: everything in the namespace goes along.
	CopyAll = "all"
	// CopyExcept: everything but the groups that are named.
	CopyExcept = "except"
	// CopyOnly: just the groups that are named.
	CopyOnly = "only"
)

// copyFilter works out which backup groups the sync job names. When the
// guests outside the plan go along, everything goes but the nodes of the
// apps that were left out; when they stay, only the nodes of the apps that
// go along are named. groups holds, per node, its backup groups on a backup
// server: ct/101, vm/120. The answer is sorted by the number of the guest.
func copyFilter(apps []App, leftOut map[string]bool, others bool, groups map[uuid.UUID][]string) (string, []string) {
	var out []string
	for _, a := range apps {
		// With the guests outside the plan the job names who stays behind,
		// without them who goes along.
		if named := leftOut[a.Key] == others; !named {
			continue
		}
		for _, n := range a.Nodes {
			out = append(out, groups[n.ID]...)
		}
	}
	number := func(group string) int {
		_, id, _ := strings.Cut(group, "/")
		n, _ := strconv.Atoi(id)
		return n
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(cmp.Compare(number(a), number(b)), cmp.Compare(a, b)) })
	out = slices.Compact(out)
	switch {
	case !others:
		return CopyOnly, out
	case len(out) == 0:
		return CopyAll, nil
	}
	return CopyExcept, out
}

// readGroups reads the backup groups of the nodes on a Proxmox connection:
// vm/<id> for a VM and ct/<id> for a container, as a backup server names
// them. The kind comes from the backups of the guest on a backup server; a
// guest without one gets both, and naming a group that is not there does
// no harm.
func readGroups(ctx context.Context, q querier, conn uuid.UUID) (map[uuid.UUID][]string, error) {
	rows, err := q.Query(ctx, `SELECT n.id, n.pve_vmid,
			coalesce(array_agg(DISTINCT substring(b.volid from $2)) FILTER (WHERE b.volid ~ $2), '{}')
		FROM nodes n
		LEFT JOIN proxmox_backups b ON b.connection_id = n.proxmox_id AND b.vmid = n.pve_vmid
		WHERE n.proxmox_id = $1 AND n.lifecycle <> 'decommissioned'
		GROUP BY n.id, n.pve_vmid`, conn, serverArchive)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID][]string{}
	var (
		id    uuid.UUID
		vmid  int
		kinds []string
	)
	_, err = pgx.ForEachRow(rows, []any{&id, &vmid, &kinds}, func() error {
		if len(kinds) == 0 {
			kinds = []string{"ct", "vm"}
		}
		for _, kind := range kinds {
			out[id] = append(out[id], kind+"/"+strconv.Itoa(vmid))
		}
		return nil
	})
	return out, err
}

// Script is the script for the backup server elsewhere.
type Script struct {
	// File is the name to keep it under.
	File string
	Text string
}

//go:embed offsite_copy.sh
var copyScript string

// shQuote writes a value as one word for a shell.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// copyRate writes a limit in kbit/s as a backup server reads it: in
// kilobytes per second.
func copyRate(kbit int) string {
	if kbit <= 0 {
		return ""
	}
	return strconv.Itoa(max(kbit/8, 1)) + "KB"
}

// BuildCopyScript writes the script that sets up the copy of a storage on
// the backup server elsewhere. mode and groups say which backup groups the
// sync job takes, see copyFilter.
func BuildCopyScript(src CopySource, c Copy, mode string, groups []string) Script {
	port := ""
	if c.Port != 0 {
		port = strconv.Itoa(c.Port)
	}
	var b strings.Builder
	line := func(name, value string) { fmt.Fprintf(&b, "%s=%s\n", name, shQuote(value)) }
	b.WriteString("# The storage here, and the name of the remote on this server.\n")
	line("storage", src.Storage)
	line("remote", src.Name)
	b.WriteString("# Where this server finds the backup server it fetches from.\n")
	line("host", c.Host)
	line("port", port)
	line("fingerprint", c.Fingerprint)
	line("auth_id", c.AuthID)
	line("source_store", c.Datastore)
	line("source_ns", c.Namespace)
	b.WriteString("# Where this server keeps the copy, when it fetches and how fast at most.\n")
	line("store", c.TargetDatastore)
	line("ns", c.TargetNamespace)
	line("schedule", c.SyncAt)
	line("rate_in", copyRate(c.RateKbit))
	b.WriteString("# How many daily, weekly and monthly backups of a guest the copy keeps.\n")
	line("keep_daily", strconv.Itoa(c.KeepDaily))
	line("keep_weekly", strconv.Itoa(c.KeepWeekly))
	line("keep_monthly", strconv.Itoa(c.KeepMonthly))
	switch mode {
	case CopyExcept:
		b.WriteString("# Everything in the namespace goes along, but not these guests.\n")
	case CopyOnly:
		b.WriteString("# Only these guests go along.\n")
	default:
		b.WriteString("# Everything in the namespace goes along.\n")
	}
	b.WriteString("groups=(")
	for i, g := range groups {
		if i > 0 {
			b.WriteString("\n    ")
		}
		if mode == CopyExcept {
			g = "exclude:group:" + g
		} else {
			g = "group:" + g
		}
		b.WriteString(shQuote(g))
	}
	b.WriteString(")")
	file := "cf-offsite-" + src.Storage + ".sh"
	text := strings.Replace(copyScript, "# @SETTINGS@", b.String(), 1)
	return Script{File: file, Text: strings.Replace(text, "@FILE@", file, 1)}
}

// CopyScript writes the script for the backup server elsewhere that sets up
// the copy of a storage, from the settings that were kept and the choice of
// what goes along as it is now.
func (s *Service) CopyScript(ctx context.Context, conn uuid.UUID, storage string) (Script, error) {
	w, _ := s.world(ctx)
	var out Script
	// One moment for everything that is read: the settings, the choice and
	// the guests belong together.
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		apps, err := s.plan(ctx, tx, w)
		if err != nil {
			return err
		}
		f, err := readFacts(ctx, tx)
		if err != nil {
			return err
		}
		set, err := readOffsiteSettings(ctx, tx)
		if err != nil {
			return err
		}
		sources, err := readCopySources(ctx, tx, apps, f, set)
		if err != nil {
			return err
		}
		src, ok := findCopySource(sources, conn, storage)
		if !ok {
			return ErrNoStorage
		}
		if src.Copy == nil {
			return ErrNoCopy
		}
		groups, err := readGroups(ctx, tx, conn)
		if err != nil {
			return err
		}
		mode, named := copyFilter(apps, f.LeftOut, set.Others, groups)
		if mode == CopyOnly && len(named) == 0 {
			return &FieldError{"van deze opslag gaat niets mee: geen enkele app die meegaat heeft een node in deze Proxmox-koppeling"}
		}
		out = BuildCopyScript(src, *src.Copy, mode, named)
		return nil
	})
	return out, err
}
