package syslogfwd

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/events"
)

const (
	// Every is hoe vaak de lus kijkt of er iets te sturen is.
	Every = 5 * time.Second
	// lag: alleen events die minstens zo oud zijn, zodat een id uit een
	// transactie die nog loopt niet overgeslagen wordt.
	lag = 5 * time.Second
	// batch is hoeveel regels per ronde.
	batch = 500
	// dialTimeout en writeTimeout per verbinding en per bericht.
	dialTimeout  = 10 * time.Second
	writeTimeout = 10 * time.Second
)

// Settings zijn de instellingen, zonder de stand van het versturen.
type Settings struct {
	Enabled  bool   `json:"enabled"`
	Address  string `json:"address"`
	TLS      bool   `json:"tls"`
	CAPEM    string `json:"ca_pem"`
	Facility int    `json:"facility"`
}

// State is de stand voor de pagina.
type State struct {
	Settings
	Cursor      int64      `json:"cursor"`
	SentTotal   int64      `json:"sent_total"`
	LastSentAt  *time.Time `json:"last_sent_at"`
	LastError   string     `json:"last_error"`
	LastErrorAt *time.Time `json:"last_error_at"`
	// FailingSince: sinds wanneer elke poging faalt (backlog 31).
	FailingSince *time.Time `json:"failing_since"`
	// Behind: hoeveel regels er nog niet verstuurd zijn.
	Behind int64 `json:"behind"`
}

// ValidationError is een fout in wat ingevuld werd.
type ValidationError struct{ Msg string }

func (e ValidationError) Error() string { return e.Msg }

type Service struct {
	pool  *pgxpool.Pool
	audit *audit.Service
	ev    *events.Writer
	log   *slog.Logger
	Now   func() time.Time
	host  string

	mu   sync.Mutex
	conn net.Conn
	// connKey: voor welke instellingen conn open staat.
	connKey string
}

func NewService(pool *pgxpool.Pool, a *audit.Service, ev *events.Writer, log *slog.Logger) *Service {
	h, _ := os.Hostname()
	return &Service{pool: pool, audit: a, ev: ev, log: log, Now: time.Now, host: h}
}

const stateSQL = `SELECT enabled, address, use_tls, ca_pem, facility, cursor, sent_total, last_sent_at, last_error, last_error_at, failing_since FROM syslog_forward`

func scanState(row pgx.Row) (State, error) {
	var st State
	err := row.Scan(&st.Enabled, &st.Address, &st.TLS, &st.CAPEM, &st.Facility, &st.Cursor, &st.SentTotal, &st.LastSentAt, &st.LastError, &st.LastErrorAt, &st.FailingSince)
	return st, err
}

// Get geeft de instellingen en de stand.
func (s *Service) Get(ctx context.Context) (State, error) {
	st, err := scanState(s.pool.QueryRow(ctx, stateSQL))
	if err != nil {
		return st, err
	}
	if st.Enabled {
		err = s.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE id > $1`, st.Cursor).Scan(&st.Behind)
	}
	return st, err
}

// normalize kijkt de instellingen na en vult de standaardpoort aan.
func normalize(in Settings) (Settings, error) {
	in.Address = strings.TrimSpace(in.Address)
	in.CAPEM = strings.TrimSpace(in.CAPEM)
	if in.Facility < 0 || in.Facility > 23 {
		return in, ValidationError{"facility ligt tussen 0 en 23 (16 is local0)"}
	}
	if in.Address == "" {
		if in.Enabled {
			return in, ValidationError{"vul het adres van de syslog-server in (host of host:poort)"}
		}
		return in, nil
	}
	if _, _, err := net.SplitHostPort(in.Address); err != nil {
		port := "514"
		if in.TLS {
			port = "6514"
		}
		in.Address = net.JoinHostPort(in.Address, port)
	}
	host, port, err := net.SplitHostPort(in.Address)
	if err != nil || host == "" || port == "" || strings.ContainsAny(host, " /") {
		return in, ValidationError{"adres als host:poort, bijvoorbeeld siem.thuis:6514"}
	}
	if in.CAPEM != "" {
		if !in.TLS {
			return in, ValidationError{"een CA-certificaat hoort bij TLS"}
		}
		if !x509.NewCertPool().AppendCertsFromPEM([]byte(in.CAPEM)) {
			return in, ValidationError{"het CA-certificaat is geen geldig PEM-certificaat"}
		}
	}
	return in, nil
}

// Update bewaart de instellingen. Bij het aanzetten begint het doorsturen
// bij nu: het oude logboek gaat niet in één keer mee.
func (s *Service) Update(ctx context.Context, actor events.Actor, in Settings) (State, error) {
	in, err := normalize(in)
	if err != nil {
		return State{}, err
	}
	prev, err := s.Get(ctx)
	if err != nil {
		return State{}, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE syslog_forward SET enabled = $1, address = $2, use_tls = $3, ca_pem = $4, facility = $5,
		cursor = CASE WHEN $1 AND NOT enabled THEN (SELECT coalesce(max(id), 0) FROM events) ELSE cursor END,
		last_error = CASE WHEN $1 THEN last_error ELSE '' END,
		failing_since = CASE WHEN $1 THEN failing_since END, updated_at = now()`,
		in.Enabled, in.Address, in.TLS, in.CAPEM, in.Facility); err != nil {
		return State{}, err
	}
	s.closeConn()
	if s.ev != nil {
		_ = s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "settings", SubjectID: "syslog", Action: "audit.syslog_updated",
			Payload: map[string]any{"enabled": in.Enabled, "address": in.Address, "tls": in.TLS, "facility": in.Facility,
				"ca_changed": in.CAPEM != prev.CAPEM, "was_enabled": prev.Enabled}})
	}
	return s.Get(ctx)
}

// Test stuurt één testbericht met de opgegeven instellingen, over een
// eigen verbinding.
func (s *Service) Test(ctx context.Context, in Settings, user string) error {
	in, err := normalize(in)
	if err != nil {
		return err
	}
	if in.Address == "" {
		return ValidationError{"vul het adres van de syslog-server in"}
	}
	c, err := dial(ctx, in)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	_ = c.SetWriteDeadline(time.Now().Add(writeTimeout))
	_, err = c.Write(Frame(Format(testEntry(s.Now(), user), in.Facility, s.host)))
	return err
}

func dial(ctx context.Context, in Settings) (net.Conn, error) {
	d := &net.Dialer{Timeout: dialTimeout}
	if !in.TLS {
		c, err := d.DialContext(ctx, "tcp", in.Address)
		if err != nil {
			return nil, fmt.Errorf("verbinden met %s: %w", in.Address, err)
		}
		return c, nil
	}
	host, _, _ := net.SplitHostPort(in.Address)
	cfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if in.CAPEM != "" {
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM([]byte(in.CAPEM))
		cfg.RootCAs = pool
	}
	c, err := (&tls.Dialer{NetDialer: d, Config: cfg}).DialContext(ctx, "tcp", in.Address)
	if err != nil {
		return nil, fmt.Errorf("TLS-verbinding met %s: %w", in.Address, err)
	}
	return c, nil
}

func (s *Service) closeConn() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
}

// Loop stuurt elke paar seconden wat er nieuw is.
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTicker(Every)
	defer t.Stop()
	defer s.closeConn()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if _, err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("sending the audit log to syslog", "err", err)
		}
	}
}

// Attention zegt wat er mis is voor Wat moet ik doen (backlog 31): faalt
// het al FailAfter, of lopen er meer dan BehindMax regels achter. red is
// true na een uur fouten.
func (s *Service) Attention(ctx context.Context) (title, detail string, red, ok bool) {
	st, err := s.Get(ctx)
	if err != nil || !st.Enabled {
		return "", "", false, false
	}
	now := s.Now()
	if st.FailingSince != nil && now.Sub(*st.FailingSince) >= FailAfter {
		mins := int(now.Sub(*st.FailingSince).Minutes())
		return fmt.Sprintf("Logboek komt al %d minuten niet aan bij syslog", mins),
			fmt.Sprintf("%s; %d regels wachten", st.LastError, st.Behind), now.Sub(*st.FailingSince) >= time.Hour, true
	}
	if st.Behind > BehindMax {
		return fmt.Sprintf("Doorsturen naar syslog loopt %d regels achter", st.Behind), "naar " + st.Address, false, true
	}
	return "", "", false, false
}

const (
	// FailAfter: zo lang mag het doorsturen falen voor het in Wat moet ik
	// doen komt.
	FailAfter = 10 * time.Minute
	// BehindMax: zoveel regels mogen er wachten.
	BehindMax = 1000
)

// Tick stuurt één portie en geeft hoeveel regels er vertrokken. Met twee
// servers stuurt er maar één tegelijk: de rij staat vast tijdens de ronde.
func (s *Service) Tick(ctx context.Context) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	st, err := scanState(tx.QueryRow(ctx, stateSQL+` FOR UPDATE SKIP LOCKED`))
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil // de andere server is bezig
	}
	if err != nil {
		return 0, err
	}
	if !st.Enabled || st.Address == "" {
		s.closeConn()
		return 0, nil
	}
	entries, err := s.audit.After(ctx, st.Cursor, s.Now().Add(-lag), batch)
	if err != nil || len(entries) == 0 {
		return 0, err
	}
	sent, sendErr := s.send(ctx, st.Settings, entries)
	now := s.Now()
	if sent > 0 {
		if _, err := tx.Exec(ctx, `UPDATE syslog_forward SET cursor = $1, sent_total = sent_total + $2, last_sent_at = $3`,
			entries[sent-1].ID, sent, now); err != nil {
			return 0, err
		}
	}
	if sendErr != nil {
		if _, err := tx.Exec(ctx, `UPDATE syslog_forward SET last_error = $1, last_error_at = $2, failing_since = coalesce(failing_since, $2)`, sendErr.Error(), now); err != nil {
			return 0, err
		}
	} else if st.LastError != "" || st.FailingSince != nil {
		if _, err := tx.Exec(ctx, `UPDATE syslog_forward SET last_error = '', failing_since = NULL`); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return sent, sendErr
}

// send schrijft de regels over de open verbinding (of een nieuwe) en geeft
// hoeveel er zeker vertrokken.
func (s *Service) send(ctx context.Context, in Settings, entries []audit.Entry) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := fmt.Sprintf("%s|%v|%s", in.Address, in.TLS, in.CAPEM)
	if s.conn != nil && s.connKey != key {
		_ = s.conn.Close()
		s.conn = nil
	}
	if s.conn == nil {
		c, err := dial(ctx, in)
		if err != nil {
			return 0, err
		}
		s.conn, s.connKey = c, key
	}
	for i, e := range entries {
		_ = s.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
		if _, err := s.conn.Write(Frame(Format(e, in.Facility, s.host))); err != nil {
			_ = s.conn.Close()
			s.conn = nil
			return i, fmt.Errorf("schrijven naar %s: %w", in.Address, err)
		}
	}
	return len(entries), nil
}
