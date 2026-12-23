// Package modlab is de plugin ModLab (Jonas 13/12): ModLab (repo
// game-modding) op één standalone host, met de template modlab. Dit pakket
// beheert de geheimen uit de .env van ModLab, zoals FREESOUND_API_KEY of het
// SMB-wachtwoord naar de game-pc:
//
//   - versleuteld met de masterkey in modlab_secrets; terug komen alleen de
//     naam en de laatste 4 tekens, nooit de waarde;
//   - op de host als /etc/cf-modlab/secrets.env (root, 0600), met een
//     filestap van de agent (die logt nooit de inhoud) en daarna
//     modlab-ctl.sh restart-if-changed;
//   - een lus zet ze elke 10 minuten opnieuw neer als de host ze mist (een
//     nieuwe of herstelde host), zonder herstart als er niets verandert.
//
// Een event zegt alleen welke naam veranderde. Updates, kopie vooraf en
// terugzetten doet de template zelf (modlab-ctl.sh).
package modlab

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/deploy"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Plugin is de sleutel in de catalogus; Template de clustertemplate.
const (
	Plugin   = "modlab"
	Template = "modlab"
)

// SecretsPath is waar de geheimen op de host staan.
const SecretsPath = "/etc/cf-modlab/secrets.env"

// Ctl is het script van de template.
const Ctl = "/usr/local/lib/clusterforge/modlab-ctl.sh"

// MaxValue is de langste waarde van een geheim.
const MaxValue = 4096

var (
	ErrNotFound = errors.New("geen ModLab-cluster met die id")
	nameRe      = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	// reserved zet de template zelf; een geheim met die naam zou ze stil
	// overschrijven.
	reserved = []string{"MODLAB_DATA", "MODLAB_IMAGE", "MODLAB_DATA_DIR", "PATH", "HOME"}
)

// InputError is een fout in wat de gebruiker invulde.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// Service beheert de geheimen van de ModLab-clusters.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger
	box  *secrets.Box
	bus  deploy.Commander
	// Every is de periode van de lus.
	Every time.Duration
	// Retry is de wachttijd als de agent even weg is.
	Retry time.Duration
}

func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger, box *secrets.Box, bus deploy.Commander) *Service {
	return &Service{pool: pool, ev: ev, log: log, box: box, bus: bus, Every: 10 * time.Minute, Retry: 5 * time.Second}
}

// Secret is een geheim zoals de webinterface het ziet: nooit de waarde.
type Secret struct {
	Name      string    `json:"name"`
	Last4     string    `json:"last4"`
	UpdatedAt time.Time `json:"updated_at"`
	UpdatedBy string    `json:"updated_by"`
}

// Host is een ModLab-cluster met zijn host en geheimen.
type Host struct {
	ClusterID  uuid.UUID  `json:"cluster_id"`
	Cluster    string     `json:"cluster"`
	Slug       string     `json:"slug"`
	Version    string     `json:"version"`
	Ref        string     `json:"ref"`
	NodeID     *uuid.UUID `json:"node_id"`
	Hostname   string     `json:"hostname"`
	NodeStatus string     `json:"node_status"`
	Secrets    []Secret   `json:"secrets"`
	PushedAt   *time.Time `json:"pushed_at"`
	PushError  string     `json:"push_error"`
	InSync     bool       `json:"in_sync"`
	HasKey     bool       `json:"has_master_key"`
}

// Hosts geeft alle clusters met de template modlab.
func (s *Service) Hosts(ctx context.Context) ([]Host, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.name, c.slug, coalesce(c.template_version, ''), coalesce(c.spec->'params'->>'modlab_ref', ''),
		       n.id, coalesce(n.hostname, ''), coalesce(n.status, ''), h.pushed_at, coalesce(h.error, ''), coalesce(h.digest, '')
		FROM clusters c
		LEFT JOIN LATERAL (SELECT id, hostname, status FROM nodes WHERE cluster_id = c.id ORDER BY hostname LIMIT 1) n ON true
		LEFT JOIN modlab_hosts h ON h.cluster_id = c.id
		WHERE c.template_name = $1
		ORDER BY c.name`, Template)
	if err != nil {
		return nil, err
	}
	var out []Host
	digests := map[uuid.UUID]string{}
	for rows.Next() {
		var h Host
		var digest string
		if err := rows.Scan(&h.ClusterID, &h.Cluster, &h.Slug, &h.Version, &h.Ref, &h.NodeID, &h.Hostname, &h.NodeStatus, &h.PushedAt, &h.PushError, &digest); err != nil {
			rows.Close()
			return nil, err
		}
		h.Secrets = []Secret{}
		h.HasKey = s.box != nil
		digests[h.ClusterID] = digest
		out = append(out, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		sec, err := s.list(ctx, out[i].ClusterID)
		if err != nil {
			return nil, err
		}
		out[i].Secrets = sec
		out[i].InSync = digests[out[i].ClusterID] == digestOf(sec)
	}
	return out, nil
}

func (s *Service) list(ctx context.Context, clusterID uuid.UUID) ([]Secret, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.name, m.last4, m.updated_at, coalesce(u.username, '')
		FROM modlab_secrets m LEFT JOIN users u ON u.id = m.updated_by
		WHERE m.cluster_id = $1 ORDER BY m.name`, clusterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Secret{}
	for rows.Next() {
		var sec Secret
		if err := rows.Scan(&sec.Name, &sec.Last4, &sec.UpdatedAt, &sec.UpdatedBy); err != nil {
			return nil, err
		}
		out = append(out, sec)
	}
	return out, rows.Err()
}

// digestOf herkent een stand van de geheimen (namen en tijden, geen
// waarden): verschilt ze van wat op de host staat, dan moet het er nog heen.
func digestOf(list []Secret) string {
	h := sha256.New()
	for _, s := range list {
		_, _ = fmt.Fprintf(h, "%s %d\n", s.Name, s.UpdatedAt.UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func (s *Service) Cluster(ctx context.Context, clusterID uuid.UUID) (name string, err error) {
	err = s.pool.QueryRow(ctx, `SELECT name FROM clusters WHERE id = $1 AND template_name = $2`, clusterID, Template).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}

// CheckName controleert de naam van een geheim.
func CheckName(name string) error {
	if !nameRe.MatchString(name) {
		return &InputError{"de naam is zoals in een .env: hoofdletters, cijfers en _, beginnend met een letter (zoals FREESOUND_API_KEY)"}
	}
	if slices.Contains(reserved, name) {
		return &InputError{name + " zet ClusterForge zelf; kies een andere naam"}
	}
	return nil
}

// quote schrijft een waarde zoals docker compose ze in een env_file
// letterlijk leest: tussen enkele aanhalingstekens, of dubbele als er een
// enkel in staat (dan mag er geen ", \, $ of ` in).
func quote(v string) (string, error) {
	if v == "" || len(v) > MaxValue {
		return "", &InputError{fmt.Sprintf("de waarde moet 1 tot %d tekens zijn", MaxValue)}
	}
	if strings.ContainsAny(v, "\n\r\x00") {
		return "", &InputError{"de waarde mag geen regeleinde bevatten"}
	}
	if !strings.Contains(v, "'") {
		return "'" + v + "'", nil
	}
	if strings.ContainsAny(v, "\"\\$`") {
		return "", &InputError{"een waarde met zowel ' als \", \\, $ of ` kan niet in een .env; verander het geheim"}
	}
	return `"` + v + `"`, nil
}

func last4(v string) string {
	r := []rune(v)
	if len(r) < 8 {
		// Een kort geheim: niets tonen, anders staat het er (bijna) helemaal.
		return ""
	}
	return string(r[len(r)-4:])
}

func aad(clusterID uuid.UUID, name string) []byte {
	return []byte("modlab:" + clusterID.String() + ":" + name)
}

// Set bewaart een geheim (nieuw of andere waarde) en zet het op de host.
func (s *Service) Set(ctx context.Context, actor events.Actor, user *uuid.UUID, clusterID uuid.UUID, name, value string) error {
	if s.box == nil {
		return &InputError{"de server heeft geen masterkey (CF_MASTER_KEY); zonder kan hij geen geheim bewaren"}
	}
	if err := CheckName(name); err != nil {
		return err
	}
	if _, err := quote(value); err != nil {
		return err
	}
	cname, err := s.Cluster(ctx, clusterID)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO modlab_secrets (cluster_id, name, value_enc, key_id, last4, updated_at, updated_by)
		VALUES ($1, $2, $3, $4, $5, now(), $6)
		ON CONFLICT (cluster_id, name) DO UPDATE SET value_enc = $3, key_id = $4, last4 = $5, updated_at = now(), updated_by = $6`,
		clusterID, name, s.box.Seal([]byte(value), aad(clusterID, name)), s.box.KeyID, last4(value), user)
	if err != nil {
		return err
	}
	// Alleen de naam, nooit (een deel van) de waarde.
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "cluster", SubjectID: clusterID.String(), ClusterID: &clusterID,
		Action: "modlab.secret_set", Payload: map[string]any{"name": cname, "secret_name": name}}); err != nil {
		return err
	}
	s.pushLogged(ctx, clusterID)
	return nil
}

// Delete haalt een geheim weg (ook van de host).
func (s *Service) Delete(ctx context.Context, actor events.Actor, clusterID uuid.UUID, name string) error {
	cname, err := s.Cluster(ctx, clusterID)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM modlab_secrets WHERE cluster_id = $1 AND name = $2`, clusterID, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "cluster", SubjectID: clusterID.String(), ClusterID: &clusterID,
		Action: "modlab.secret_deleted", Payload: map[string]any{"name": cname, "secret_name": name}}); err != nil {
		return err
	}
	s.pushLogged(ctx, clusterID)
	return nil
}

// pushLogged zet de geheimen meteen neer; lukt dat niet (host offline),
// dan doet de lus het later. De fout staat bij de host.
func (s *Service) pushLogged(ctx context.Context, clusterID uuid.UUID) {
	pctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if err := s.Push(pctx, clusterID); err != nil {
		s.log.Warn("modlab: secrets not on the host yet", "cluster", clusterID, "err", err)
	}
}

// Content is secrets.env voor deze geheimen (naam → waarde).
func Content(values map[string]string) (string, error) {
	var b strings.Builder
	b.WriteString("# Beheerd door ClusterForge (plugin ModLab): de geheimen van ModLab.\n")
	b.WriteString("# Aanpassen in ClusterForge (Apps → ModLab), niet hier.\n")
	names := make([]string, 0, len(values))
	for k := range values {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, k := range names {
		q, err := quote(values[k])
		if err != nil {
			return "", fmt.Errorf("%s: %w", k, err)
		}
		b.WriteString(k + "=" + q + "\n")
	}
	return b.String(), nil
}

// Push zet de geheimen op de host van het cluster en herstart ModLab als
// ze veranderden.
func (s *Service) Push(ctx context.Context, clusterID uuid.UUID) error {
	err := s.push(ctx, clusterID)
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if _, xerr := s.pool.Exec(ctx, `
		INSERT INTO modlab_hosts (cluster_id, error, checked_at) VALUES ($1, $2, now())
		ON CONFLICT (cluster_id) DO UPDATE SET error = $2, checked_at = now()`, clusterID, msg); xerr != nil && err == nil {
		err = xerr
	}
	return err
}

func (s *Service) push(ctx context.Context, clusterID uuid.UUID) error {
	if s.box == nil {
		return errors.New("geen masterkey")
	}
	var nodeID uuid.UUID
	var hostname string
	err := s.pool.QueryRow(ctx, `SELECT id, hostname FROM nodes WHERE cluster_id = $1 ORDER BY hostname LIMIT 1`, clusterID).Scan(&nodeID, &hostname)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("het cluster heeft (nog) geen host")
	}
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT name, value_enc, key_id, updated_at FROM modlab_secrets WHERE cluster_id = $1 ORDER BY name`, clusterID)
	if err != nil {
		return err
	}
	values := map[string]string{}
	var list []Secret
	for rows.Next() {
		var name, keyID string
		var enc []byte
		var at time.Time
		if err := rows.Scan(&name, &enc, &keyID, &at); err != nil {
			rows.Close()
			return err
		}
		v, err := s.box.Open(enc, aad(clusterID, name), keyID)
		if err != nil {
			rows.Close()
			return fmt.Errorf("geheim %s is niet te ontsleutelen; is CF_MASTER_KEY veranderd?", name)
		}
		values[name] = string(v)
		list = append(list, Secret{Name: name, UpdatedAt: at})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	content, err := Content(values)
	if err != nil {
		return err
	}
	steps := []templates.Step{
		{Title: "geheimen van ModLab", Step: protocol.Step{File: &protocol.FileStep{Path: SecretsPath, Content: content, Mode: "0600", Owner: "root", Group: "root"}}},
		// Alleen als ModLab er al staat (de template zette het script).
		{Title: "ModLab herstarten als de geheimen veranderden", Step: protocol.Step{Command: &protocol.CommandStep{
			Run:    Ctl + " restart-if-changed",
			Unless: "[ ! -x " + Ctl + " ] || " + Ctl + " unchanged",
		}}},
	}
	_, err = deploy.ApplySteps(ctx, s.bus, deploy.ApplyOptions{
		NodeID: nodeID, Hostname: hostname, CommandID: "modlab-secrets-" + uuid.NewString(), Retry: s.Retry,
		// Alleen titels en de uitvoer van modlab-ctl.sh (die toont nooit waarden).
		Logf: func(format string, a ...any) { s.log.Debug("modlab: "+fmt.Sprintf(format, a...), "node", hostname) },
	}, steps)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO modlab_hosts (cluster_id, pushed_at, digest) VALUES ($1, now(), $2)
		ON CONFLICT (cluster_id) DO UPDATE SET pushed_at = now(), digest = $2`, clusterID, digestOf(list))
	return err
}

// Loop zet de geheimen periodiek opnieuw neer (een nieuwe of herstelde
// host); een ongewijzigd bestand herstart niets.
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.Sync(ctx)
		t.Reset(s.Every)
	}
}

// Sync zet de geheimen op elke ModLab-host waarvan de agent bereikbaar is.
func (s *Service) Sync(ctx context.Context) {
	if s.box == nil {
		return
	}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT c.id FROM clusters c JOIN nodes n ON n.cluster_id = c.id
		WHERE c.template_name = $1 AND n.status <> 'down'`, Template)
	if err != nil {
		s.log.Warn("modlab: reading clusters", "err", err)
		return
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		s.log.Warn("modlab: reading clusters", "err", err)
		return
	}
	rows.Close()
	for _, id := range ids {
		pctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		if err := s.Push(pctx, id); err != nil {
			s.log.Info("modlab: secrets not put on the host", "cluster", id, "err", err)
		}
		cancel()
	}
}
