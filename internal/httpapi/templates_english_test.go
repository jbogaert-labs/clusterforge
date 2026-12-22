package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// dutchWords are common Dutch words that do not occur in English prose.
var dutchWords = regexp.MustCompile(`(?i)\b(de|het|een|niet|wordt|voor|naar|bij|als|dan|zijn|ook|maar|nog|deze|dat|wat|waar|alleen|elke|eerst|daarna|moet|mag|kan|met|uit|aan|leeg|standaard|wachtwoord|adres|tegelijk|zonder|blijft|staat|gebruikt|één|twee|drie|tot|dit|hier|zelf|hoe|welke|keer|uur|minuten|dagen|naam|versie|poort|schijf|geheugen|aantal|wanneer|nodig|bestaande|nieuwe|eigen|andere|wachten|knop)\b`)

// literals are paths, commands, identifiers and quoted values, which keep
// their Dutch names in every language (such as platform-ctl.sh overstap or
// the option value "geen").
var literals = regexp.MustCompile(`"[^"]*"|\S*[/_.=<>-]\S*`)

// TestTemplatesInEnglish requests every built-in template, in every version,
// in English through the localize middleware and fails on Dutch words in a
// title, description, label or help text.
func TestTemplatesInEnglish(t *testing.T) {
	reg := templates.BuiltinRegistry()
	h := localize(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		items := []gen.Template{}
		for _, n := range reg.All() {
			for _, v := range reg.Versions(n.Name) {
				tpl, _ := reg.Get(n.Name, v)
				items = append(items, toAPITemplate(tpl, requestLang(r)))
			}
		}
		writeJSON(w, http.StatusOK, list[gen.Template]{items})
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/templates", nil)
	req.Header.Set(localeHeader, "en")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out struct {
		Items []gen.Template `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Items) == 0 {
		t.Fatal("no templates")
	}
	check := func(where, s string) {
		if w := dutchWords.FindString(literals.ReplaceAllString(s, " ")); w != "" {
			t.Errorf("%s: Dutch word %q in %q", where, w, s)
		}
	}
	for _, it := range out.Items {
		id := it.Name + " " + it.Version
		check(id+" title", it.Title)
		check(id+" description", it.Description)
		for _, p := range it.Params {
			check(id+" "+p.Name+" label", p.Label)
			check(id+" "+p.Name+" help", stripOptions(p.Help, p.Options))
		}
	}
}

// stripOptions removes the parameter's own option values (such as behouden or
// lokaal), which the help text names as they are.
func stripOptions(s string, options []string) string {
	for _, o := range options {
		s = regexp.MustCompile(`\b`+regexp.QuoteMeta(o)+`\b`).ReplaceAllString(s, " ")
	}
	return strings.TrimSpace(s)
}
