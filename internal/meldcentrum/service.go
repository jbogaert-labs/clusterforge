// Package meldcentrum is de plugin centrale-meldingen :
// één centraal meldingsysteem waarop de beheerder meteen ziet of er ergens een
// brandje is.
//
//   - ClusterForge meldt alle infra (dienst plat, schijf, back-ups,
//     certificaten, updates, databasereplica's) en stuurt elke melding naar
//     het ntfy-kanaal (topic) van de app waar ze over gaat: media plat gaat
//     naar media. Apps melden alleen hun eigen functionele zaken.
//   - Elke melding is een probleem met een vaste ID (de ntfy-sequence-ID).
//     Een herhaling terwijl het open staat, telt alleen; Opgelost gaat met
//     dezelfde ID en vervangt de melding op de gsm.
//   - De vaste prioriteitentabel (priority.go).
//   - Vangnet: valt de app uit waarop de meldingen bekeken worden (media),
//     of komt een zware melding niet aan bij ntfy, dan ook mail via de
//     Postfix-relay. ClusterForge bewaakt ntfy zelf.
//   - Zabbix: alleen wat ClusterForge zelf niet ziet (zabbix.go).
//
// De meldingen (internal/notify) kennen deze plugin via notify.Central.
package meldcentrum

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/mailrelay"
	"github.com/Jonasz1996/clusterforge/internal/notify"
	"github.com/Jonasz1996/clusterforge/internal/zabbixmon"
)

// Plugin is de sleutel in de catalogus van de plugins.
const Plugin = "centrale-meldingen"

// Soorten meldingen die de plugin zelf maakt.
const (
	EventNtfyDown    = "central.ntfy_down"
	EventNtfyRefused = "central.ntfy_refused"
	EventMailTest    = "central.mail_test"
)

// Expire: een probleem zonder eigen "voorbij"-melding (een alarm) telt als
// voorbij als het zo lang niet terugkwam; daarna geeft het weer een melding.
const Expire = 6 * time.Hour

// Renotify: staat een probleem nog open en komt het terug, dan na zoveel tijd
// één bijgewerkte melding (met dezelfde ID, dus geen tweede op de gsm).
const Renotify = 6 * time.Hour

// Settings zijn de instellingen van de plugin.
type Settings struct {
	// Topics: een eigen kanaal per cluster-id; ontbreekt het, dan het
	// kanaal van de app van het cluster.
	Topics map[string]string `json:"topics"`
	// Fallback is het kanaal voor wat bij geen app hoort (Proxmox-hosts,
	// databaseclusters, OPNsense ...); leeg is het topic van het kanaal
	// zelf (clusterforge).
	Fallback string `json:"fallback"`
	// MailTo zijn de ontvangers van het vangnet, komma-gescheiden; leeg is
	// de ontvanger van de testmail van de relay.
	MailTo string `json:"mail_to"`
	// MailApp is het kanaal van de app waarop de meldingen bekeken worden
	// (media): ligt die plat, dan gaat het ook via mail.
	MailApp string `json:"mail_app"`
	// MailCritical: elke melding van prioriteit 5 ook via mail.
	MailCritical bool `json:"mail_critical"`
	// Zabbix: Zabbix-problemen die ClusterForge zelf niet ziet, doorsturen
	// vanaf ZabbixFrom (ernst 1-5).
	Zabbix     bool `json:"zabbix"`
	ZabbixFrom int  `json:"zabbix_from"`
	// WatchNtfy: ClusterForge controleert elke minuut of ntfy antwoordt.
	WatchNtfy bool `json:"watch_ntfy"`
}

// DefaultSettings: media is de app van de meldingen, Zabbix vanaf
// gemiddeld, ntfy bewaken.
var DefaultSettings = Settings{Topics: map[string]string{}, MailApp: "media", Zabbix: true, ZabbixFrom: 3, WatchNtfy: true}

// FieldError is een fout in wat de gebruiker invulde.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

// TopicRe: wat ntfy als topic aanvaardt.
var TopicRe = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)

var mailRe = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$`)

// Relay geeft de ntfy op de Postfix-relay.
type Relay interface {
	CentralNtfy(ctx context.Context) (mailrelay.Central, bool, error)
}

// Zabbix geeft de laatste stand van Zabbix.
type Zabbix interface {
	Current() (*zabbixmon.Snapshot, zabbixmon.State, bool)
	MessageActions(ctx context.Context) ([]zabbixmon.MessageAction, error)
}

// Notifier stuurt meldingen langs de gewone weg.
type Notifier interface {
	Push(ctx context.Context, msgs []notify.Message) error
	Channels(ctx context.Context) ([]notify.Channel, map[string]notify.ChannelStatus, error)
}

// Service is de plugin.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger

	Relay  Relay
	Zabbix Zabbix
	// ZabbixOn zegt of de plugin zabbix aan staat.
	ZabbixOn func() bool
	Notify   Notifier
	HTTP     *http.Client
	Now      func() time.Time
	Loc      *time.Location
	Every    time.Duration
	// Mail stuurt één mail naar een SMTP-server (host:poort); tests zetten
	// een eigen.
	Mail func(ctx context.Context, addr, from string, to []string, msg []byte) error

	relayMu  sync.Mutex
	relay    mailrelay.Central
	relayOK  bool
	relayErr string
	relayAt  time.Time

	mu        sync.Mutex
	ntfyFails int
	ntfyErr   string
	ntfyAt    time.Time
	ntfyOK    bool
	mailErr   string
	mailAt    time.Time
	mailed    []time.Time
	zbx       ZabbixStatus
}

// NewService maakt de plugin.
func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: pool, ev: ev, log: log, HTTP: &http.Client{Timeout: 10 * time.Second}, Now: time.Now, Loc: time.Local,
		Every: time.Minute, Mail: sendSMTP}
}

// Load leest de instellingen.
func (s *Service) Load(ctx context.Context) (Settings, error) {
	st := DefaultSettings
	st.Topics = map[string]string{}
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT settings FROM notify_central WHERE id`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return st, err
	}
	if st.Topics == nil {
		st.Topics = map[string]string{}
	}
	return st, nil
}

// Save controleert en bewaart de instellingen.
func (s *Service) Save(ctx context.Context, actor events.Actor, userID *uuid.UUID, in Settings) (Settings, error) {
	in.Fallback = strings.TrimSpace(in.Fallback)
	in.MailApp = strings.TrimSpace(in.MailApp)
	if in.Fallback != "" && !TopicRe.MatchString(in.Fallback) {
		return in, &FieldError{"het kanaal voor de rest mag alleen letters, cijfers, - en _ bevatten (hoogstens 64)"}
	}
	if in.MailApp != "" && !TopicRe.MatchString(in.MailApp) {
		return in, &FieldError{"het kanaal van de meldingen-app mag alleen letters, cijfers, - en _ bevatten"}
	}
	topics := map[string]string{}
	for k, v := range in.Topics {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, err := uuid.Parse(k); err != nil {
			return in, &FieldError{"onbekend cluster " + k}
		}
		if !TopicRe.MatchString(v) {
			return in, &FieldError{"kanaal " + v + " mag alleen letters, cijfers, - en _ bevatten (hoogstens 64)"}
		}
		topics[k] = v
	}
	in.Topics = topics
	var to []string
	for _, a := range splitMail(in.MailTo) {
		if !mailRe.MatchString(a) {
			return in, &FieldError{"ongeldig mailadres " + a}
		}
		to = append(to, a)
	}
	in.MailTo = strings.Join(to, ", ")
	if in.ZabbixFrom < 1 || in.ZabbixFrom > 5 {
		return in, &FieldError{"de ernst van Zabbix is 1 (informatie) tot 5 (ramp)"}
	}
	old, err := s.Load(ctx)
	if err != nil {
		return in, err
	}
	b, err := json.Marshal(in)
	if err != nil {
		return in, err
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO notify_central (id, settings, updated_at, updated_by) VALUES (true, $1, now(), $2)
		ON CONFLICT (id) DO UPDATE SET settings = excluded.settings, updated_at = now(), updated_by = excluded.updated_by`, b, userID); err != nil {
		return in, err
	}
	if s.ev != nil {
		ob, _ := json.Marshal(old)
		_ = s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "settings", SubjectID: "notify_central", Action: "meldcentrum.settings_changed",
			Payload: map[string]any{"before": json.RawMessage(ob), "after": json.RawMessage(b)}})
	}
	return in, nil
}

func splitMail(s string) []string {
	var out []string
	for _, a := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// central geeft de ntfy van de relay, met een cache van een minuut.
func (s *Service) central(ctx context.Context) (mailrelay.Central, bool) {
	s.relayMu.Lock()
	defer s.relayMu.Unlock()
	if s.Relay == nil {
		return mailrelay.Central{}, false
	}
	if !s.relayAt.IsZero() && s.Now().Sub(s.relayAt) < time.Minute {
		return s.relay, s.relayOK
	}
	c, ok, err := s.Relay.CentralNtfy(ctx)
	s.relay, s.relayOK, s.relayAt, s.relayErr = c, ok && err == nil, s.Now(), ""
	if err != nil {
		s.relayErr = err.Error()
		s.log.Warn("central notifications: reading ntfy of the relay", "err", err)
	}
	return s.relay, s.relayOK
}

// ProblemID is de vaste ID van een probleem: cf- en 10 tekens.
func ProblemID(key string) string {
	h := sha256.Sum256([]byte(key))
	return "cf-" + hex.EncodeToString(h[:])[:10]
}

// OwnsZabbix: met Zabbix aan stuurt de plugin de Zabbix-problemen zelf.
func (s *Service) OwnsZabbix() bool {
	st, err := s.Load(context.Background())
	return err == nil && st.Zabbix && (s.ZabbixOn == nil || s.ZabbixOn())
}

// digests zijn meldingen zonder probleem: ze krijgen een kanaal en een
// prioriteit, maar geen ID.
var digests = map[string]bool{"daily": true, "weekly": true, "remind": true, "certificates": true, "bundle": true, "test": true,
	"monitor.alert_test": true, "monitor.report": true, "monitor.noise_report": true}

// clusterInfo is wat de routering van een cluster weet.
type clusterInfo struct {
	name, template string
}

// router zoekt het kanaal van een cluster; één per ronde.
type router struct {
	s        *Service
	st       Settings
	clusters map[string]clusterInfo
	nodes    map[string]string
}

func (s *Service) router(ctx context.Context, st Settings) (*router, error) {
	r := &router{s: s, st: st, clusters: map[string]clusterInfo{}, nodes: map[string]string{}}
	rows, err := s.pool.Query(ctx, `SELECT id::text, name, coalesce(template_name, '') FROM clusters`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var ci clusterInfo
		if err := rows.Scan(&id, &ci.name, &ci.template); err != nil {
			return nil, err
		}
		r.clusters[id] = ci
	}
	return r, rows.Err()
}

func (r *router) clusterOf(ctx context.Context, m notify.Message) string {
	if m.Cluster != "" {
		return m.Cluster
	}
	if m.Node == "" {
		return ""
	}
	if c, ok := r.nodes[m.Node]; ok {
		return c
	}
	var c string
	_ = r.s.pool.QueryRow(ctx, `SELECT coalesce(cluster_id::text, '') FROM nodes WHERE id::text = $1`, m.Node).Scan(&c)
	r.nodes[m.Node] = c
	return c
}

// AppOf geeft de app van een template (mailrelay.AppTemplates), of "".
func AppOf(template string) string {
	if a, ok := mailrelay.AppTemplates[template]; ok {
		return a.App
	}
	return ""
}

// SecurityTopic is het kanaal voor beveiligingsmeldingen (eigen keuze
// onder Topics["beveiliging"]).
const SecurityTopic = "beveiliging"

// SecurityEvent: een melding over beveiliging (Kwetsbaarheden, de
// AI-CVE-check).
func SecurityEvent(ev string) bool { return strings.HasPrefix(ev, "security.") }

func (r *router) securityTopic() string {
	if t := r.st.Topics[SecurityTopic]; t != "" {
		return t
	}
	return SecurityTopic
}

// topic geeft het kanaal van een cluster: eigen keuze, de app, of de rest.
func (r *router) topic(cluster string) string {
	if t := r.st.Topics[cluster]; t != "" {
		return t
	}
	if ci, ok := r.clusters[cluster]; ok {
		if a := AppOf(ci.template); a != "" {
			return a
		}
	}
	return r.st.Fallback
}

// Prepare: zie notify.Central.
func (s *Service) Prepare(ctx context.Context, msgs []notify.Message) (keep, repeat []notify.Message) {
	st, err := s.Load(ctx)
	if err != nil {
		s.log.Warn("central notifications: reading settings", "err", err)
		return msgs, nil
	}
	r, err := s.router(ctx, st)
	if err != nil {
		s.log.Warn("central notifications: reading clusters", "err", err)
		return msgs, nil
	}
	relay, relayOK := s.central(ctx)
	var mails []mailJob
	for _, m := range msgs {
		m.Priority = Priority(m)
		m.Level = LevelOf(m.Priority)
		cluster := r.clusterOf(ctx, m)
		if m.Cluster == "" {
			m.Cluster = cluster
		}
		if relayOK {
			m.Topic, m.TopicHost = r.topic(cluster), relay.Host
			// Beveiliging: een eigen kanaal, welke app het
			// ook raakt.
			if SecurityEvent(m.Event) {
				m.Topic = r.securityTopic()
			}
		}
		if digests[m.Event] {
			keep = append(keep, m)
			continue
		}
		if m.Key == "" {
			m.Key = m.Event + "|" + m.Title
		}
		m.Seq = ProblemID(m.Key)
		send, mail, err := s.track(ctx, st, &m)
		if err != nil {
			s.log.Warn("centrale meldingen: probleem bijhouden", "key", m.Key, "err", err)
			send = true
		}
		if !send {
			repeat = append(repeat, m)
			continue
		}
		if mail {
			mails = append(mails, mailJob{m: m, st: st})
		}
		keep = append(keep, m)
	}
	for _, j := range mails {
		s.mail(ctx, j.st, relay, relayOK, j.m, "")
	}
	return keep, repeat
}

type mailJob struct {
	m  notify.Message
	st Settings
}

// Problem is een rij van notify_problems.
type Problem struct {
	ID         string     `json:"id"`
	Key        string     `json:"key"`
	Topic      string     `json:"topic"`
	Title      string     `json:"title"`
	Body       string     `json:"body"`
	Event      string     `json:"event"`
	Priority   int        `json:"priority"`
	Resolvable bool       `json:"resolvable"`
	Cluster    *uuid.UUID `json:"cluster_id"`
	OpenedAt   time.Time  `json:"opened_at"`
	LastAt     time.Time  `json:"last_at"`
	SentAt     time.Time  `json:"sent_at"`
	Count      int        `json:"count"`
	ResolvedAt *time.Time `json:"resolved_at"`
	MailedAt   *time.Time `json:"mailed_at"`
}

const problemCols = `key, id, topic, title, body, event, priority, resolvable, cluster_id, opened_at, last_at, sent_at, count, resolved_at, mailed_at`

func scanProblem(row pgx.Row) (Problem, error) {
	var p Problem
	err := row.Scan(&p.Key, &p.ID, &p.Topic, &p.Title, &p.Body, &p.Event, &p.Priority, &p.Resolvable, &p.Cluster,
		&p.OpenedAt, &p.LastAt, &p.SentAt, &p.Count, &p.ResolvedAt, &p.MailedAt)
	return p, err
}

// open zegt of een probleem nu open staat.
func (p Problem) open(now time.Time) bool {
	return p.ResolvedAt == nil && (p.Resolvable || now.Sub(p.LastAt) < Expire)
}

// track werkt het probleem bij en zegt of de melding vertrekt en of ze ook
// via mail moet. Met twee servers wint wie de rij eerst vastzet.
func (s *Service) track(ctx context.Context, st Settings, m *notify.Message) (send, mail bool, err error) {
	now := s.Now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return true, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	p, err := scanProblem(tx.QueryRow(ctx, `SELECT `+problemCols+` FROM notify_problems WHERE key = $1 FOR UPDATE`, m.Key))
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return true, false, err
	}
	var cluster *uuid.UUID
	if id, perr := uuid.Parse(m.Cluster); perr == nil {
		cluster = &id
	}
	footer := "\n\nProbleem-ID " + m.Seq
	if m.Resolve {
		if found && p.ResolvedAt != nil && !m.Redelivered {
			return false, false, nil
		}
		if found {
			if _, err := tx.Exec(ctx, `UPDATE notify_problems SET resolved_at = $2 WHERE key = $1`, m.Key, now); err != nil {
				return true, false, err
			}
			m.Title = "Opgelost: " + p.Title
			if m.Was != "" {
				m.Was = LevelOf(p.Priority)
			}
			body := "Na " + since(now.Sub(p.OpenedAt)) + "."
			if p.Count > 1 {
				body += fmt.Sprintf(" Kwam %d keer voor.", p.Count)
			}
			if m.Event != "service.up" && m.Body != "" {
				body += " " + m.Body
			}
			m.Body = body
			if p.Topic != "" {
				m.Topic = p.Topic
			}
			mail = p.MailedAt != nil
		}
		m.Tags = appendTag(m.Tags, "white_check_mark")
		m.Body += footer
		return true, mail, tx.Commit(ctx)
	}
	if found && (m.Again || m.Redelivered) && p.open(now) {
		// An escalation, a reminder or an acknowledgement: always sent, and
		// the problem keeps its own title. Also a message whose first try
		// stopped halfway: this problem may be from that try.
		if _, err := tx.Exec(ctx, `UPDATE notify_problems SET last_at = $2, sent_at = $2 WHERE key = $1`, m.Key, now); err != nil {
			return true, false, err
		}
		m.Body += footer
		return true, false, tx.Commit(ctx)
	}
	title := m.Title
	if m.Again {
		// The first message about this problem is an escalation.
		title = strings.TrimPrefix(title, "Nog open: ")
	}
	mailNow := wantsMail(st, *m)
	switch {
	case !found:
		_, err = tx.Exec(ctx, `INSERT INTO notify_problems (`+problemCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$10,$10,1,NULL,$11)`,
			m.Key, m.Seq, m.Topic, title, m.Body, m.Event, m.Priority, m.Resolvable, cluster, now, mailedAt(mailNow, now))
		send, mail = true, mailNow
	case p.open(now):
		send = m.Priority > p.Priority || now.Sub(p.SentAt) >= Renotify
		mail = send && mailNow && p.MailedAt == nil
		prio := max(p.Priority, m.Priority)
		_, err = tx.Exec(ctx, `UPDATE notify_problems SET count = count + 1, last_at = $2, priority = $3, title = $4, body = $5,
			sent_at = CASE WHEN $6 THEN $2 ELSE sent_at END, mailed_at = CASE WHEN $7 THEN $2 ELSE mailed_at END WHERE key = $1`,
			m.Key, now, prio, m.Title, m.Body, send, mail)
		if send {
			if m.Priority > p.Priority {
				m.Body = "Erger geworden. " + m.Body
			} else {
				m.Body = fmt.Sprintf("Nog steeds: %d keer sinds %s. ", p.Count+1, p.OpenedAt.In(s.Loc).Format("02/01 15:04")) + m.Body
			}
			m.Priority = prio
			m.Level = LevelOf(prio)
		}
	default:
		// Voorbij of verlopen: opnieuw open, met dezelfde ID.
		_, err = tx.Exec(ctx, `UPDATE notify_problems SET topic = $2, title = $3, body = $4, event = $5, priority = $6, resolvable = $7,
			cluster_id = $8, opened_at = $9, last_at = $9, sent_at = $9, count = 1, resolved_at = NULL, mailed_at = $10 WHERE key = $1`,
			m.Key, m.Topic, title, m.Body, m.Event, m.Priority, m.Resolvable, cluster, now, mailedAt(mailNow, now))
		send, mail = true, mailNow
	}
	if err != nil {
		return true, false, err
	}
	m.Body += footer
	return send, mail, tx.Commit(ctx)
}

func mailedAt(on bool, now time.Time) *time.Time {
	if on {
		return &now
	}
	return nil
}

// wantsMail: het vangnet. Prioriteit 5 van de app van de meldingen (media
// plat: dan zie je ntfy daar niet), ntfy zelf plat, of met MailCritical elke 5.
func wantsMail(st Settings, m notify.Message) bool {
	if m.Event == EventNtfyDown || m.Event == EventNtfyRefused {
		return true
	}
	if m.Priority < PrioDown {
		return false
	}
	return st.MailCritical || (st.MailApp != "" && m.Topic == st.MailApp)
}

func appendTag(tags []string, t string) []string {
	for _, x := range tags {
		if x == t {
			return tags
		}
	}
	return append(tags, t)
}

// since zegt een duur in gewone taal.
func since(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d u %d min", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d dagen", int(d.Hours()/24))
}

// Sent: lukt een zware melding niet bij de centrale ntfy, dan via mail.
func (s *Service) Sent(ctx context.Context, c notify.Channel, m notify.Message, err error) {
	if err == nil || m.Resolve || m.Priority < PrioDegraded || c.Kind != "ntfy" || m.TopicHost == "" {
		return
	}
	host, _, _ := strings.Cut(c.Target, "/")
	if !strings.EqualFold(host, m.TopicHost) {
		return
	}
	tag, uerr := s.pool.Exec(ctx, `UPDATE notify_problems SET mailed_at = $2 WHERE key = $1 AND mailed_at IS NULL`, m.Key, s.Now())
	if uerr != nil || tag.RowsAffected() == 0 {
		return
	}
	st, lerr := s.Load(ctx)
	if lerr != nil {
		return
	}
	relay, ok := s.central(ctx)
	s.mail(ctx, st, relay, ok, m, "ntfy weigerde dit bericht ("+err.Error()+"), daarom via mail.")
}
