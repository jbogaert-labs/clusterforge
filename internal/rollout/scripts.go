package rollout

// Beheerde scripts vanzelf bijwerken (test 19/12, zabbix-server-02): een
// hulpscript in /usr/local/lib/clusterforge/ kwam van een oudere template
// en bleef zo tot iemand Toepassen deed. Het oude zabbix-db.sh zocht tabel
// config (weg sinds Zabbix 7.4), faalde duizenden keren en raadde aan de
// database te verwijderen. Drift zag het verschil wel, maar niemand
// herstelde. Nu zet ClusterForge zo'n script zelf recht met een gewoon
// Drift herstellen (node voor node, met de gezondheidspoort), alleen voor
// die scriptbestanden en nooit voor iets anders.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/drift"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// ScriptDir is de map met hulpscripts die ClusterForge helemaal beheert:
// elk script daar zegt in zijn kop dat het bij de volgende uitrol
// overschreven wordt.
const ScriptDir = "/usr/local/lib/clusterforge/"

// ScriptRepairEvery is hoe vaak ScriptRepairLoop kijkt.
const ScriptRepairEvery = 15 * time.Minute

// scriptRetryAfter: dezelfde afwijking (zelfde vingerafdrukken) probeert
// ClusterForge niet vaker dan eens per dag; mislukt het herstel, dan blijft
// het bij Drift staan voor een mens.
const scriptRetryAfter = 24 * time.Hour

// ScriptChoices kiest uit een drift-rapport de afwijkende beheerde scripts:
// per node de stappen file:/usr/local/lib/clusterforge/… met hun
// vingerafdrukken. Een genegeerde stap blijft weg.
func ScriptChoices(rep drift.Report) []Choice {
	var out []Choice
	for _, nr := range rep.Nodes {
		if nr.Status != drift.Drift {
			continue
		}
		fps := map[string][]string{}
		var order []string
		for _, f := range nr.Findings {
			if f.Ignored || !strings.HasPrefix(f.Step, "file:"+ScriptDir) {
				continue
			}
			if _, ok := fps[f.Step]; !ok {
				order = append(order, f.Step)
			}
			fps[f.Step] = append(fps[f.Step], f.Fingerprint)
		}
		if len(order) == 0 {
			continue
		}
		ch := Choice{NodeID: nr.NodeID}
		for _, st := range order {
			ch.Steps = append(ch.Steps, StepChoice{Step: st, Fingerprints: sorted(fps[st])})
		}
		out = append(out, ch)
	}
	return out
}

// signature is een vaste naam voor een keuze, om dezelfde afwijking niet
// elke ronde opnieuw te proberen.
func signature(chs []Choice) string {
	var parts []string
	for _, ch := range chs {
		for _, st := range ch.Steps {
			parts = append(parts, ch.NodeID.String()+" "+st.Step+" "+strings.Join(st.Fingerprints, ","))
		}
	}
	slices.Sort(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:8])
}

// ScriptRepairLoop zet elke ScriptRepairEvery de verouderde beheerde
// scripts recht. Loopt tot ctx stopt.
func (s *Service) ScriptRepairLoop(ctx context.Context) {
	t := time.NewTicker(ScriptRepairEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.RepairScripts(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("beheerde scripts bijwerken mislukt", "err", err)
		}
	}
}

// RepairScripts start per cluster uit een template een herstel van de
// beheerde scripts die afwijken. Een cluster waar het nu niet kan (een
// andere taak, een node uit, een controle van een oudere revisie) slaat hij
// over; de volgende ronde kijkt opnieuw.
func (s *Service) RepairScripts(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT id FROM clusters WHERE template_name IS NOT NULL ORDER BY name`)
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.repairScripts(ctx, id); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.log.Info("beheerde scripts nu niet bij te werken", "cluster", id, "reden", err)
		}
	}
	return nil
}

func (s *Service) repairScripts(ctx context.Context, clusterID uuid.UUID) error {
	rep, err := s.drift.Report(ctx, clusterID, nil)
	if err != nil {
		return err
	}
	chs := ScriptChoices(rep)
	if len(chs) == 0 {
		return nil
	}
	sig := signature(chs)
	var tried bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events WHERE action = 'drift.script_repair_requested'
		AND subject_type = 'cluster' AND subject_id = $1 AND payload->>'signature' = $2 AND ts > $3)`,
		clusterID.String(), sig, time.Now().Add(-scriptRetryAfter)).Scan(&tried); err != nil {
		return err
	}
	if tried {
		return nil
	}
	p, err := s.PlanRemediation(ctx, clusterID, chs)
	if err != nil {
		return err
	}
	p.Notes = append([]string{"ClusterForge zet hier alleen zijn eigen hulpscripts (" + ScriptDir + ") recht: ze kwamen van een oudere versie van de template."}, p.Notes...)
	j, err := s.StartRemediation(ctx, events.System(), p)
	if err != nil {
		return err
	}
	var steps []string
	for _, n := range p.Nodes {
		for _, st := range n.Steps {
			steps = append(steps, strings.TrimPrefix(st.Step, "file:")+" op "+n.Hostname)
		}
	}
	return s.ev.Write(ctx, store.New(s.pool), events.Event{
		Actor: events.System(), SubjectType: "cluster", SubjectID: clusterID.String(), ClusterID: &clusterID,
		Action: "drift.script_repair_requested",
		Payload: map[string]any{"name": p.Cluster, "job_id": j.ID, "signature": sig, "scripts": steps,
			"reason": "beheerde scripts van een oudere template; zonder Toepassen bijgewerkt"},
	})
}
