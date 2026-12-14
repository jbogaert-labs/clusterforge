package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/servicedown"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Testronde 30/11, punt 11: processen die vastzitten in de kernel
// (D-state), per node met de vermoedelijke oorzaak. Een grijze
// Proxmox-node is meestal pvestatd die op iscsiadm of een NFS-share wacht;
// daar staat de knop "pvestatd herstarten" bij (met bevestiging).

// stuckCause zegt waar een proces in D-state op wacht.
func stuckCause(p protocol.StuckProcess) string {
	w := strings.ToLower(p.WChan)
	switch {
	case servicedown.IsFUSEWait(p.WChan):
		return "FUSE-mount"
	case p.Comm == "iscsiadm" || strings.Contains(w, "iscsi"):
		return "iSCSI"
	case strings.Contains(w, "nfs") || strings.HasPrefix(w, "rpc_"):
		return "NFS"
	case strings.Contains(w, "zfs") || strings.HasPrefix(w, "zio_") || strings.HasPrefix(w, "txg_") || strings.HasPrefix(w, "cv_"):
		return "ZFS"
	case strings.HasPrefix(w, "io_schedule") || strings.HasPrefix(w, "blk_") || strings.Contains(w, "jbd2") || strings.Contains(w, "wait_on_page") || strings.Contains(w, "folio_wait"):
		return "schijf"
	}
	return "onbekend"
}

var stuckCauseHelp = map[string]string{
	"FUSE-mount": "Ze wachten op een FUSE-mount (bv. weed mount) die niet antwoordt. Herstart de dienst van de mount; dan komen ze los.",
	"iSCSI":      "Ze wachten op een iSCSI-sessie die vastzit (vaak iscsiadm, gestart door pvesh of pvestatd). Herstel de verbinding met de iSCSI-target of haal de storage weg; tot dan helpt alleen een herstart van de host.",
	"NFS":        "Ze wachten op een NFS-share die niet antwoordt. Maak de NFS-server weer bereikbaar; een hard gemounte share geeft pas dan antwoord.",
	"ZFS":        "Ze wachten op ZFS. Kijk met zpool status of een schijf faalt of de pool vol is.",
	"schijf":     "Ze wachten op een schijf die traag is of faalt. Kijk de SMART-waarden en dmesg na.",
	"onbekend":   "ClusterForge herkent niet waarop ze wachten; wchan zegt waar in de kernel ze staan.",
}

// stuckAttention geeft per node met vastzittende processen één regel.
func (s *Server) stuckAttention(ctx context.Context) []gen.AttentionItem {
	rows, err := s.q.ListStuckNodes(ctx, time.Now().Add(-servicedown.StuckFresh))
	if err != nil {
		s.log.WarnContext(ctx, "vastzittende processen lezen", "err", err)
		return nil
	}
	var out []gen.AttentionItem
	for _, r := range rows {
		var f protocol.StuckFacts
		if json.Unmarshal(r.Stuck, &f) != nil || len(f.Processes) == 0 {
			continue
		}
		count := map[string]int{}
		causes := map[string]int{}
		pvestatd := false
		for _, p := range f.Processes {
			count[p.Comm]++
			causes[stuckCause(p)]++
			if p.Comm == "pvestatd" || p.Unit == "pvestatd.service" {
				pvestatd = true
			}
		}
		total := len(f.Processes) + f.More
		var parts []string
		for c, n := range count {
			if n > 1 {
				parts = append(parts, fmt.Sprintf("%s ×%d", c, n))
			} else {
				parts = append(parts, c)
			}
		}
		sort.Strings(parts)
		var causeList []string
		var help []string
		for c := range causes {
			causeList = append(causeList, c)
		}
		sort.Slice(causeList, func(i, j int) bool { return causes[causeList[i]] > causes[causeList[j]] })
		for _, c := range causeList {
			help = append(help, stuckCauseHelp[c])
		}
		tone := gen.AttentionItemToneAmber
		title := fmt.Sprintf("%s vast op %s (%s)", plural(total, "proces zit", "processen zitten"), r.Hostname, strings.Join(causeList, ", "))
		if r.PveHost {
			help = append(help, "Op een Proxmox-host maakt dit de node grijs in Proxmox: pvestatd wacht mee en meldt niets meer. pvestatd herstarten maakt de node weer groen zolang de nieuwe pvestatd niet op hetzelfde blijft wachten; de vastzittende processen zelf verdwijnen pas als de oorzaak weg is.")
			if pvestatd {
				tone = gen.AttentionItemToneRed
			}
		}
		id := r.ID
		actions := []gen.AttentionAction{{Kind: gen.AttentionActionKindLink, Label: "Node bekijken", Href: ptr("/nodes/detail?id=" + id.String())}}
		if r.PveHost {
			actions = append(actions, gen.AttentionAction{Kind: gen.AttentionActionKindRestartService, Label: "pvestatd herstarten", Unit: ptr("pvestatd"), NodeIds: &[]uuid.UUID{id}})
		}
		out = append(out, gen.AttentionItem{
			Id: "stuck-" + id.String(), Tone: tone, Count: total, Href: "/nodes/detail?id=" + id.String(),
			Title: title, Detail: names(parts), Help: ptr(strings.Join(help, " ")), Actions: &actions,
		})
	}
	return out
}
