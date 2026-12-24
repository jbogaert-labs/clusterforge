package httpapi

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// viewerWrites (backlog 341): de wijzigende API-aanroepen die een kijker
// (alleen-lezen) mag doen, met waarom. Alle andere POST, PUT, PATCH en
// DELETE beginnen met requireAdmin (of roepen een helper aan die dat doet).
// Een nieuwe uitzondering hoort hier met een reden, en in docs/aanmelden.md.
var viewerWrites = map[string]string{
	"Login": "aanmelden", "Logout": "afmelden", "AccountRecoveryHelp": "herstelcode aanvragen op de loginpagina",
	"ChangePassword": "eigen wachtwoord", "ClearMyKnownIps": "eigen bekende adressen", "EndOtherSessions": "eigen sessies",
	"EndMySession": "eigen sessie", "BeginTotpSetup": "eigen 2FA", "EnableTotp": "eigen 2FA", "DisableTotp": "eigen 2FA",
	"SetPreferences": "eigen voorkeuren", "PutMyLocale": "eigen taal", "UnlinkOidc": "eigen Authentik-koppeling", "QueryMonitorDashboard": "leest alleen grafiekdata, beperkt tot de zichtbare hosts", "StartOidcLink": "eigen Authentik-koppeling starten, met wachtwoord", "ReauthLocal": "eigen sessie lokaal bevestigen", "CompleteResetPassword": "eigen nieuw wachtwoord na een reset",
	"RefreshCronjobs": "opnieuw inlezen, verandert niets", "RefreshZabbix": "opnieuw inlezen, verandert niets", "CheckRecipe": "een recept nakijken, bewaart niets",
	"EnrollAgent": "agent met enrolltoken, geen gebruiker", "ClaimAgent": "agent die wacht op goedkeuring, geen gebruiker",
	"PressNotifyButton": "knop in een melding (plugin meldknoppen): geen gebruiker; de ondertekende sleutel in de aanvraag geldt één keer voor één actie op één probleem",
	"AnalyzeIncident":   "de assistent leest; een kijker krijgt minder context", "CreateAssistantConversation": "eigen gesprek met de assistent",
	"DeleteAssistantConversation": "eigen gesprek", "AskAssistant": "vraag aan de assistent (leest alleen)",
	"AskAi":                "vraag aan de AI (leest met de rechten van de kijker, geen acties; alleen als een beheerder kijkers toelaat)",
	"DeleteAiConversation": "eigen gesprek met de AI", "CancelAiJob": "eigen vraag aan de AI annuleren",
	"AnalyzeMonitor":    "data-analyse, leest alleen, beperkt tot de zichtbare hosts",
	"CorrelateMonitor":  "samenhang berekenen, leest alleen, beperkt tot de zichtbare hosts",
	"AckMonitorProblem": "probleem bevestigen, alleen met monitoringtoegang can_ack en voor de eigen hosts",
	"ExplainRisk":       "uitleg, verandert niets", "RiskWhatIf": "berekening, verandert niets",
	"ExplainKubeObject": "uitleg, verandert niets", "ResetKubeLesson": "eigen les", "CheckKubeLesson": "eigen les", "HintKubeLesson": "eigen les",
	"IssueKubeAccess":  "een kijker krijgt alleen een kubeconfig die leest (view)",
	"RevokeKubeAccess": "een kijker trekt alleen zijn eigen kubeconfigs in",
}

func TestViewerCannotWrite(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob("*.go")
	var src strings.Builder
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src.Write(b)
	}
	all := src.String()
	body := func(name string) string {
		re := regexp.MustCompile(`func \(s \*Server\) ` + name + `\(`)
		loc := re.FindStringIndex(all)
		if loc == nil {
			return ""
		}
		end := strings.Index(all[loc[1]:], "\n}\n")
		if end < 0 {
			return all[loc[1]:]
		}
		return all[loc[1] : loc[1]+end]
	}
	guarded := func(b string) bool {
		return strings.Contains(b, "requireAdmin(") || strings.Contains(b, "requireProdAdmin(")
	}
	helper := regexp.MustCompile(`s\.(\w+)\(w, r`)
	var open []string
	for path, ops := range spec.Paths {
		for m, raw := range ops {
			op, _ := raw.(map[string]any)
			id, _ := op["operationId"].(string)
			if m == "get" || id == "" {
				continue
			}
			name := strings.ToUpper(id[:1]) + id[1:]
			if _, ok := viewerWrites[name]; ok {
				continue
			}
			b := body(name)
			ok := guarded(b)
			for _, h := range helper.FindAllStringSubmatch(b, -1) {
				ok = ok || guarded(body(h[1]))
			}
			if !ok {
				open = append(open, strings.ToUpper(m)+" "+path+" ("+name+")")
			}
		}
	}
	sort.Strings(open)
	if len(open) > 0 {
		t.Errorf("wijzigende aanroepen zonder requireAdmin (een kijker zou ze kunnen doen); voeg requireAdmin toe of zet ze met een reden op viewerWrites:\n%s", strings.Join(open, "\n"))
	}
}
