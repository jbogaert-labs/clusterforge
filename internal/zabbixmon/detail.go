package zabbixmon

import (
	"context"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/zabbixagent"
)

// Probleemdetail (backlog 5, gap 2 uit de Zabbix-analyse): wat er met een
// probleem gebeurde (bevestigingen, berichten, ernst, sluiten), door wie en
// wanneer, zodat een collega ziet wat al gedaan is. Wat ClusterForge vlak
// ervoor veranderde, voegt de server toe uit het logboek.

// HistoryItem is één actie op een probleem in Zabbix.
type HistoryItem struct {
	At      time.Time `json:"at"`
	User    string    `json:"user"`
	Actions []string  `json:"actions"`
	Message string    `json:"message,omitempty"`
}

// Detail is een probleem met zijn geschiedenis.
type Detail struct {
	Problem  Problem       `json:"problem"`
	Open     bool          `json:"open"`
	Resolved *time.Time    `json:"resolved_at"`
	History  []HistoryItem `json:"history"`
}

type rawAck struct {
	Clock       zint   `json:"clock"`
	Message     string `json:"message"`
	Action      zint   `json:"action"`
	OldSeverity zint   `json:"old_severity"`
	NewSeverity zint   `json:"new_severity"`
	Username    string `json:"username"`
	Name        string `json:"name"`
	Surname     string `json:"surname"`
}

type rawEventDetail struct {
	EventID      string   `json:"eventid"`
	ObjectID     string   `json:"objectid"`
	Clock        zint     `json:"clock"`
	Name         string   `json:"name"`
	Severity     zint     `json:"severity"`
	Acknowledged zint     `json:"acknowledged"`
	Suppressed   zint     `json:"suppressed"`
	Opdata       string   `json:"opdata"`
	REventID     string   `json:"r_eventid"`
	Tags         []rawTag `json:"tags"`
	Hosts        []struct {
		HostID string `json:"hostid"`
		Name   string `json:"name"`
	} `json:"hosts"`
	Acks []rawAck `json:"acknowledges"`
}

// ackActions zet de bits van een actie om in woorden.
func ackActions(a rawAck) []string {
	var out []string
	bit := func(b int64) bool { return int64(a.Action)&b != 0 }
	if bit(ackAcknowledge) {
		out = append(out, "bevestigd")
	}
	if bit(16) {
		out = append(out, "bevestiging ingetrokken")
	}
	if bit(ackChangeSeverity) {
		from, to := min(max(int(a.OldSeverity), 0), 5), min(max(int(a.NewSeverity), 0), 5)
		out = append(out, "ernst van "+severityName[from]+" naar "+severityName[to])
	}
	if bit(32) {
		out = append(out, "onderdrukt")
	}
	if bit(64) {
		out = append(out, "niet meer onderdrukt")
	}
	if bit(ackClose) {
		out = append(out, "gesloten")
	}
	if len(out) == 0 && bit(ackMessage) {
		out = append(out, "bericht")
	}
	return out
}

func ackUser(a rawAck) string {
	full := strings.TrimSpace(a.Name + " " + a.Surname)
	switch {
	case a.Username != "" && full != "":
		return full + " (" + a.Username + ")"
	case a.Username != "":
		return a.Username
	case full != "":
		return full
	}
	return "onbekend"
}

// ProblemDetail leest een probleem (open of opgelost) met zijn geschiedenis
// uit Zabbix.
func (s *Service) ProblemDetail(ctx context.Context, eventID string) (Detail, error) {
	api, _, err := s.Client(ctx)
	if err != nil {
		return Detail{}, err
	}
	if api == nil {
		return Detail{}, zabbixagent.ErrNotConfigured
	}
	var evs []rawEventDetail
	if err := api.Call(ctx, "event.get", map[string]any{
		"eventids":            []string{eventID},
		"output":              []string{"eventid", "objectid", "clock", "name", "severity", "acknowledged", "suppressed", "opdata", "r_eventid"},
		"selectTags":          []string{"tag", "value"},
		"selectHosts":         []string{"hostid", "name"},
		"select_acknowledges": "extend",
		"source":              0,
		"object":              0,
	}, &evs); err != nil {
		return Detail{}, err
	}
	if len(evs) == 0 {
		return Detail{}, ErrNotFound
	}
	e := evs[0]
	d := Detail{History: []HistoryItem{}}
	// Het open probleem uit de laatste ronde heeft de koppeling met de nodes.
	s.mu.RLock()
	if s.snap != nil {
		for _, p := range s.snap.Problems {
			if p.EventID == eventID {
				d.Problem, d.Open = p, true
			}
		}
	}
	links := map[string]*NodeLink{}
	if s.snap != nil {
		for _, h := range s.snap.Hosts {
			links[h.HostID] = h.Node
		}
	}
	s.mu.RUnlock()
	if !d.Open {
		p := Problem{EventID: e.EventID, TriggerID: e.ObjectID, Name: e.Name, Severity: int(e.Severity),
			Acknowledged: e.Acknowledged == 1, Suppressed: e.Suppressed == 1, Opdata: e.Opdata, Tags: []Tag{}, Hosts: []HostRef{}}
		if t := e.Clock.time(); t != nil {
			p.Since = *t
		}
		for _, t := range e.Tags {
			p.Tags = append(p.Tags, Tag(t))
		}
		for _, h := range e.Hosts {
			p.Hosts = append(p.Hosts, HostRef{HostID: h.HostID, Name: h.Name, Node: links[h.HostID]})
		}
		d.Problem = p
		d.Open = e.REventID == "" || e.REventID == "0"
	}
	if e.REventID != "" && e.REventID != "0" {
		var rec []struct {
			Clock zint `json:"clock"`
		}
		if err := api.Call(ctx, "event.get", map[string]any{"eventids": []string{e.REventID}, "output": []string{"clock"}}, &rec); err == nil && len(rec) > 0 {
			d.Resolved = rec[0].Clock.time()
		}
		d.Open = false
	}
	for _, a := range e.Acks {
		at := time.Unix(int64(a.Clock), 0)
		d.History = append(d.History, HistoryItem{At: at, User: ackUser(a), Actions: ackActions(a), Message: strings.TrimSpace(a.Message)})
	}
	// Oudste eerst, zoals een verloop.
	for i, j := 0, len(d.History)-1; i < j; i, j = i+1, j-1 {
		d.History[i], d.History[j] = d.History[j], d.History[i]
	}
	return d, nil
}
