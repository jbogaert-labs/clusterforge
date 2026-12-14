package configbackup

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// --- OPNsense via de API -----------------------------------------------

// Firewall is een OPNsense zonder agent.
type Firewall struct {
	ID        uuid.UUID  `json:"id"`
	Name      string     `json:"name"`
	URL       string     `json:"url"`
	VerifyTLS bool       `json:"verify_tls"`
	Enabled   bool       `json:"enabled"`
	TriedAt   *time.Time `json:"tried_at,omitempty"`
	Error     string     `json:"error,omitempty"`
	Versions  int        `json:"versions"`
	LastAt    *time.Time `json:"last_at,omitempty"`
	SeenAt    *time.Time `json:"seen_at,omitempty"`
}

// FirewallInput: Key en Secret leeg bij wijzigen = ongewijzigd laten.
type FirewallInput struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	VerifyTLS bool   `json:"verify_tls"`
	Enabled   bool   `json:"enabled"`
	Key       string `json:"key"`
	Secret    string `json:"secret"`
}

const fwSelect = `SELECT o.id, o.name, o.url, o.verify_tls, o.enabled, o.tried_at, o.error,
	(SELECT count(*) FROM configbackup_versions v WHERE v.opnsense_id = o.id),
	(SELECT max(v.taken_at) FROM configbackup_versions v WHERE v.opnsense_id = o.id),
	(SELECT max(v.seen_at) FROM configbackup_versions v WHERE v.opnsense_id = o.id)
	FROM configbackup_opnsense o`

func (s *Service) scanFirewalls(ctx context.Context, where string, args ...any) ([]Firewall, error) {
	rows, err := s.pool.Query(ctx, fwSelect+" "+where+" ORDER BY lower(o.name)", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Firewall{}
	for rows.Next() {
		var f Firewall
		if err := rows.Scan(&f.ID, &f.Name, &f.URL, &f.VerifyTLS, &f.Enabled, &f.TriedAt, &f.Error, &f.Versions, &f.LastAt, &f.SeenAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Service) Firewalls(ctx context.Context) ([]Firewall, error) { return s.scanFirewalls(ctx, "") }

func (s *Service) firewall(ctx context.Context, id uuid.UUID) (Firewall, error) {
	fs, err := s.scanFirewalls(ctx, "WHERE o.id = $1", id)
	if err != nil {
		return Firewall{}, err
	}
	if len(fs) == 0 {
		return Firewall{}, ErrNotFound
	}
	return fs[0], nil
}

func fwAAD(id uuid.UUID) []byte { return []byte("configbackup-opnsense:" + id.String()) }

// client maakt een client met de bewaarde sleutel.
func (s *Service) client(ctx context.Context, f Firewall) (OPNClient, error) {
	if s.box == nil {
		return nil, ErrNoKey
	}
	var keyID string
	var sealed []byte
	if err := s.pool.QueryRow(ctx, `SELECT key_id, secret FROM configbackup_opnsense WHERE id = $1`, f.ID).Scan(&keyID, &sealed); err != nil {
		return nil, err
	}
	plain, err := s.box.Open(sealed, fwAAD(f.ID), keyID)
	if err != nil {
		return nil, fmt.Errorf("API-sleutel ontsleutelen mislukt: %w", err)
	}
	key, secret, _ := strings.Cut(string(plain), "\n")
	return s.NewOPN(f.URL, f.VerifyTLS, key, secret)
}

func (in *FirewallInput) validate(create bool) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return &FieldError{"geef een naam (hoogstens 80 tekens)"}
	}
	u, err := ValidOPNURL(in.URL)
	if err != nil {
		return err
	}
	in.URL = u.String()
	in.Key, in.Secret = strings.TrimSpace(in.Key), strings.TrimSpace(in.Secret)
	if create && (in.Key == "" || in.Secret == "") {
		return &FieldError{"geef de API-sleutel en het geheim (System → Access → Users → API keys)"}
	}
	if (in.Key == "") != (in.Secret == "") {
		return &FieldError{"geef sleutel en geheim samen"}
	}
	if strings.ContainsAny(in.Key+in.Secret, "\n\r") {
		return &FieldError{"sleutel of geheim ongeldig"}
	}
	return nil
}

// SaveFirewall maakt of wijzigt een OPNsense; met een nieuwe sleutel test
// hij die eerst.
func (s *Service) SaveFirewall(ctx context.Context, actor events.Actor, id *uuid.UUID, in FirewallInput) (Firewall, error) {
	if s.box == nil {
		return Firewall{}, ErrNoKey
	}
	if err := in.validate(id == nil); err != nil {
		return Firewall{}, err
	}
	if in.Key != "" {
		c, err := s.NewOPN(in.URL, in.VerifyTLS, in.Key, in.Secret)
		if err != nil {
			return Firewall{}, err
		}
		tctx, cancel := context.WithTimeout(ctx, opnTimeout)
		defer cancel()
		if err := c.Test(tctx); err != nil {
			return Firewall{}, &FieldError{"verbinding testen mislukt: " + err.Error()}
		}
	}
	fid := uuid.New()
	if id != nil {
		fid = *id
	}
	var sealed []byte
	if in.Key != "" {
		sealed = s.box.Seal([]byte(in.Key+"\n"+in.Secret), fwAAD(fid))
	}
	var err error
	if id == nil {
		_, err = s.pool.Exec(ctx, `INSERT INTO configbackup_opnsense (id, name, url, verify_tls, enabled, key_id, secret) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			fid, in.Name, in.URL, in.VerifyTLS, in.Enabled, s.box.KeyID, sealed)
	} else {
		var tag pgconn.CommandTag
		tag, err = s.pool.Exec(ctx, `UPDATE configbackup_opnsense SET name = $2, url = $3, verify_tls = $4, enabled = $5,
			key_id = CASE WHEN $6::bytea IS NULL THEN key_id ELSE $7 END, secret = coalesce($6::bytea, secret) WHERE id = $1`,
			fid, in.Name, in.URL, in.VerifyTLS, in.Enabled, sealed, s.box.KeyID)
		if err == nil && tag.RowsAffected() == 0 {
			return Firewall{}, ErrNotFound
		}
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return Firewall{}, &FieldError{"die naam bestaat al"}
	}
	if err != nil {
		return Firewall{}, err
	}
	s.event(ctx, actor, "configbackup", fid.String(), "configbackup.opnsense_saved", map[string]any{"name": in.Name, "url": in.URL, "new_key": in.Key != ""})
	return s.firewall(ctx, fid)
}

func (s *Service) DeleteFirewall(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	f, err := s.firewall(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM configbackup_opnsense WHERE id = $1`, id); err != nil {
		return err
	}
	s.event(ctx, actor, "configbackup", id.String(), "configbackup.opnsense_deleted", map[string]any{"name": f.Name, "versions": f.Versions})
	return nil
}

// BackupOPN haalt de config.xml van een OPNsense en bewaart ze.
func (s *Service) BackupOPN(ctx context.Context, actor events.Actor, id uuid.UUID, reason string) (Version, bool, error) {
	f, err := s.firewall(ctx, id)
	if err != nil {
		return Version{}, false, err
	}
	v, isNew, err := s.backupOPN(ctx, f, reason)
	s.markTried(ctx, "configbackup_opnsense", "id", id, f.Name, err)
	if err == nil && isNew {
		s.event(ctx, actor, "configbackup", id.String(), "configbackup.taken", map[string]any{"name": f.Name, "reason": reason, "version": v.ID.String()})
	}
	return v, isNew, err
}

func (s *Service) backupOPN(ctx context.Context, f Firewall, reason string) (Version, bool, error) {
	c, err := s.client(ctx, f)
	if err != nil {
		return Version{}, false, err
	}
	data, err := c.Download(ctx)
	if err != nil {
		return Version{}, false, err
	}
	return s.storeXML(ctx, f.ID, reason, data)
}

func (s *Service) storeXML(ctx context.Context, id uuid.UUID, reason string, data []byte) (Version, bool, error) {
	info, err := ParseOPNConfig(data)
	if err != nil {
		return Version{}, false, err
	}
	// Zelfde inhoud = zelfde config: OPNsense zet bij elke wijziging een
	// nieuwe <revision><time>.
	fp := mac(s.key(), data)
	m := Manifest{OPNsense: &info, Files: []FileEntry{{Path: "/conf/config.xml", Size: len(data), Mode: 0o644, HMAC: fp}}}
	return s.store(ctx, nil, &id, reason, "xml", data, m, fp, 1)
}

// ImportOPN leest een export in (plat of versleuteld met password).
func (s *Service) ImportOPN(ctx context.Context, actor events.Actor, id uuid.UUID, data []byte, password string) (Version, bool, error) {
	if s.box == nil {
		return Version{}, false, ErrNoKey
	}
	f, err := s.firewall(ctx, id)
	if err != nil {
		return Version{}, false, err
	}
	if strings.Contains(string(data[:min(len(data), 200)]), opnEncBegin) {
		if data, err = DecryptOPN(data, password); err != nil {
			return Version{}, false, err
		}
	}
	v, isNew, err := s.storeXML(ctx, id, "ingelezen", data)
	if err == nil && isNew {
		s.event(ctx, actor, "configbackup", id.String(), "configbackup.imported", map[string]any{"name": f.Name, "version": v.ID.String()})
	}
	return v, isNew, err
}

// History is de eigen geschiedenis van OPNsense (/conf/backup).
func (s *Service) History(ctx context.Context, id uuid.UUID) ([]OPNHistoryItem, error) {
	f, err := s.firewall(ctx, id)
	if err != nil {
		return nil, err
	}
	c, err := s.client(ctx, f)
	if err != nil {
		return nil, err
	}
	return c.History(ctx)
}

// --- verschil, bekijken, downloaden -------------------------------------

// Diff vergelijkt versie id met against (leeg = de vorige versie).
type DiffView struct {
	From  *Version   `json:"from,omitempty"`
	To    Version    `json:"to"`
	Files []FileDiff `json:"files"`
}

func (s *Service) Diff(ctx context.Context, id uuid.UUID, against *uuid.UUID) (DiffView, error) {
	to, newFiles, err := s.files(ctx, id)
	if err != nil {
		return DiffView{}, err
	}
	view := DiffView{To: to, Files: []FileDiff{}}
	var fromID uuid.UUID
	if against != nil {
		fromID = *against
	} else {
		err := s.pool.QueryRow(ctx, `SELECT id FROM configbackup_versions
			WHERE ((node_id = $1) OR (opnsense_id = $2)) AND taken_at < $3 ORDER BY taken_at DESC LIMIT 1`,
			to.NodeID, to.OPNID, to.TakenAt).Scan(&fromID)
		if errors.Is(err, pgx.ErrNoRows) {
			// De eerste versie: alles is nieuw.
			view.Files = diffFiles(nil, newFiles)
			return view, nil
		}
		if err != nil {
			return view, err
		}
	}
	from, oldFiles, err := s.files(ctx, fromID)
	if err != nil {
		return view, err
	}
	if !samePtr(from.NodeID, to.NodeID) || !samePtr(from.OPNID, to.OPNID) {
		return view, &FieldError{"vergelijk alleen versies van dezelfde node of firewall"}
	}
	view.From = &from
	view.Files = diffFiles(oldFiles, newFiles)
	return view, nil
}

func samePtr(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// FileView is één bestand om te tonen, gemaskeerd.
type FileView struct {
	FileEntry
	Text string `json:"text,omitempty"`
	Note string `json:"note,omitempty"`
}

func (s *Service) File(ctx context.Context, id uuid.UUID, p string) (FileView, error) {
	_, fs, err := s.files(ctx, id)
	if err != nil {
		return FileView{}, err
	}
	i := slices.IndexFunc(fs, func(f file) bool { return f.Path == p })
	if i < 0 {
		return FileView{}, ErrNotFound
	}
	f := fs[i]
	v := FileView{FileEntry: f.FileEntry}
	switch {
	case f.Secret:
		v.Note = "geheim: inhoud niet getoond (download de versie om het te zien)"
	case f.Link != "":
		v.Note = "koppeling naar " + f.Link
	case binary(f.Data):
		v.Note = "binair bestand"
	default:
		v.Text = Mask(string(f.Data))
	}
	return v, nil
}

// Download geeft de inhoud van een versie: de tar.gz, de config.xml, of
// die versleuteld zoals OPNsense hem zelf maakt (password niet leeg).
func (s *Service) Download(ctx context.Context, actor events.Actor, id uuid.UUID, password string) (string, string, []byte, error) {
	v, plain, err := s.open(ctx, id)
	if err != nil {
		return "", "", nil, err
	}
	name, host := "", ""
	if v.NodeID != nil {
		_ = s.pool.QueryRow(ctx, `SELECT hostname FROM nodes WHERE id = $1`, *v.NodeID).Scan(&host)
	} else if v.OPNID != nil {
		_ = s.pool.QueryRow(ctx, `SELECT name FROM configbackup_opnsense WHERE id = $1`, *v.OPNID).Scan(&host)
		if v.Manifest.OPNsense != nil && v.Manifest.OPNsense.Hostname != "" {
			host = v.Manifest.OPNsense.Hostname
		}
	}
	host = safeName(host)
	stamp := v.TakenAt.UTC().Format("20060102150405")
	ctype := "application/gzip"
	if v.Format == "xml" {
		name, ctype = fmt.Sprintf("config-%s-%s.xml", host, stamp), "application/xml"
		if password != "" {
			if plain, err = EncryptOPN(plain, password); err != nil {
				return "", "", nil, err
			}
		}
	} else {
		name = fmt.Sprintf("config-%s-%s.tar.gz", host, stamp)
	}
	s.event(ctx, actor, "configbackup", id.String(), "configbackup.downloaded", map[string]any{"version": id.String(), "name": host, "encrypted": password != ""})
	return name, ctype, plain, nil
}

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '_' {
			return r
		}
		return '-'
	}, s)
	if s == "" {
		return "node"
	}
	return s
}

// --- terugzetten --------------------------------------------------------

// RestoreResult is de uitkomst van terugzetten.
type RestoreResult struct {
	// Before is de versie van vlak ervoor (om ongedaan te maken).
	Before   *Version                  `json:"before,omitempty"`
	Restored []protocol.ConfigRestored `json:"restored,omitempty"`
	Message  string                    `json:"message,omitempty"`
}

// RestoreNode zet de gekozen bestanden van een versie terug op zijn node.
// Eerst een back-up van wat er nu staat.
func (s *Service) RestoreNode(ctx context.Context, actor events.Actor, id uuid.UUID, paths []string) (RestoreResult, error) {
	v, fs, err := s.files(ctx, id)
	if err != nil {
		return RestoreResult{}, err
	}
	if v.NodeID == nil {
		return RestoreResult{}, &FieldError{"dit is een OPNsense-versie; zet die terug via de API of de webinterface"}
	}
	if len(paths) == 0 {
		return RestoreResult{}, &FieldError{"kies de bestanden die terug moeten"}
	}
	var pick []protocol.ConfigFile
	for _, p := range paths {
		i := slices.IndexFunc(fs, func(f file) bool { return f.Path == p })
		if i < 0 {
			return RestoreResult{}, &FieldError{p + " staat niet in deze versie"}
		}
		f := fs[i]
		pick = append(pick, protocol.ConfigFile{Path: f.Path, Mode: f.Mode, UID: f.UID, GID: f.GID, Link: f.Link, Data: f.Data})
	}
	n, err := s.node(ctx, *v.NodeID)
	if err != nil {
		return RestoreResult{}, err
	}
	if !n.Supported {
		return RestoreResult{}, &FieldError{n.Hostname + ": " + n.Why}
	}
	var res RestoreResult
	before, _, err := s.collect(ctx, n, "vóór terugzetten")
	if err != nil {
		return res, fmt.Errorf("eerst een back-up van wat er nu staat lukte niet, dus niets teruggezet: %w", err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE configbackup_versions SET pinned = true, note = CASE WHEN note = '' THEN $2 ELSE note END WHERE id = $1`,
		before.ID, "stand vóór terugzetten van "+v.TakenAt.Local().Format("2006-01-02 15:04")); err != nil {
		return res, err
	}
	before.Pinned = true
	res.Before = &before
	cctx, cancel := context.WithTimeout(ctx, protocol.ConfigBackupTimeout)
	defer cancel()
	ans, err := s.bus.ConfigBackup(cctx, n.ID, protocol.ConfigBackupRequest{Op: protocol.ConfigBackupOpRestore, Files: pick})
	if err == nil && ans.Error != "" {
		err = errors.New(ans.Error)
	}
	failed := 0
	for _, r := range ans.Restored {
		if r.Error != "" {
			failed++
		}
	}
	s.event(ctx, actor, "node", n.ID.String(), "configbackup.restored", map[string]any{
		"hostname": n.Hostname, "version": id.String(), "taken_at": v.TakenAt, "paths": paths, "failed": failed, "before": before.ID.String(),
		"error": errString(err)})
	if err != nil {
		return res, err
	}
	res.Restored = ans.Restored
	res.Message = restoreHint(paths)
	return res, nil
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// restoreHint zegt wat er nog moet gebeuren voor de bestanden gelden.
func restoreHint(paths []string) string {
	var hints []string
	for _, p := range paths {
		switch {
		case strings.HasPrefix(p, "/etc/network/"):
			hints = append(hints, "netwerk: geldt na ifreload -a of een herstart")
		case strings.HasPrefix(p, "/etc/pve/"):
			hints = append(hints, "/etc/pve geldt meteen in heel het Proxmox-cluster")
		case strings.HasPrefix(p, "/etc/keepalived/"):
			hints = append(hints, "keepalived: herladen nodig")
		case strings.HasPrefix(p, "/etc/haproxy/"), strings.HasPrefix(p, "/etc/nginx/"):
			hints = append(hints, path.Base(path.Dir(p))+": herladen nodig")
		case strings.HasPrefix(p, "/etc/ssh/"):
			hints = append(hints, "ssh: herladen nodig")
		}
	}
	slices.Sort(hints)
	return strings.Join(slices.Compact(hints), "; ")
}

// RestoreOPNHistory zet een versie terug die nog in de eigen
// geschiedenis van OPNsense staat (revert_backup), en herstart eventueel.
func (s *Service) RestoreOPNHistory(ctx context.Context, actor events.Actor, id uuid.UUID, reboot bool) (RestoreResult, error) {
	v, err := s.Version(ctx, id)
	if err != nil {
		return RestoreResult{}, err
	}
	if v.OPNID == nil || v.Manifest.OPNsense == nil {
		return RestoreResult{}, &FieldError{"dit is geen OPNsense-versie"}
	}
	f, err := s.firewall(ctx, *v.OPNID)
	if err != nil {
		return RestoreResult{}, err
	}
	c, err := s.client(ctx, f)
	if err != nil {
		return RestoreResult{}, err
	}
	items, err := c.History(ctx)
	if err != nil {
		return RestoreResult{}, err
	}
	rt := v.Manifest.OPNsense.RevisionTime
	hid := ""
	for _, it := range items {
		if rt != "" && (it.Time == rt || it.ID == "config-"+rt+".xml") {
			hid = it.ID
			break
		}
	}
	if hid == "" {
		return RestoreResult{}, &FieldError{"deze versie staat niet (meer) in de geschiedenis van OPNsense; zet ze volledig terug via de webinterface"}
	}
	var res RestoreResult
	if before, _, err := s.backupOPN(ctx, f, "vóór terugzetten"); err == nil {
		_, _ = s.pool.Exec(ctx, `UPDATE configbackup_versions SET pinned = true WHERE id = $1`, before.ID)
		res.Before = &before
	}
	err = c.Revert(ctx, hid)
	if err == nil && reboot {
		err = c.Reboot(ctx)
	}
	s.event(ctx, actor, "configbackup", f.ID.String(), "configbackup.restored", map[string]any{"name": f.Name, "version": id.String(), "via": "api", "reboot": reboot, "error": errString(err)})
	if err != nil {
		return res, err
	}
	res.Message = "OPNsense zette de versie terug"
	if reboot {
		res.Message += " en herstart"
	}
	return res, nil
}

// RestoreOPNWeb zet een versie volledig terug via de webinterface van
// OPNsense (gebruiker + wachtwoord, met TOTP de code voor het wachtwoord
// zoals in OPNsense zelf). Het wachtwoord wordt niet bewaard.
func (s *Service) RestoreOPNWeb(ctx context.Context, actor events.Actor, id uuid.UUID, user, password string, reboot bool) (RestoreResult, error) {
	if strings.TrimSpace(user) == "" || password == "" {
		return RestoreResult{}, &FieldError{"geef de gebruiker en het wachtwoord van de webinterface van OPNsense"}
	}
	v, plain, err := s.open(ctx, id)
	if err != nil {
		return RestoreResult{}, err
	}
	if v.OPNID == nil {
		return RestoreResult{}, &FieldError{"dit is geen OPNsense-versie"}
	}
	f, err := s.firewall(ctx, *v.OPNID)
	if err != nil {
		return RestoreResult{}, err
	}
	var res RestoreResult
	if before, _, err := s.backupOPN(ctx, f, "vóór terugzetten"); err == nil {
		_, _ = s.pool.Exec(ctx, `UPDATE configbackup_versions SET pinned = true WHERE id = $1`, before.ID)
		res.Before = &before
	}
	msg, err := WebRestore(ctx, f.URL, f.VerifyTLS, user, password, plain, reboot)
	s.event(ctx, actor, "configbackup", f.ID.String(), "configbackup.restored", map[string]any{"name": f.Name, "version": id.String(), "via": "web", "reboot": reboot, "error": errString(err)})
	if err != nil {
		return res, err
	}
	res.Message = msg
	return res, nil
}

// Overview is alles voor de pagina.
type Overview struct {
	Settings  Settings   `json:"settings"`
	Nodes     []Node     `json:"nodes"`
	Firewalls []Firewall `json:"firewalls"`
	HasKey    bool       `json:"has_key"`
}

func (s *Service) Overview(ctx context.Context) (Overview, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return Overview{}, err
	}
	ns, err := s.Nodes(ctx)
	if err != nil {
		return Overview{}, err
	}
	fs, err := s.Firewalls(ctx)
	if err != nil {
		return Overview{}, err
	}
	return Overview{Settings: st, Nodes: ns, Firewalls: fs, HasKey: s.box != nil}, nil
}
