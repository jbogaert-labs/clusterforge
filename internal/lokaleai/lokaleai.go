// Package lokaleai is de plugin Lokale AI: Lokale AI (repo
// lokale-ai, de webinterface van de lokale AI-machine) op één standalone
// host, met de template lokale-ai, of naast ModLab op dezelfde host (template
// modlab 1.1.0+ met de parameter lokale_ai). Dit pakket beheert de geheimen
// van Lokale AI, zoals LAI_OIDC_CLIENT_SECRET:
//
//   - versleuteld met de masterkey in lokaleai_secrets; terug komen alleen
//     de naam en de laatste 4 tekens, nooit de waarde;
//   - op de host als /etc/cf-lokale-ai/secrets.env (root, 0600), met een
//     filestap van de agent (die logt nooit de inhoud); lokale-ai-ctl.sh
//     geheimen zet ze dan in /etc/lokale-ai.env (nooit op een
//     opdrachtregel) en herstart alleen lokale-ai als er iets veranderde;
//   - een lus zet ze elke 10 minuten opnieuw neer als de host ze mist.
//
// Installeren, bijwerken, kopie vooraf en terugdraaien doet de template
// zelf (lokale-ai-ctl.sh met deploy/install.sh van Lokale AI). Ollama en
// Docker raakt ClusterForge op die host nooit aan.
package lokaleai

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
// Een modlab-cluster met de parameter lokale_ai aan telt ook mee.
const (
	Plugin   = "lokale-ai"
	Template = "lokale-ai"
)

// clusterWhere kiest de clusters met Lokale AI (alias c).
const clusterWhere = `(c.template_name = 'lokale-ai' OR (c.template_name = 'modlab' AND c.spec->'params'->>'lokale_ai' = 'true'))`

// SecretsPath is waar de geheimen op de host staan.
const SecretsPath = "/etc/cf-lokale-ai/secrets.env"

// Ctl is het script van de template.
const Ctl = "/usr/local/lib/clusterforge/lokale-ai-ctl.sh"

// MaxValue is de langste waarde van een geheim.
const MaxValue = 4096

var (
	ErrNotFound = errors.New("geen cluster met HomeNeuron met die id")
	// install.sh en lokale-ai.env kennen alleen LAI_*.
	nameRe = regexp.MustCompile(`^LAI_[A-Z0-9_]{1,60}$`)
	// reserved zet de template of install.sh zelf; een geheim met die naam
	// zou ze stil overschrijven. Het eerste beheerderswachtwoord maakt
	// install.sh één keer en haalt het meteen weer uit lokale-ai.env.
	reserved = []string{"LAI_PORT", "LAI_HOST", "LAI_DATA_DIR", "LAI_MANAGED_BY", "LAI_ADMIN_USER", "LAI_ADMIN_PASSWORD"}
)

// InputError is een fout in wat de gebruiker invulde.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// Service beheert de geheimen van de clusters met Lokale AI.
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

// Host is een cluster met Lokale AI, met zijn host en geheimen.
type Host struct {
	ClusterID  uuid.UUID  `json:"cluster_id"`
	Cluster    string     `json:"cluster"`
	Slug       string     `json:"slug"`
	Version    string     `json:"version"`
	Template   string     `json:"template"`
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

// Hosts geeft alle clusters met Lokale AI.
func (s *Service) Hosts(ctx context.Context) ([]Host, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.name, c.slug, coalesce(c.template_name, ''), coalesce(c.template_version, ''), coalesce(c.spec->'params'->>'lai_version', ''),
		       n.id, coalesce(n.hostname, ''), coalesce(n.status, ''), h.pushed_at, coalesce(h.error, ''), coalesce(h.digest, '')
		FROM clusters c
		LEFT JOIN LATERAL (SELECT id, hostname, status FROM nodes WHERE cluster_id = c.id ORDER BY hostname LIMIT 1) n ON true
		LEFT JOIN lokaleai_hosts h ON h.cluster_id = c.id
		WHERE `+clusterWhere+`
		ORDER BY c.name`)
	if err != nil {
		return nil, err
	}
	var out []Host
	digests := map[uuid.UUID]string{}
	for rows.Next() {
		var h Host
		var digest string
		if err := rows.Scan(&h.ClusterID, &h.Cluster, &h.Slug, &h.Template, &h.Version, &h.Ref, &h.NodeID, &h.Hostname, &h.NodeStatus, &h.PushedAt, &h.PushError, &digest); err != nil {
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
		FROM lokaleai_secrets m LEFT JOIN users u ON u.id = m.updated_by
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
	err = s.pool.QueryRow(ctx, `SELECT c.name FROM clusters c WHERE c.id = $1 AND `+clusterWhere, clusterID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}

// CheckName controleert de naam van een geheim.
func CheckName(name string) error {
	if !nameRe.MatchString(name) {
		return &InputError{"de naam begint met LAI_, daarna hoofdletters, cijfers en _ (zoals LAI_OIDC_CLIENT_SECRET)"}
	}
	if slices.Contains(reserved, name) {
		return &InputError{name + " zet ClusterForge zelf; kies een andere naam"}
	}
	return nil
}

// check controleert een waarde zoals ze letterlijk in /etc/lokale-ai.env
// komt (NAAM=waarde, zoals install.sh --set ze schrijft; systemd leest dat
// bestand): geen regeleinde, geen aanhalingstekens of backslash (die zou
// systemd anders lezen) en geen spaties aan het begin of einde.
func check(v string) error {
	if v == "" || len(v) > MaxValue {
		return &InputError{fmt.Sprintf("de waarde moet 1 tot %d tekens zijn", MaxValue)}
	}
	if strings.ContainsAny(v, "\n\r\x00") {
		return &InputError{"de waarde mag geen regeleinde bevatten"}
	}
	if strings.ContainsAny(v, "'\"\\") {
		return &InputError{"de waarde mag geen ', \" of \\ bevatten (systemd leest lokale-ai.env)"}
	}
	if strings.TrimSpace(v) != v {
		return &InputError{"de waarde mag niet met een spatie beginnen of eindigen"}
	}
	return nil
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
	return []byte("lokale-ai:" + clusterID.String() + ":" + name)
}

// Set bewaart een geheim (nieuw of andere waarde) en zet het op de host.
func (s *Service) Set(ctx context.Context, actor events.Actor, user *uuid.UUID, clusterID uuid.UUID, name, value string) error {
	if s.box == nil {
		return &InputError{"de server heeft geen masterkey (CF_MASTER_KEY); zonder kan hij geen geheim bewaren"}
	}
	if err := CheckName(name); err != nil {
		return err
	}
	if err := check(value); err != nil {
		return err
	}
	cname, err := s.Cluster(ctx, clusterID)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO lokaleai_secrets (cluster_id, name, value_enc, key_id, last4, updated_at, updated_by)
		VALUES ($1, $2, $3, $4, $5, now(), $6)
		ON CONFLICT (cluster_id, name) DO UPDATE SET value_enc = $3, key_id = $4, last4 = $5, updated_at = now(), updated_by = $6`,
		clusterID, name, s.box.Seal([]byte(value), aad(clusterID, name)), s.box.KeyID, last4(value), user)
	if err != nil {
		return err
	}
	// Alleen de naam, nooit (een deel van) de waarde.
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "cluster", SubjectID: clusterID.String(), ClusterID: &clusterID,
		Action: "lokale_ai.secret_set", Payload: map[string]any{"name": cname, "secret_name": name}}); err != nil {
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
	tag, err := s.pool.Exec(ctx, `DELETE FROM lokaleai_secrets WHERE cluster_id = $1 AND name = $2`, clusterID, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "cluster", SubjectID: clusterID.String(), ClusterID: &clusterID,
		Action: "lokale_ai.secret_deleted", Payload: map[string]any{"name": cname, "secret_name": name}}); err != nil {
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
		s.log.Warn("lokale-ai: secrets not on the host yet", "cluster", clusterID, "err", err)
	}
}

// Content is secrets.env voor deze geheimen (naam → waarde). The comment
// keeps the old name of HomeNeuron: another text would rewrite the file on
// every host.
func Content(values map[string]string) (string, error) {
	var b strings.Builder
	b.WriteString("# Beheerd door ClusterForge (plugin Lokale AI): de geheimen van Lokale AI.\n")
	b.WriteString("# Aanpassen in ClusterForge (Apps → Lokale AI), niet hier.\n")
	names := make([]string, 0, len(values))
	for k := range values {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, k := range names {
		if err := check(values[k]); err != nil {
			return "", fmt.Errorf("%s: %w", k, err)
		}
		b.WriteString(k + "=" + values[k] + "\n")
	}
	return b.String(), nil
}

// Push zet de geheimen op de host van het cluster; lokale-ai-ctl.sh zet ze
// in lokale-ai.env en herstart alleen lokale-ai als ze veranderden.
func (s *Service) Push(ctx context.Context, clusterID uuid.UUID) error {
	err := s.push(ctx, clusterID)
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if _, xerr := s.pool.Exec(ctx, `
		INSERT INTO lokaleai_hosts (cluster_id, error, checked_at) VALUES ($1, $2, now())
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
	rows, err := s.pool.Query(ctx, `SELECT name, value_enc, key_id, updated_at FROM lokaleai_secrets WHERE cluster_id = $1 ORDER BY name`, clusterID)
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
		{Title: "geheimen van HomeNeuron", Step: protocol.Step{File: &protocol.FileStep{Path: SecretsPath, Content: content, Mode: "0600", Owner: "root", Group: "root"}}},
		// Alleen als het script er al staat (de template zette het). Het
		// zet de geheimen in lokale-ai.env en herstart alleen lokale-ai,
		// nooit Ollama of Docker.
		{Title: "geheimen in lokale-ai.env, lokale-ai herstarten als ze veranderden", Step: protocol.Step{Command: &protocol.CommandStep{
			Run:    Ctl + " geheimen",
			Unless: "[ ! -x " + Ctl + " ] || " + Ctl + " geheimen-gelijk",
		}}},
	}
	_, err = deploy.ApplySteps(ctx, s.bus, deploy.ApplyOptions{
		NodeID: nodeID, Hostname: hostname, CommandID: "lokale-ai-secrets-" + uuid.NewString(), Retry: s.Retry,
		// Alleen titels en de uitvoer van lokale-ai-ctl.sh (die toont nooit waarden).
		Logf: func(format string, a ...any) { s.log.Debug("lokale-ai: "+fmt.Sprintf(format, a...), "node", hostname) },
	}, steps)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO lokaleai_hosts (cluster_id, pushed_at, digest) VALUES ($1, now(), $2)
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

// Sync zet de geheimen op elke host met Lokale AI waarvan de agent bereikbaar is.
func (s *Service) Sync(ctx context.Context) {
	if s.box == nil {
		return
	}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT c.id FROM clusters c JOIN nodes n ON n.cluster_id = c.id
		WHERE `+clusterWhere+` AND n.status <> 'down'`)
	if err != nil {
		s.log.Warn("lokale-ai: reading clusters", "err", err)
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
		s.log.Warn("lokale-ai: reading clusters", "err", err)
		return
	}
	rows.Close()
	for _, id := range ids {
		pctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		if err := s.Push(pctx, id); err != nil {
			s.log.Info("lokale-ai: secrets not put on the host", "cluster", id, "err", err)
		}
		cancel()
	}
}
