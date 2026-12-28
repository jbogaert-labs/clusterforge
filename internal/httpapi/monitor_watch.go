package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// The outside watch: administrators only, the nodes get the secrets of the
// notification channels.

func (s *Server) GetMonitorWatch(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.Watch(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) PutMonitorWatch(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.WatchInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveWatch(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) TestMonitorWatch(w http.ResponseWriter, r *http.Request, nodeID uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	v, err := s.monitor.TestWatch(r.Context(), actor, nodeID)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

// GetMonitoringHealth needs no session: the watching nodes read it. It says
// no more than whether ClusterForge works, and in one word what does not.
func (s *Server) GetMonitoringHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	state := s.monitoringHealth(ctx)
	status := http.StatusOK
	if state != "ok" && state != "off" {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, gen.MonitoringHealth{Monitoring: gen.MonitoringHealthMonitoring(state)})
}

// monitoringHealth is the state the outside watch reads: "ok", "off" with
// the plugin off, or what stands in the way. The cause goes before what
// follows from it: a database that only reads also stops the rounds of the
// monitoring, and then "read_only" says more than "stalled".
func (s *Server) monitoringHealth(ctx context.Context) string {
	if err := s.pool.Ping(ctx); err != nil {
		return protocol.WatchDatabase
	}
	if s.monitor == nil {
		return "off"
	}
	state, err := s.monitor.MonitoringState(ctx)
	switch {
	case err != nil:
		return "error"
	case state == "off":
		return state
	case s.ro.ReadOnly():
		return protocol.WatchReadOnly
	}
	// Without NATS no agent and no proxy reaches the server: nothing is
	// measured and no task runs, while the web interface looks fine.
	if b, ok := s.bus.(interface{ Healthy() bool }); ok && s.bus != nil && !b.Healthy() {
		return protocol.WatchNATS
	}
	if st := s.writeState(ctx); st != "" {
		return st
	}
	return state
}

// writeTestEvery bounds how often the health of the monitoring writes to
// the database: every watching node asks twice a minute.
const writeTestEvery = 30 * time.Second

// writeState gives what a write to the database says, for the outside
// watch: "" when it works. It writes at most once per writeTestEvery and
// gives the last outcome in between.
func (s *Server) writeState(ctx context.Context) string {
	p := &s.writeProbe
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.at.IsZero() && time.Since(p.at) < writeTestEvery {
		return p.state
	}
	err := s.writeTest(ctx)
	switch {
	case err == nil:
		p.at, p.state = time.Now(), ""
	case store.IsReadOnly(err):
		// The monitor says so from here on, and when it is over.
		s.ro.MarkReadOnly()
		p.at = time.Time{}
		return protocol.WatchReadOnly
	case ctx.Err() != nil:
		// Whoever asked left: that says nothing about the database.
		p.at = time.Time{}
		return ""
	default:
		s.log.Warn("health: write test failed", "err", err)
		p.at, p.state = time.Now(), protocol.WatchWriteFailed
	}
	return p.state
}

// writeTest writes one row, with a short limit: a database or a disk that
// hangs still answers what it has in memory.
func (s *Server) writeTest(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	_, err := s.pool.Exec(ctx, `INSERT INTO health_probe (id, host, at) VALUES (1, $1, now())
ON CONFLICT (id) DO UPDATE SET host = EXCLUDED.host, at = EXCLUDED.at`, probeHost())
	return err
}
