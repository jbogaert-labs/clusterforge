package monitor

import (
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/locale"
)

// TestShippedTemplateDescriptionsInEnglish: the description of every shipped
// template has an English form, for the template list on /monitor.
func TestShippedTemplateDescriptionsInEnglish(t *testing.T) {
	for _, s := range shippedTemplates() {
		if d := s.input.Description; d != "" && locale.Translate("en", d) == d {
			t.Errorf("%s: no English description", s.input.Name)
		}
	}
}
