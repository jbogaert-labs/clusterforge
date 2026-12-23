package httpapi

import (
	"context"
	"sync"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// attnJob is een onderdeel van Wat moet ik doen dat alleen zijn eigen regels
// maakt en niets deelt met de rest (backlog 44).
type attnJob struct {
	name string
	f    func(context.Context) []gen.AttentionItem
}

// attnPar zijn de onderdelen die tegelijk lopen.
type attnPar struct {
	jobs    []attnJob
	results [][]gen.AttentionItem
	took    []time.Duration
	wg      sync.WaitGroup
}

// attentionParallel start elk zelfstandig onderdeel in een eigen goroutine.
func (s *Server) attentionParallel(ctx context.Context) *attnPar {
	p := &attnPar{jobs: []attnJob{
		{"serverBehind", s.serverBehindAttention},
		{"stuck", s.stuckAttention},
		{"lock", s.lockAttention},
		{"gameMode", s.gameModeAttention},
		{"backupOverlap", s.backupOverlapAttention},
		{"diskWear", s.diskWearAttention},
		{"zfs", s.zfsAttention},
		{"dockerNet", s.dockerNetAttention},
		{"seaweedCheck", s.seaweedCheckAttention},
		{"cloudflare", s.cloudflareAttention},
		{"netreqs", s.netreqsAttention},
		{"updateSnapshot", s.updateSnapshotAttention},
		{"capacity", s.capacityAttention},
		{"loginBlock", s.loginBlockAttention},
		// Backlog 301: beheerders zonder 2FA.
		{"adminNo2FA", s.adminNo2FAAttention},
		{"breakGlass", s.breakGlassAttention},
		{"staleAccounts", s.staleAccountsAttention},
		{"authentikDown", s.authentikDownAttention},
		{"tempExpired", s.tempExpiredAttention},
		{"syslog", s.syslogAttention},
		{"importToken", s.importTokenAttention},
		// Backlog 42: VIP's die vaak van eigenaar wisselen.
		{"vipFlap", s.vipFlapAttention},
		// Backlog 41: Galera niet Synced, Patroni-replica achter.
		{"databases", s.databaseAttention},
		// Backlog 357: MariaDB met een agent te oud voor het zelfherstel.
		{"dbSelfHealOldAgent", s.dbSelfHealOldAgentAttention},
		// Backlog 359: een mislukte mariadb-upgrade.
		{"dbUpgradeFailed", s.dbUpgradeFailedAttention},
		// Backlog 38: sleutels die al 90 dagen niemand gebruikt.
		{"unusedToken", s.unusedTokenAttention},
		// Backlog 71: API-tokens die (bijna) verlopen.
		{"apiTokenExpiry", s.apiTokenExpiryAttention},
		// Backlog 75: de hashketen over het logboek klopt niet.
		{"auditIntegrity", s.auditIntegrityAttention},
		{"routeErrors", s.routeErrorsAttention},
		{"metricsStale", s.metricsStaleAttention},
		// Backlog 228: een rapport dat /data niet meer leest.
		{"dataStale", s.dataStaleAttention},
		// Backlog 238: wat al 30 dagen voor altijd gedempt is.
		{"notifyMutedLong", s.notifyMutedLongAttention},
		// Backlog 101: een meldingskanaal dat niets meer aflevert.
		{"notifyChannel", s.notifyChannelAttention},
		// Backlog 104: een token dat vaak geremd wordt.
		{"limitedToken", s.limitedTokenAttention},
		{"manyIPs", s.manyIPsAttention},
		// Backlog 193: clusters zonder recente back-upcontrole.
		{"verifyStale", s.verifyStaleAttention},
		{"notifyNoise", s.notifyNoiseAttention},
	}}
	p.results = make([][]gen.AttentionItem, len(p.jobs))
	p.took = make([]time.Duration, len(p.jobs))
	for i, j := range p.jobs {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			start := time.Now()
			p.results[i] = j.f(ctx)
			p.took[i] = time.Since(start)
		}()
	}
	return p
}

// wait wacht op alle onderdelen en geeft hun regels in vaste volgorde. De
// timer krijgt de duur van elk, met ∥ ervoor: ze liepen naast de rest.
func (p *attnPar) wait(t *attnTimer) []gen.AttentionItem {
	p.wg.Wait()
	var out []gen.AttentionItem
	for i, j := range p.jobs {
		out = append(out, p.results[i]...)
		if t != nil {
			t.parts = append(t.parts, attnPart{"∥" + j.name, p.took[i]})
		}
	}
	if t != nil {
		t.last = time.Now()
	}
	return out
}
