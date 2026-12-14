package meldcentrum

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/notify"
	"github.com/Jonasz1996/clusterforge/internal/zabbixmon"
)

// Zabbix en ClusterForge, zonder overlap (voorstel 8/12):
//
// Zabbix gaat niet op in ClusterForge: het blijft de meetmotor voor wat
// ClusterForge niet ziet (switches, UPS, printers, hosts zonder agent,
// SNMP, en op de nodes CPU, geheugen, netwerk en eigen app-items). Zabbix
// stuurt zelf geen meldingen meer; ClusterForge leest de problemen en stuurt
// alleen wat het niet al zelf meldt, naar het kanaal van de app, met dezelfde
// probleem-ID en Opgelost. Eén uitzondering: de Zabbix-actie die meldt dat
// ClusterForge zelf plat ligt, blijft (dan kan ClusterForge niets sturen).

// coveredRe zijn Zabbix-problemen op ClusterForge-nodes die ClusterForge
// zelf al meldt: node of agent onbereikbaar, schijf vol, systemd-diensten,
// databases en replicatie, certificaten.
var coveredRe = regexp.MustCompile(`(?i)(agent (is )?not available|unavailable by icmp|unreachable|no data (received|for)|nodata|` +
	`disk space|space is (critically )?low|free inodes|filesystem|fs \[|/: |` +
	`systemd|service .*(not running|is down|failed)|unit .*failed|` +
	`mysql|mariadb|galera|wsrep|postgres|patroni|replicat|` +
	`certificate|ssl cert)`)

// coveredTags: componenten die ClusterForge zelf bewaakt.
var coveredTags = map[string]bool{"storage": true, "availability": true}

// Covered zegt of ClusterForge dit probleem zelf al meldt: alleen als
// elke host een ClusterForge-node is.
func Covered(p zabbixmon.Problem) bool {
	if len(p.Hosts) == 0 {
		return false
	}
	for _, h := range p.Hosts {
		if h.Node == nil {
			return false
		}
	}
	if coveredRe.MatchString(p.Name) {
		return true
	}
	return slices.ContainsFunc(p.Tags, func(t zabbixmon.Tag) bool {
		return strings.EqualFold(t.Tag, "component") && coveredTags[strings.ToLower(t.Value)]
	})
}

// ZabbixStatus is wat de laatste ronde met Zabbix deed.
type ZabbixStatus struct {
	At        *time.Time `json:"at"`
	Forwarded int        `json:"forwarded"`
	// Covered: open problemen die niet doorgaan omdat ClusterForge ze zelf
	// meldt; de eerste namen als voorbeeld.
	Covered        int      `json:"covered"`
	CoveredSamples []string `json:"covered_samples"`
	Below          int      `json:"below"`
	Error          string   `json:"error,omitempty"`
}

// eventBaseline: een Zabbix-probleem dat al openstond toen de plugin aan
// ging; het wordt bijgehouden zonder melding.
const eventBaseline = "zabbix.problem_baseline"

var zabbixLabel = []string{"niet ingedeeld", "informatie", "waarschuwing", "gemiddeld", "hoog", "ramp"}

// zabbixMessages maakt de meldingen van nieuwe en opgeloste
// Zabbix-problemen. Een probleem dat al open staat, komt niet nog eens.
func (s *Service) zabbixMessages(ctx context.Context, st Settings) ([]notify.Message, error) {
	if s.Zabbix == nil {
		return nil, nil
	}
	snap, _, ok := s.Zabbix.Current()
	now := s.Now()
	stat := ZabbixStatus{CoveredSamples: []string{}}
	defer func() {
		s.mu.Lock()
		s.zbx = stat
		s.mu.Unlock()
	}()
	if !ok || snap == nil {
		stat.Error = "nog geen stand van Zabbix (API niet ingesteld of eerste ronde loopt)"
		return nil, nil
	}
	// Een oude stand (Zabbix onbereikbaar) sluit niets: anders zou alles
	// onterecht Opgelost krijgen.
	if now.Sub(snap.At) > 5*time.Minute {
		stat.Error = "de laatste stand van Zabbix is ouder dan 5 minuten"
		return nil, nil
	}
	at := snap.At
	stat.At = &at
	open, err := s.openKeys(ctx, "zabbix:")
	if err != nil {
		return nil, err
	}
	var out []notify.Message
	cur := map[string]bool{}
	for _, p := range snap.Problems {
		if p.Suppressed {
			continue
		}
		sev := min(max(p.Severity, 0), 5)
		if sev < st.ZabbixFrom {
			stat.Below++
			continue
		}
		if Covered(p) {
			stat.Covered++
			if len(stat.CoveredSamples) < 5 {
				stat.CoveredSamples = append(stat.CoveredSamples, p.Name)
			}
			continue
		}
		key := "zabbix:" + p.EventID
		cur[key] = true
		stat.Forwarded++
		if _, ok := open[key]; ok {
			continue
		}
		var hosts []string
		cluster := ""
		for _, h := range p.Hosts {
			name := h.Name
			if h.Node != nil {
				name = h.Node.Hostname
				if cluster == "" && h.Node.ClusterID != nil {
					cluster = h.Node.ClusterID.String()
				}
			}
			hosts = append(hosts, name)
		}
		m := notify.Message{Title: "Zabbix (" + zabbixLabel[sev] + "): " + p.Name, Event: "zabbix.problem_started",
			Body: "Op " + strings.Join(hosts, ", ") + ".", Priority: ZabbixPriority(sev), Key: key, Resolvable: true,
			Cluster: cluster, Tags: []string{"rotating_light"}, At: now}
		if p.Opdata != "" {
			m.Body += " " + p.Opdata
		}
		// Bij de eerste keer (plugin net aan) gaan oude problemen niet als
		// nieuwe melding: ze worden stil bijgehouden en krijgen wel Opgelost.
		if now.Sub(p.Since) > time.Hour && !s.known(ctx, key) {
			s.baseline(ctx, m, p.Since)
			continue
		}
		out = append(out, m)
	}
	for key, p := range open {
		if cur[key] {
			continue
		}
		if p.Event == eventBaseline {
			// Nooit gemeld, dan ook geen Opgelost.
			_, _ = s.pool.Exec(ctx, `UPDATE notify_problems SET resolved_at = $2 WHERE key = $1`, key, now)
			continue
		}
		out = append(out, notify.Message{Title: "Zabbix opgelost", Event: "zabbix.problem_resolved", Key: key, Resolvable: true, Resolve: true,
			Body: "", Cluster: clusterText(p), At: now})
	}
	return out, nil
}

func clusterText(p Problem) string {
	if p.Cluster == nil {
		return ""
	}
	return p.Cluster.String()
}

// known: de sleutel staat al in de tabel (open of niet).
func (s *Service) known(ctx context.Context, key string) bool {
	var n int
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FROM notify_problems WHERE key = $1`, key).Scan(&n)
	return n > 0
}

// baseline houdt een bestaand probleem bij zonder melding.
func (s *Service) baseline(ctx context.Context, m notify.Message, since time.Time) {
	var cluster any
	if m.Cluster != "" {
		cluster = m.Cluster
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO notify_problems (`+problemCols+`) VALUES ($1,$2,'',$3,$4,$5,$6,true,$7::uuid,$8,$9,$9,1,NULL,NULL)
		ON CONFLICT (key) DO NOTHING`, m.Key, ProblemID(m.Key), m.Title, m.Body, eventBaseline, m.Priority, cluster, since, s.Now()); err != nil {
		s.log.Warn("centrale meldingen: Zabbix-probleem bijhouden", "key", m.Key, "err", err)
	}
}
