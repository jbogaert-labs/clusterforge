package httpapi

import (
	"slices"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/aiops"
	"github.com/Jonasz1996/clusterforge/internal/assistant"
	"github.com/Jonasz1996/clusterforge/internal/locale"
)

// TestAiToolsInEnglish: the tools and scopes on the AI settings page must
// have an English description.
func TestAiToolsInEnglish(t *testing.T) {
	s := &Server{assistant: &assistant.Service{}}
	s.assistant.Tools = slices.Concat(s.assistantTools(), s.kubeTools(), s.databaseTools(), s.cronTools(), s.healTools())
	var texts []string
	for _, tl := range s.aiTools() {
		texts = append(texts, tl.Description)
	}
	for _, a := range aiops.Catalog {
		texts = append(texts, "[Actie, risico "+a.Risk+"; wordt een voorstel dat een beheerder in ClusterForge bevestigt] "+a.Description)
	}
	for _, sc := range aiScopes {
		texts = append(texts, sc.Description)
	}
	for _, s := range texts {
		if en := locale.Translate("en", s); dutchWords.MatchString(literals.ReplaceAllString(en, " ")) {
			t.Errorf("no English form: %q", en)
		}
	}
}
