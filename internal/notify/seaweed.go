package notify

import (
	"fmt"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/audit"
)

// SeaweedActions zijn de meldingen van de plugin seaweed-controle (8/12).
// Een controle zonder fouten (seaweed.fsck_clean) en een gevraagde controle
// geven geen melding.
var SeaweedActions = []string{
	"seaweed.fsck_lost", "seaweed.fsck_lost_resolved", "seaweed.fsck_partial", "seaweed.fsck_partial_resolved",
	"seaweed.fsck_failed", "seaweed.mount_404_storm", "seaweed.mount_404_ok", "seaweed.mount_restarted",
}

func seaweedMessage(e audit.Entry) (Message, bool) {
	str := func(k string) string { v, _ := e.Payload[k].(string); return v }
	num := func(k string) string {
		switch v := e.Payload[k].(type) {
		case float64:
			return fmt.Sprintf("%d", int(v))
		case int:
			return fmt.Sprintf("%d", v)
		}
		return "?"
	}
	list := func() string {
		xs, _ := e.Payload["files"].([]any)
		var out []string
		for _, x := range xs {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		if len(out) == 0 {
			return ""
		}
		return "\n" + strings.Join(out, "\n")
	}
	name, host, unit := str("name"), str("hostname"), str("unit")
	m := Message{Level: "warning"}
	switch e.Action {
	case "seaweed.fsck_lost":
		m.Title = "SeaweedFS " + name + ": " + num("lost") + " bestanden kapot"
		m.Body = num("lost") + " bestanden missen chunks op alle kopieën (lezen geeft EIO). Nieuw sinds de vorige controle: " + num("new") +
			". ClusterForge wist niets; laat de app ze opnieuw maken of zet ze terug uit een back-up. De volledige lijst staat bij Back-ups → SeaweedFS." + list()
		m.Level, m.Tags = "critical", []string{"rotating_light", "floppy_disk"}
	case "seaweed.fsck_lost_resolved":
		m.Title = "SeaweedFS " + name + ": geen kapotte bestanden meer"
		m.Body = "De controle vindt geen bestanden meer met verloren chunks (waren er " + num("was") + ")."
		m.Level, m.Tags = "info", []string{"white_check_mark"}
	case "seaweed.fsck_partial":
		m.Title = "SeaweedFS " + name + ": " + num("partial") + " bestanden met ontbrekende kopieën"
		m.Body = num("partial") + " bestanden missen chunks op een deel van de kopieën; de andere kopie werkt nog. Kijk bij Back-ups → SeaweedFS." + list()
		m.Tags = []string{"warning"}
	case "seaweed.fsck_partial_resolved":
		m.Title = "SeaweedFS " + name + ": kopieën weer volledig"
		m.Body = "De controle vindt geen gedeeltelijk ontbrekende chunks meer."
		m.Level, m.Tags = "info", []string{"white_check_mark"}
	case "seaweed.fsck_failed":
		m.Title = "SeaweedFS " + name + ": controle mislukt"
		m.Body = "volume.fsck op " + host + " lukte niet: " + str("error") + ". De volgende poging is bij de volgende wekelijkse controle (of start ze bij Back-ups → SeaweedFS)."
		m.Tags = []string{"warning"}
	case "seaweed.mount_404_storm":
		m.Title = "weed mount op " + host + ": chunks niet gevonden"
		m.Body = "De mount (" + unit + ") kreeg " + num("lines") + " keer een 404 in " + num("minutes") + " min, voor " + num("fids") +
			" verschillende chunks. Bestanden lezen faalt dan (EIO). Vaakst: " + str("top") + ". Een extra controle (volume.fsck) toont welke bestanden."
		m.Level, m.Tags = "critical", []string{"rotating_light"}
	case "seaweed.mount_404_ok":
		m.Title = "weed mount op " + host + ": 404-storm voorbij"
		m.Body = "De mount (" + unit + ") meldt weer (bijna) geen chunks die niet gevonden worden."
		m.Level, m.Tags = "info", []string{"white_check_mark"}
	case "seaweed.mount_restarted":
		m.Title = "weed mount op " + host + " hard herstart"
		m.Body = "systemd startte " + unit + " opnieuw na " + str("result") + ". Wat er op dat moment geschreven werd, kan verloren zijn. Binnen een dag volgt een extra controle (volume.fsck) die toont of er bestanden kapot zijn."
		m.Tags = []string{"warning"}
	default:
		return m, false
	}
	return m, true
}
