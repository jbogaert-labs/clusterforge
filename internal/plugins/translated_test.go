package plugins

import (
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/locale"
)

// Messages such as "the plugin X is off" carry the name from the server.
func TestDescriptionsHaveEnglish(t *testing.T) {
	for _, p := range Catalog {
		if locale.Translate("en", p.Description) == p.Description {
			t.Errorf("%s: no English for the description in internal/locale/catalog/en.json", p.Key)
		}
		if n := locale.Translate("en", p.Name); strings.Contains(strings.ToLower(n), "heid") || strings.HasSuffix(n, "eren") {
			t.Errorf("%s: no English for the name %q", p.Key, n)
		}
	}
}
