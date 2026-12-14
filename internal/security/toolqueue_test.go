package security

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestPlanQueue (HA 6/12, punt 6): hoogstens 5 tegelijk, 2 per
// Proxmox-host, 1 per cluster, AIDE-basislijn alleen 's nachts en één per
// host, ClusterForge zelf als laatste met de VIP-houder achteraan.
func TestPlanQueue(t *testing.T) {
	s := &Service{SelfCluster: "cf"}
	night := time.Date(2026, 12, 6, 2, 0, 0, 0, time.Local)
	day := time.Date(2026, 12, 6, 14, 0, 0, 0, time.Local)
	q0 := night.Add(-time.Hour)
	row := func(host, tool, action string, cluster *uuid.UUID, slug string, vip bool) queueRow {
		return queueRow{node: uuid.New(), hostname: host + "-" + uuid.NewString()[:4], tool: tool, action: action, queuedAt: q0,
			cluster: cluster, clusterSlug: slug, host: host, vip: vip, online: true}
	}
	ids := func(rs []queueRow) map[uuid.UUID]bool {
		m := map[uuid.UUID]bool{}
		for _, r := range rs {
			m[r.node] = true
		}
		return m
	}

	// Tien installaties van ClamAV over drie hosts, geen clusters: 2 + 2 + 1.
	var rows []queueRow
	for i := range 10 {
		rows = append(rows, row([]string{"i9", "pve1", "pve2"}[i%3], protocol.ToolClamAV, protocol.ToolInstall, nil, "", false))
	}
	start, _, _ := s.planQueue(rows, nil, day)
	perHost := map[string]int{}
	for _, r := range start {
		perHost[r.host]++
	}
	if len(start) != QueueGlobal || perHost["i9"] > 2 || perHost["pve1"] > 2 || perHost["pve2"] > 2 {
		t.Fatalf("spreiding: %d gestart, per host %v", len(start), perHost)
	}

	// AIDE overdag niet; 's nachts één per host.
	rows = []queueRow{row("i9", protocol.ToolAIDE, protocol.ToolInstall, nil, "", false), row("i9", protocol.ToolAIDE, protocol.ToolInstall, nil, "", false),
		row("pve1", protocol.ToolAIDE, protocol.ToolBaseline, nil, "", false)}
	if start, why, _ := s.planQueue(rows, nil, day); len(start) != 0 || why[[2]string{rows[0].node.String(), protocol.ToolAIDE}] == "" {
		t.Fatalf("AIDE overdag: %d gestart, %v", len(start), why)
	}
	if start, _, _ := s.planQueue(rows, nil, night); len(start) != 2 || !ids(start)[rows[0].node] || !ids(start)[rows[2].node] {
		t.Fatalf("AIDE 's nachts: %+v", start)
	}

	// Eén node per cluster; ClusterForge zelf pas als de rest klaar is, de
	// VIP-houder als laatste.
	web, cf := uuid.New(), uuid.New()
	w1, w2 := row("i9", protocol.ToolLynis, protocol.ToolRun, &web, "web", false), row("pve1", protocol.ToolLynis, protocol.ToolRun, &web, "web", true)
	c1, c2 := row("pve2", protocol.ToolLynis, protocol.ToolRun, &cf, "cf", true), row("pve1", protocol.ToolLynis, protocol.ToolRun, &cf, "cf", false)
	rows = []queueRow{c1, w1, c2, w2}
	start, why, _ := s.planQueue(rows, nil, day)
	if len(start) != 1 || start[0].node != w1.node {
		t.Fatalf("cluster: %+v %v", start, why)
	}
	// web klaar (gestart en niet meer lopend): nu ClusterForge zelf, eerst
	// de node zonder VIP.
	old := day.Add(-time.Hour)
	w1.startedAt, w2.startedAt = &old, &old
	start, _, done := s.planQueue([]queueRow{c1, w1, c2, w2}, nil, day)
	if len(done) != 2 || len(start) != 1 || start[0].node != c2.node {
		t.Fatalf("zelf: start %+v klaar %d", start, len(done))
	}
	// Loopt er nog iets volgens de agent, dan telt dat mee.
	running := map[uuid.UUID][]string{w1.node: {protocol.ToolLynis}}
	if start, _, _ := s.planQueue([]queueRow{c1, w1, c2, w2}, running, day); len(start) != 0 {
		t.Fatalf("zelf terwijl web nog loopt: %+v", start)
	}
}
