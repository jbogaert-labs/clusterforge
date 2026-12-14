package meldcentrum

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/notify"
)

// Route is het kanaal van één cluster.
type Route struct {
	ClusterID string `json:"cluster_id"`
	Name      string `json:"name"`
	Template  string `json:"template"`
	// App is de app van de template (leeg als er geen is); Override de
	// eigen keuze; Topic waar het nu naartoe gaat ("" = kanaal zelf).
	App      string `json:"app"`
	Override string `json:"override"`
	Topic    string `json:"topic"`
}

// NtfyStatus is de ntfy van de relay.
type NtfyStatus struct {
	Found   bool       `json:"found"`
	Cluster string     `json:"cluster,omitempty"`
	Name    string     `json:"name,omitempty"`
	URL     string     `json:"url,omitempty"`
	Topic   string     `json:"topic,omitempty"`
	Healthy *bool      `json:"healthy,omitempty"`
	Fails   int        `json:"fails"`
	Error   string     `json:"error,omitempty"`
	Checked *time.Time `json:"checked_at,omitempty"`
}

// MailStatus is het vangnet.
type MailStatus struct {
	To     []string   `json:"to"`
	Sender string     `json:"sender"`
	LastAt *time.Time `json:"last_at,omitempty"`
	Error  string     `json:"error,omitempty"`
}

// Status is alles wat de pagina Centrale meldingen toont.
type Status struct {
	Settings Settings     `json:"settings"`
	Ntfy     NtfyStatus   `json:"ntfy"`
	Mail     MailStatus   `json:"mail"`
	Routes   []Route      `json:"routes"`
	Open     []Problem    `json:"open"`
	Recent   []Problem    `json:"recent"`
	Table    []Level      `json:"table"`
	Zabbix   ZabbixStatus `json:"zabbix"`
	// ZabbixActions: Zabbix-acties die zelf berichten sturen (dubbel met
	// ClusterForge); ZabbixActionsError als dat niet te lezen was.
	ZabbixActions      []string `json:"zabbix_actions"`
	ZabbixActionsError string   `json:"zabbix_actions_error,omitempty"`
}

// Status geeft de stand.
func (s *Service) Status(ctx context.Context) (Status, error) {
	st, err := s.Load(ctx)
	if err != nil {
		return Status{}, err
	}
	out := Status{Settings: st, Table: Table, Routes: []Route{}, Open: []Problem{}, Recent: []Problem{}, ZabbixActions: []string{}}
	relay, ok := s.central(ctx)
	s.mu.Lock()
	out.Ntfy = NtfyStatus{Found: ok, Fails: s.ntfyFails, Error: s.ntfyErr}
	if !s.ntfyAt.IsZero() {
		at, h := s.ntfyAt, s.ntfyOK
		out.Ntfy.Checked, out.Ntfy.Healthy = &at, &h
	}
	out.Mail = MailStatus{Error: s.mailErr}
	if !s.mailAt.IsZero() {
		at := s.mailAt
		out.Mail.LastAt = &at
	}
	out.Zabbix = s.zbx
	s.mu.Unlock()
	if out.Zabbix.CoveredSamples == nil {
		out.Zabbix.CoveredSamples = []string{}
	}
	if ok {
		out.Ntfy.Cluster, out.Ntfy.Name, out.Ntfy.URL, out.Ntfy.Topic = relay.Cluster.String(), relay.Name, relay.Internal, relay.Topic
		out.Mail.Sender = relay.Sender
	} else {
		s.relayMu.Lock()
		out.Ntfy.Error = s.relayErr
		s.relayMu.Unlock()
	}
	out.Mail.To = recipients(st, relay)
	if out.Mail.To == nil {
		out.Mail.To = []string{}
	}
	r, err := s.router(ctx, st)
	if err != nil {
		return out, err
	}
	for id, c := range r.clusters {
		out.Routes = append(out.Routes, Route{ClusterID: id, Name: c.name, Template: c.template, App: AppOf(c.template), Override: st.Topics[id], Topic: r.topic(id)})
	}
	sort.Slice(out.Routes, func(i, j int) bool { return strings.ToLower(out.Routes[i].Name) < strings.ToLower(out.Routes[j].Name) })
	now := s.Now()
	rows, err := s.pool.Query(ctx, `SELECT `+problemCols+` FROM notify_problems
		WHERE resolved_at IS NULL OR resolved_at > $1 ORDER BY coalesce(resolved_at, last_at) DESC LIMIT 200`, now.Add(-24*time.Hour))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		p, err := scanProblem(rows)
		if err != nil {
			return out, err
		}
		if p.open(now) {
			out.Open = append(out.Open, p)
		} else if p.ResolvedAt != nil && p.Event != eventBaseline {
			out.Recent = append(out.Recent, p)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	sort.SliceStable(out.Open, func(i, j int) bool { return out.Open[i].Priority > out.Open[j].Priority })
	if st.Zabbix && s.Zabbix != nil && (s.ZabbixOn == nil || s.ZabbixOn()) {
		if _, _, configured := s.Zabbix.Current(); configured {
			acts, err := s.Zabbix.MessageActions(ctx)
			if err != nil {
				out.ZabbixActionsError = err.Error()
			}
			for _, a := range acts {
				out.ZabbixActions = append(out.ZabbixActions, a.Name)
			}
		}
	}
	return out, nil
}

// Resolve sluit een open probleem met de hand (bv. een alarm dat
// ClusterForge niet zelf kan sluiten); er gaat een Opgelost-bericht uit.
func (s *Service) Resolve(ctx context.Context, id string) error {
	var key, event, cluster string
	err := s.pool.QueryRow(ctx, `SELECT key, event, coalesce(cluster_id::text, '') FROM notify_problems WHERE id = $1 AND resolved_at IS NULL`, id).Scan(&key, &event, &cluster)
	if err != nil {
		return &FieldError{"geen open probleem " + id}
	}
	if s.Notify == nil {
		return nil
	}
	return s.Notify.Push(ctx, []notify.Message{{Title: "Opgelost", Event: event, Key: key, Resolvable: true, Resolve: true, Cluster: cluster,
		Body: "Met de hand gesloten in ClusterForge.", At: s.Now()}})
}

// TestProblem stuurt een testprobleem (prioriteit 3) naar het kanaal van
// een cluster ("" is het kanaal voor de rest). Sluiten op de pagina geeft
// Opgelost met dezelfde ID: zo zie je op de gsm dat de melding vervangen
// wordt.
func (s *Service) TestProblem(ctx context.Context, cluster string) (string, error) {
	if s.Notify == nil {
		return "", &FieldError{"meldingen staan uit op deze server"}
	}
	key := "test:" + cluster + ":" + s.Now().Format("20060102150405")
	m := notify.Message{Title: "Testprobleem van de centrale meldingen", Event: "test.problem", Key: key, Resolvable: true, Priority: PrioWarning,
		Cluster: cluster, Tags: []string{"test_tube"}, At: s.Now(),
		Body: "Zo komt een inframelding van ClusterForge binnen. Sluit het op de pagina Centrale meldingen: dan vervangt Opgelost deze melding."}
	if err := s.Notify.Push(ctx, []notify.Message{m}); err != nil {
		return "", err
	}
	return ProblemID(key), nil
}
