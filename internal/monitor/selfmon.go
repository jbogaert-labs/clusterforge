package monitor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Self-monitoring (step 15 of the monitoring plan). The monitoring watches
// its own parts with built-in items (proxies, the backlog in NATS, the disk
// of VictoriaMetrics and VictoriaLogs next to every proxy, the length of a
// round), and keeps a dead man's switch: after every round the engine
// schedules an alarm on the ntfy channels a few minutes ahead, replacing
// the previous one (same ntfy sequence ID). When no server runs rounds
// any more, nothing replaces it and the alarm arrives, from ntfy, without
// ClusterForge.

const (
	// HeartbeatSeq is the ntfy sequence ID of the dead man's switch.
	HeartbeatSeq   = "cf-monitor-deadman"
	heartbeatEvery = time.Minute
	// engineHealthKey is the key of EngineHealth in mon_settings.
	engineHealthKey = "engine"
)

// HeartbeatFunc schedules a message on the ntfy channels after "in",
// replacing the one with the same seq; it gives how many channels took it.
// Without channels it goes to every ntfy channel.
type HeartbeatFunc func(ctx context.Context, channels []string, seq string, in time.Duration, title, body string) (int, error)

// SetHeartbeat gives the dead man's switch and how to cancel it
// (notify.Service.Heartbeat and CancelHeartbeat).
func (s *Service) SetHeartbeat(f HeartbeatFunc, cancel func(ctx context.Context, seq string) error) {
	s.heartbeat, s.cancelHeartbeat = f, cancel
}

// SetBusHealth gives whether the NATS server of ClusterForge runs and the
// server itself is connected to it (agentbus.Bus.Healthy), for the item
// cf.mon.nats.down.
func (s *Service) SetBusHealth(f func() bool) { s.busHealthy = f }

// SetVersion gives the version of this server, for the item cf.mon.version.
func (s *Service) SetVersion(v string) { s.version = v }

// stopHeartbeat cancels the scheduled alarm: the monitoring stops on
// purpose (plugin off, or the switch turned off).
func (s *Service) stopHeartbeat(ctx context.Context) {
	if s.cancelHeartbeat == nil {
		return
	}
	if err := s.cancelHeartbeat(ctx, HeartbeatSeq); err != nil {
		s.log.Warn("monitoring: revoking the dead man's switch failed", "err", err)
	}
}

// EngineHealth is how the engine is doing, as the leader last wrote it.
type EngineHealth struct {
	Server    string    `json:"server"`
	LastRound time.Time `json:"last_round"`
	// RoundSeconds is how long the last round took.
	RoundSeconds float64 `json:"round_seconds"`
	// Heartbeat is the last dead man's switch sent, with the ntfy channels
	// that took it and the error, if any.
	HeartbeatAt       *time.Time `json:"heartbeat_at"`
	HeartbeatChannels int        `json:"heartbeat_channels"`
	HeartbeatError    string     `json:"heartbeat_error"`
}

// Health is the self-monitoring view.
type Health struct {
	Engine         *EngineHealth `json:"engine"`
	DeadmanMinutes int           `json:"deadman_minutes"`
	Proxies        []Proxy       `json:"proxies"`
}

// roundDone notes a finished round and, once a minute, writes the engine
// health and sends the dead man's switch.
func (s *Service) roundDone(ctx context.Context, start, end time.Time) {
	s.eng.mu.Lock()
	s.eng.lastRound, s.eng.roundTook = end, end.Sub(start)
	due := end.Sub(s.eng.healthAt) >= heartbeatEvery
	if due {
		s.eng.healthAt = end
	}
	s.eng.mu.Unlock()
	if !due {
		return
	}
	h := EngineHealth{Server: hostname(), LastRound: end, RoundSeconds: end.Sub(start).Seconds()}
	if s.heartbeat != nil {
		if st, err := s.Settings(ctx); err == nil && st.DeadmanMinutes > 0 {
			in := time.Duration(st.DeadmanMinutes) * time.Minute
			n, err := s.heartbeat(ctx, st.DeadmanChannels, HeartbeatSeq, in,
				"ClusterForge-monitoring staat stil",
				fmt.Sprintf("Sinds %s heeft geen enkele ClusterForge-server nog een monitoringronde gedraaid (laatste op %s). Kijk of de servers en de database werken; tot dan komen er geen alarmen.",
					end.Format("02/01 15:04"), h.Server))
			now := time.Now()
			h.HeartbeatAt, h.HeartbeatChannels = &now, n
			if err != nil {
				h.HeartbeatError = err.Error()
			} else if n == 0 {
				h.HeartbeatError = "geen ntfy-kanaal bij Meldingen"
			}
		}
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, engineHealthKey, js(h)); err != nil && ctx.Err() == nil {
		s.log.Warn("monitoring: saving the engine state failed", "err", err)
	}
}

func hostname() string {
	h, _ := os.Hostname()
	return h
}

// engineHealth reads what the engine last wrote; nil when it never ran.
func (s *Service) engineHealth(ctx context.Context) (*EngineHealth, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM mon_settings WHERE key = $1`, engineHealthKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var h EngineHealth
	unjs(raw, &h)
	return &h, nil
}

// Health gives the self-monitoring view.
func (s *Service) Health(ctx context.Context) (Health, error) {
	var out Health
	var err error
	if out.Engine, err = s.engineHealth(ctx); err != nil {
		return out, err
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return out, err
	}
	out.DeadmanMinutes = st.DeadmanMinutes
	out.Proxies, err = s.ListProxies(ctx)
	return out, err
}

// --- built-in items -----------------------------------------------------------------

// hostProxy finds the proxy that runs on the host: by node hostname, proxy
// name or address.
func (r *builtinRun) hostProxy(h *engHost) (*Proxy, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.proxies == nil {
		ps, err := r.s.ListProxies(r.ctx)
		if err != nil {
			return nil, err
		}
		r.proxies = ps
	}
	for i := range r.proxies {
		p := &r.proxies[i]
		if strings.EqualFold(p.Hostname, h.name) || strings.EqualFold(p.Name, h.name) || (h.address != "" && p.Address == h.address) {
			return p, nil
		}
	}
	return nil, errors.New("op deze host draait geen monitoringproxy")
}

func proxyAlive(r *builtinRun, h *engHost, _ []string) (string, error) {
	p, err := r.hostProxy(h)
	if err != nil {
		return "", err
	}
	if p.Alive {
		return "1", nil
	}
	return "0", nil
}

func proxyStat(r *builtinRun, h *engHost, params []string) (string, error) {
	p, err := r.hostProxy(h)
	if err != nil {
		return "", err
	}
	st := p.Stats
	disk := func(d *DiskStats, free bool) (string, error) {
		if d == nil {
			return "", errors.New("de proxy kent deze opslag niet (CF_MON_VM_URL of CF_MON_LOGS_URL)")
		}
		if free {
			return strconv.FormatInt(d.Free, 10), nil
		}
		return strconv.FormatInt(d.Data, 10), nil
	}
	switch param(params, 0) {
	case "nats_pending":
		return strconv.FormatInt(st.NATSPending, 10), nil
	case "checks":
		return strconv.FormatInt(st.Checks, 10), nil
	case "failures":
		return strconv.FormatInt(st.Failures, 10), nil
	case "syslog_dropped":
		return strconv.FormatInt(st.SyslogDropped, 10), nil
	case "vm_free":
		return disk(st.MetricsDisk, true)
	case "vm_data":
		return disk(st.MetricsDisk, false)
	case "vl_free":
		return disk(st.LogsDisk, true)
	case "vl_data":
		return disk(st.LogsDisk, false)
	}
	return "", fmt.Errorf("onbekende waarde %q (nats_pending, checks, failures, syslog_dropped, vm_free, vm_data, vl_free, vl_data)", param(params, 0))
}

func engineRound(r *builtinRun, _ *engHost, _ []string) (string, error) {
	r.s.eng.mu.Lock()
	d := r.s.eng.roundTook
	r.s.eng.mu.Unlock()
	return strconv.FormatFloat(d.Seconds(), 'f', 2, 64), nil
}

// natsDown says whether the NATS of ClusterForge does not work: 1, or 0
// when it does. Without NATS no agent and no proxy reaches the server, so
// nothing an agent measures comes in and every node looks offline, while
// the web interface and the engine go on. The engine asks the server it
// runs in, so the value is the same on every host: in a cluster only the
// node with the main VIP reports it and the others give 0, so that the
// problem shows once.
func natsDown(r *builtinRun, h *engHost, _ []string) (string, error) {
	if r.s.busHealthy == nil {
		return "", notApplicable("deze server zegt niet of NATS werkt")
	}
	if h.nodeID != nil && h.clusterID != nil {
		if main, err := r.holdsMain(h); err == nil && !main {
			return "0", nil
		}
	}
	if r.s.busHealthy() {
		return "0", nil
	}
	return "1", nil
}

// serverVersion is the version of the ClusterForge server that runs the
// monitoring: the one that serves. The engine asks the server it runs in,
// so the value is the same on every host. Every node of a ClusterForge
// cluster keeps it that way, also while it stands by: a node that takes
// the VIP over compares with what ran just before, not with what ran when
// it last carried the VIP.
func serverVersion(r *builtinRun, _ *engHost, _ []string) (string, error) {
	if r.s.version == "" {
		return "", notApplicable("deze server kent zijn versie niet")
	}
	return r.s.version, nil
}

// reporter says whether this host speaks for ClusterForge itself: 1 on
// the node with the main VIP of its cluster, where the server runs, and
// on every host outside a cluster; 0 on the other nodes. A rule on
// something every node sees alike, such as the version, reads it so that
// its problem shows once.
func reporter(r *builtinRun, h *engHost, _ []string) (string, error) {
	if h.nodeID != nil && h.clusterID != nil {
		if main, err := r.holdsMain(h); err == nil && !main {
			return "0", nil
		}
	}
	return "1", nil
}

// withoutTemplate gives the hosts no template applies to, for the host that
// reports them. In a cluster only the node with the main VIP reports, so
// the problem shows once and not on every ClusterForge node.
func (r *builtinRun) withoutTemplate(h *engHost) ([]string, error) {
	if h.nodeID != nil && h.clusterID != nil {
		if main, err := r.holdsMain(h); err == nil && !main {
			return nil, nil
		}
	}
	cfg := r.cfg
	if cfg == nil {
		var err error
		if cfg, err = r.s.loadConfig(r.ctx); err != nil {
			return nil, err
		}
	}
	return untemplated(cfg), nil
}

func init() {
	const g = "zelfbewaking"
	addBuiltin("cf.mon.hosts.untemplated", "cf.mon.hosts.untemplated", g, "Aantal hosts waarop geen enkele template van toepassing is, zodat ClusterForge er niets controleert. In een cluster telt alleen de node met de hoofd-VIP; de andere geven 0, zodat het probleem één keer verschijnt", "", "unsigned",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			names, err := r.withoutTemplate(h)
			return itoa(len(names)), err
		})
	addBuiltin("cf.mon.hosts.untemplated.list", "cf.mon.hosts.untemplated.list", g, "De namen van de hosts zonder template, hooguit twintig en dan hoeveel er nog zijn", "", "text",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			names, err := r.withoutTemplate(h)
			return untemplatedList(names, 20), err
		})
	addBuiltin("cf.mon.proxy.alive", "cf.mon.proxy.alive", g, "1 als de monitoringproxy op deze host zich meldt, anders 0", "", "unsigned", proxyAlive)
	addBuiltin("cf.mon.proxy.stat", "cf.mon.proxy.stat[<nats_pending|checks|failures|syslog_dropped|vm_free|vm_data|vl_free|vl_data>]", g,
		"Een teller van de monitoringproxy op deze host: wachtende NATS-berichten, controles, mislukte controles, weggegooide syslogregels, of vrije schijf en data van VictoriaMetrics en VictoriaLogs naast de proxy (bytes)", "", "unsigned", proxyStat)
	addBuiltin("cf.mon.engine.round", "cf.mon.engine.round", g, "Hoe lang de vorige monitoringronde duurde, in seconden (een ronde start elke 10 s)", "s", "float", engineRound)
	addBuiltin("cf.mon.nats.down", "cf.mon.nats.down", g, "1 als NATS van ClusterForge niet werkt: de ingebouwde NATS-server draait niet of de server is er zelf niet mee verbonden, zodat agents en proxies de server niet bereiken. Anders 0. In een cluster telt alleen de node met de hoofd-VIP; de andere geven 0, zodat het probleem één keer verschijnt", "", "unsigned", natsDown)
	addBuiltin("cf.mon.version", "cf.mon.version", g, "Versie van ClusterForge zelf: die van de server die de monitoring draait, op elke host dezelfde", "", "char", serverVersion)
	addBuiltin("cf.mon.reporter", "cf.mon.reporter", g, "1 op de host die voor ClusterForge zelf meldt: in een cluster de node met de hoofd-VIP, daarbuiten elke host. Een regel over iets dat elke node hetzelfde ziet, zoals de versie, staat zo één keer in de lijst", "", "unsigned", reporter)
}
