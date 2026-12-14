package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/oapi-codegen/nullable"

	"github.com/Jonasz1996/clusterforge/internal/aiops"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
	"github.com/Jonasz1996/clusterforge/internal/updates"
)

// Plugin ai-diagnose (Jonas 13/12): de diagnose van het hele systeem met
// vijf ernstniveaus en een Ja/Nee per fix, de kill-switch en de snapshot
// vóór een fix. Het werk zit in internal/aiops (diagnose.go, guard.go).

func (s *Server) ListAiDiagnoses(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || !s.aiReady(w) {
		return
	}
	ctx := r.Context()
	scans, err := s.ai.ScansOf(ctx, "diagnose", 20)
	if s.aiError(w, r, err) {
		return
	}
	items := make([]gen.AiScan, 0, len(scans))
	for _, sc := range scans {
		items = append(items, aiScanOut(sc))
	}
	job := nullable.NewNullNullable[gen.AiJob]()
	j, err := s.ai.JobOf(ctx, "diagnose")
	if s.aiError(w, r, err) {
		return
	}
	if j != nil {
		job = nullable.NewNullableWithValue(aiJobOut(*j))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "job": job})
}

func (s *Server) StartAiDiagnose(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || !s.aiReady(w) {
		return
	}
	j, err := s.ai.StartDiagnose(r.Context(), caller(r))
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusAccepted, aiJobOut(j))
}

// SetAiKillSwitch: aanzetten kan altijd meteen (geen wachtwoord: wie
// schrikt, moet snel kunnen drukken); uitzetten vraagt wie je bent.
func (s *Server) SetAiKillSwitch(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.aiReady(w) {
		return
	}
	var in gen.SetAiKillSwitchJSONBody
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if !in.On {
		if s.confirmMissing(w, r, p, deref(in.Password), deref(in.TotpCode),
			"de kill-switch uitzetten: bevestig met je wachtwoord (of de code van je tweestapsverificatie)") {
			return
		}
		if s.authError(w, r, s.auth.Confirm(ctx, p, deref(in.Password), deref(in.TotpCode), "ai_kill_switch")) {
			return
		}
	}
	uid := p.User.ID
	st, err := s.ai.SetKillSwitch(ctx, events.User(uid), &uid, in.On, clientIP(r))
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, aiSettingsOut(st))
}

// aiLanguage is de standaardtaal van de installatie voor de tekst van de
// diagnose.
func (s *Server) aiLanguage(ctx context.Context) string {
	if s.locale == nil {
		return "nl"
	}
	return s.locale.Default(ctx)
}

// snapLog bewaart de regels van de snapshot (voor een fout).
type snapLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *snapLog) Logf(format string, args ...any) {
	l.mu.Lock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
	l.mu.Unlock()
}

func (l *snapLog) Flush(context.Context) error { return nil }

// aiTakeSnapshot neemt een snapshot cfupd… van de gast achter de node, net
// als vóór een update: hij staat daarna bij Updates → Snapshots (met
// terugzetten) en de plugin veiligheidskopie ruimt hem na 7 dagen op.
func (s *Server) aiTakeSnapshot(ctx context.Context, node uuid.UUID) (string, bool, error) {
	name := updates.SnapshotName(time.Now())
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	log := &snapLog{}
	_, ok, err := pvehost.UpdateSnapshots{S: s.pvehosts}.Take(cctx, log, node, uuid.Nil, name)
	if err != nil {
		return "", ok, fmt.Errorf("%w (%s)", err, strings.Join(log.lines, "; "))
	}
	return name, ok, nil
}

// aiBackup neemt de snapshot vóór een fix van de AI. Geeft de naam, of
// schrijft een fout (409 no_backup of backup_failed) en geeft ok false.
func (s *Server) aiBackup(w http.ResponseWriter, r *http.Request, a aiops.Action, noBackup bool) (string, map[string]any, bool) {
	ctx := r.Context()
	need, err := s.ai.NeedsBackup(ctx, a)
	if err != nil {
		s.internalError(w, r, err)
		return "", nil, false
	}
	switch {
	case !need.Needed:
		return "", nil, true
	case need.Own:
		return "", map[string]any{"own": "de knop neemt zelf een snapshot vooraf"}, true
	case need.Node == nil || s.ai.TakeSnapshot == nil:
		if noBackup {
			return "", map[string]any{"skipped": "zonder snapshot uitgevoerd (bevestigd): de fix werkt op een heel cluster"}, true
		}
		writeError(w, http.StatusConflict, "no_backup",
			"deze fix werkt op een heel cluster of op iets zonder Proxmox-gast: ClusterForge kan vooraf geen snapshot nemen. Vink \"zonder snapshot\" aan als je toch wilt doorgaan")
		return "", nil, false
	}
	name, ok, err := s.ai.TakeSnapshot(ctx, *need.Node)
	switch {
	case err != nil:
		if noBackup {
			return "", map[string]any{"skipped": "snapshot mislukte, zonder snapshot uitgevoerd (bevestigd): " + clipStr(err.Error(), 200), "node": need.Node.String()}, true
		}
		writeError(w, http.StatusConflict, "backup_failed", "de snapshot vooraf mislukte, dus de fix is niet uitgevoerd: "+clipStr(err.Error(), 300)+
			". Vink \"zonder snapshot\" aan als je toch wilt doorgaan")
		return "", nil, false
	case !ok:
		if noBackup {
			return "", map[string]any{"skipped": "geen Proxmox-gast, zonder snapshot uitgevoerd (bevestigd)", "node": need.Node.String()}, true
		}
		writeError(w, http.StatusConflict, "no_backup",
			"deze node heeft geen Proxmox-gast (zoals OPNsense, TrueNAS of een losse machine): ClusterForge kan vooraf geen snapshot nemen. Vink \"zonder snapshot\" aan als je toch wilt doorgaan")
		return "", nil, false
	}
	return name, map[string]any{"snapshot": name, "node": need.Node.String()}, true
}
