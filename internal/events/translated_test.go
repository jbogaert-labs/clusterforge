package events_test

import (
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/locale"
)

// sameInEnglish are the labels that read the same in both languages.
var sameInEnglish = map[string]bool{
	"Inventory": true, "Agents": true, "Proxmox": true, "Drift": true, "GitOps": true, "Status": true,
	"Kubernetes": true, "Cronjobs": true,
}

// The audit log falls back on these labels, so an English user sees them.
func TestLabelsHaveEnglish(t *testing.T) {
	for _, c := range events.Categories {
		if !sameInEnglish[c.Label] && locale.Translate("en", c.Label) == c.Label {
			t.Errorf("category %s: no English for %q", c.Key, c.Label)
		}
	}
	for action, spec := range events.Known {
		if !sameInEnglish[spec.Label] && locale.Translate("en", spec.Label) == spec.Label {
			t.Errorf("%s: no English for %q in internal/locale/catalog/en.json", action, spec.Label)
		}
	}
}
