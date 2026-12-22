package meldcentrum

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/mailrelay"
	"github.com/Jonasz1996/clusterforge/internal/notify"
)

// NtfyFailsBefore: na zoveel mislukte controles na elkaar (een per minuut)
// telt ntfy als plat.
const NtfyFailsBefore = 3

// Loop is de lus centralemeldingen: elke minuut ntfy controleren, de
// Zabbix-problemen doorsturen en oude problemen opruimen.
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTimer(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("central notifications: round failed", "err", err)
		}
		t.Reset(s.Every)
	}
}

// Tick is één ronde.
func (s *Service) Tick(ctx context.Context) error {
	st, err := s.Load(ctx)
	if err != nil {
		return err
	}
	relay, ok := s.central(ctx)
	var msgs []notify.Message
	if st.WatchNtfy && ok {
		msgs = append(msgs, s.watchNtfy(ctx, relay)...)
		msgs = append(msgs, s.watchRefused(ctx, relay)...)
	}
	if st.Zabbix && (s.ZabbixOn == nil || s.ZabbixOn()) {
		zm, err := s.zabbixMessages(ctx, st)
		if err != nil {
			s.log.Warn("centrale meldingen: Zabbix", "err", err)
		}
		msgs = append(msgs, zm...)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM notify_problems WHERE coalesce(resolved_at, last_at) < $1`, s.Now().Add(-30*24*time.Hour)); err != nil {
		s.log.Warn("centrale meldingen: opruimen", "err", err)
	}
	exp, err := s.expired(ctx)
	if err != nil {
		s.log.Warn("centrale meldingen: verlopen problemen", "err", err)
	}
	msgs = append(msgs, exp...)
	if len(msgs) == 0 || s.Notify == nil {
		return nil
	}
	return s.Notify.Push(ctx, msgs)
}

// openKeys geeft de open problemen met dit begin van de sleutel.
func (s *Service) openKeys(ctx context.Context, prefix string) (map[string]Problem, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+problemCols+` FROM notify_problems WHERE resolved_at IS NULL AND starts_with(key, $1)`, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Problem{}
	for rows.Next() {
		p, err := scanProblem(rows)
		if err != nil {
			return nil, err
		}
		out[p.Key] = p
	}
	return out, rows.Err()
}

// health vraagt /v1/health; nil is gezond.
func (s *Service) health(ctx context.Context, base string) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/v1/health", nil)
	if err != nil {
		return err
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var h struct {
		Healthy bool `json:"healthy"`
	}
	if json.Unmarshal(b, &h) != nil || !h.Healthy {
		return errors.New("ntfy zegt dat hij niet gezond is")
	}
	return nil
}

// watchNtfy controleert ntfy op het VIP. Pas na drie mislukte controles
// is het een probleem (prioriteit 5, ook via mail); gezond sluit het.
func (s *Service) watchNtfy(ctx context.Context, relay mailrelay.Central) []notify.Message {
	err := s.health(ctx, relay.Internal)
	s.mu.Lock()
	s.ntfyAt = s.Now()
	if err == nil {
		s.ntfyFails, s.ntfyErr, s.ntfyOK = 0, "", true
	} else {
		s.ntfyFails++
		s.ntfyErr, s.ntfyOK = err.Error(), false
	}
	fails := s.ntfyFails
	s.mu.Unlock()
	key := "ntfy:" + relay.Cluster.String()
	open, oerr := s.openKeys(ctx, key)
	if oerr != nil {
		return nil
	}
	_, isOpen := open[key]
	switch {
	case err != nil && fails >= NtfyFailsBefore && !isOpen:
		// Antwoordt een node nog wel, dan zit het probleem bij het VIP.
		var alive []string
		for _, n := range relay.Nodes {
			if s.health(ctx, "http://"+n) == nil {
				alive = append(alive, n)
			}
		}
		body := fmt.Sprintf("ClusterForge kreeg %d keer na elkaar geen antwoord van ntfy op %s: %s. Pushmeldingen komen nu niet aan; zware meldingen gaan via mail en de andere kanalen.",
			fails, relay.Internal, err.Error())
		if len(alive) > 0 {
			body += " Op " + strings.Join(alive, ", ") + " antwoordt ntfy wel: kijk of keepalived het VIP heeft."
		}
		return []notify.Message{{Title: "ntfy op " + relay.Name + " antwoordt niet", Body: body, Event: EventNtfyDown,
			Key: key, Resolvable: true, Cluster: relay.Cluster.String(), Tags: []string{"rotating_light"}, At: s.Now()}}
	case err == nil && isOpen:
		return []notify.Message{{Title: "ntfy werkt weer", Body: "ntfy op " + relay.Internal + " antwoordt weer.", Event: EventNtfyDown,
			Key: key, Resolvable: true, Resolve: true, Cluster: relay.Cluster.String(), At: s.Now()}}
	}
	return nil
}

// watchRefused: een ntfy-kanaal naar de relay dat drie keer na elkaar
// faalt (verkeerd token, ACL), terwijl ntfy wel antwoordt.
func (s *Service) watchRefused(ctx context.Context, relay mailrelay.Central) []notify.Message {
	if s.Notify == nil {
		return nil
	}
	chans, status, err := s.Notify.Channels(ctx)
	if err != nil {
		return nil
	}
	open, err := s.openKeys(ctx, "ntfy-refused:")
	if err != nil {
		return nil
	}
	var out []notify.Message
	for _, c := range chans {
		host, _, _ := strings.Cut(c.Target, "/")
		if c.Kind != "ntfy" || !strings.EqualFold(host, relay.Host) {
			continue
		}
		key := "ntfy-refused:" + c.ID
		st := status[c.ID]
		_, isOpen := open[key]
		switch {
		case st.Fails >= 3 && !st.Test && !isOpen && s.ntfyHealthy():
			out = append(out, notify.Message{Title: "ntfy weigert de meldingen van kanaal " + c.Name, Event: EventNtfyRefused, Key: key, Resolvable: true,
				Body:    fmt.Sprintf("De laatste %d afleveringen mislukten (%s), terwijl ntfy wel antwoordt. Kijk het token na: Postfix-relay → ntfy → Meldingen hierheen sturen.", st.Fails, st.Error),
				Cluster: relay.Cluster.String(), Tags: []string{"warning"}, At: s.Now()})
		case st.OK && isOpen:
			out = append(out, notify.Message{Title: "ntfy aanvaardt kanaal " + c.Name + " weer", Event: EventNtfyRefused, Key: key,
				Resolvable: true, Resolve: true, Cluster: relay.Cluster.String(), At: s.Now()})
		}
	}
	return out
}

func (s *Service) ntfyHealthy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ntfyOK
}

// expiredBatch is het grootste aantal verlopen problemen dat één ronde sluit
// (de eerste ronde na de update mag de gsm niet overspoelen).
const expiredBatch = 25

// expired sluit een alarm zonder eigen "voorbij"-melding dat Expire lang
// niet terugkwam, met een "Opgelost" onder dezelfde probleem-ID. Webcheck
// 14/12: ClusterForge zag zo'n probleem na 6 uur als voorbij, maar zei het
// niet; het meldingscentrum van media hield er 89 open.
func (s *Service) expired(ctx context.Context) ([]notify.Message, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+problemCols+` FROM notify_problems
		WHERE resolved_at IS NULL AND NOT resolvable AND last_at < $1 ORDER BY last_at LIMIT $2`, s.Now().Add(-Expire), expiredBatch)
	if err != nil {
		return nil, err
	}
	ps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Problem, error) { return scanProblem(r) })
	if err != nil {
		return nil, err
	}
	var out []notify.Message
	for _, p := range ps {
		cluster := ""
		if p.Cluster != nil {
			cluster = p.Cluster.String()
		}
		out = append(out, notify.Message{Title: "Verlopen", Event: p.Event, Key: p.Key, Resolvable: true, Resolve: true, Cluster: cluster,
			Body: "Niet meer gezien sinds " + p.LastAt.In(s.Loc).Format("02/01 15:04") + "; vanzelf gesloten."})
	}
	return out, nil
}
