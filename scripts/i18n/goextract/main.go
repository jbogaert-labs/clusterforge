// Command goextract finds Dutch texts in the Go code (string literals,
// Sprintf formats and concatenated strings) for the catalog
// internal/locale/catalog/en.json. See scripts/i18n/README.md.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var nl = regexp.MustCompile(`(?i)\b(ongeldige|onbekende|onjuiste|ontbrekende|hoogstens|minstens|maken|wijzigen|bekijken|uitzetten|aanzetten|starten|stoppen|certificaat|weghalen|terugzetten|één|tot|veel|staan|herladen|versie|stap|commando|vooraf|openen|andere|plat|geschreven|vanaf|repetitie|inhoud|verwacht|rol|vraagt|sleutel|geïnstalleerd|koppeling|onverwacht|gebruikers|antwoordde|afsluiten|laatst|groot|zetten|gaf|herstellen|ophalen|rijen|aanmaken|doel|gedeeld|toe|gezond|zit|pad|rechten|terugdraaien|installeren|probleem|rampoefening|vrij|mee|niets|geeft|oude|ongebruikte|nakijken|groep|mist|uitvoer|zoeken|bewaren|vertraging|systeem|onderhoudsmodus|gefaalde|geef|uitvoeren|titel|duurde|opstarten|nodig|geslaagd|kiezen|onleesbaar|revisie|eigenaar|verloopt|zitten|erbij|leegmaken|bron|applicatie|uitschakelen|ongewijzigd|stond|buiten|netwerkkaart|nieuwste|verbinding|meten|samenvatting|opheffen|gemeten|anders|kreeg|houder|binnen|bestond|blijft|configuratie|volgens|achter|gebruik|uitrol|zelf|zoals|ongeveer|halen|losse|onderdeel|ligt|verouderd|wachten|aantal|problemen|geven|gemiddelde|stopt|nooit|kent|behalve|zwakke|de|het|een|niet|geen|wordt|worden|naar|alleen|bij|nog|mislukt|klaar|bezig|gestart|toegepast|bewaard|verwijderd|van|voor|met|op|als|dan|zijn|is|kies|zet|maak|gaat|staat|moet|kan|mag|leeg|nieuw|nieuwe|wacht|loopt|gelukt|opslaan|terug|bewerken|verwijderen|toevoegen|uit|aan|keer|dagen|uur|minuten|onbekend|ongeldig|geldig|verlopen|actief|gestopt|draait|ontbreekt|bestaat|werkt|weer|fout|ingesteld|gevonden|verplicht|toegang|geweigerd|opgelost|meldingen|melding|bijgewerkt|teruggezet|overgeslagen|wijziging|instelling|gebruiker|wachtwoord|aangemaakt|gewijzigd|aangezet|uitgezet|toegevoegd|hersteld|herstelt|heeft|hebben|zonder|door|ook|onder|tegen|tussen|sinds|omdat|cijfer|beheer|beheren|bijwerken|toepassen|instellen|instellingen|uitrollen|uitgerold|herstarten|herstart|afgebroken|afgerond|afgemeld|ingelogd|uitgelogd|aangemeld|gekoppeld|ontkoppeld|vervangen|vervallen|verplaatst|verplaatsen|hernoemd|gewist|gelezen|gewijzigde|goedgekeurd|afgewezen|aangevraagd|gepland|begonnen|gekozen|gebruikt|gemaakt|gewist|verbonden|verbroken|bereikbaar|onbereikbaar|beschikbaar|controleren|controle|kwetsbaarheden|beveiliging|beveiligingsupdates|back-uptaak|cronjob|omgeving|overzicht|taak|taken|dienst|diensten|onderhoud|voorstel|voorstellen|vanzelf|automatisch|handmatig|opnieuw|elke|alle|elk|deze|dit|dat|die|wat|wie|waar|hoe|eerst|daarna|later|vorige|volgende|laatste|eerste|weggehaald|weggegooid|ingetrokken|verhuisd|overgenomen|teruggedraaid|losgelaten|aangepast|gevraagd|geblokkeerd|gedeblokkeerd|gestuurd|versleten|herinnering|aanvaard|heropend|geopend|geremd|opgeruimd|opruimen|uitgevoerd|ingelezen|geïmporteerd|geëxporteerd|bevestigd|genegeerd|veranderd|verdwenen|opgeheven|vastgelegd|vastgelopen|geëscaleerd|geaccepteerd|geschaald|leeggemaakt|vernieuwd|beëindigd|bereikt|mislukte|afgebouwd|gezet|weg|wel|ja|nee|minder|meer|dan|over|vol|laag|hoog|kritiek|waarschuwing|waarschuwingen|lezen|schrijven|lijst|naam|namen|regel|regels|waarde|geheim|geheimen|schijf|schijven|geheugen|netwerk|poort|poorten|adres|adressen|bestand|bestanden|map|mappen|pakket|pakketten|antwoord|antwoordt|bevat|begint|eindigt|gevraagde|voorbeeld|uitleg|oorzaak|gevolg|gevolgen|oplossing|reden|dag|week|maand|maanden|weken|minuut|seconden|seconde)\b`)

type out struct {
	File    string `json:"f"`
	Line    int    `json:"l"`
	Callee  string `json:"c"`
	Pattern string `json:"p"`
}

var fset = token.NewFileSet()

func callee(c *ast.CallExpr) string {
	switch f := c.Fun.(type) {
	case *ast.SelectorExpr:
		if x, ok := f.X.(*ast.Ident); ok {
			return x.Name + "." + f.Sel.Name
		}
		if x, ok := f.X.(*ast.SelectorExpr); ok {
			return x.Sel.Name + "." + f.Sel.Name
		}
		return "?." + f.Sel.Name
	case *ast.Ident:
		return f.Name
	}
	return "?"
}

func isLog(c string) bool {
	parts := strings.SplitN(c, ".", 2)
	if len(parts) != 2 {
		return false
	}
	r, m := strings.ToLower(parts[0]), parts[1]
	if r == "slog" || strings.Contains(r, "log") {
		switch m {
		case "Info", "Warn", "Error", "Debug", "InfoContext", "WarnContext", "ErrorContext", "DebugContext", "Printf", "Println", "Fatalf", "Fatal":
			return true
		}
	}
	return false
}

func lit(e ast.Expr) (string, bool) {
	b, ok := e.(*ast.BasicLit)
	if !ok || b.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(b.Value)
	return s, err == nil
}

// constCat returns a concatenated string of only literal parts ("a " + "b")
// as one text, like the format of a long Sprintf.
func constCat(e ast.Expr) (string, bool) {
	b, ok := e.(*ast.BinaryExpr)
	if !ok || b.Op != token.ADD {
		return "", false
	}
	l, ok1 := constCatOrLit(b.X)
	r, ok2 := constCatOrLit(b.Y)
	return l + r, ok1 && ok2
}

func constCatOrLit(e ast.Expr) (string, bool) {
	if s, ok := lit(e); ok {
		return s, true
	}
	return constCat(e)
}

// markDone marks an expression and everything in it as handled.
func markDone(e ast.Expr, done map[ast.Node]bool) {
	ast.Inspect(e, func(n ast.Node) bool {
		if n != nil {
			done[n] = true
		}
		return true
	})
}

// sqlCond is a lone SQL condition, such as status <> 'bezig' or
// resolved_at IS NOT NULL: a value or keyword of the database that happens to
// read as Dutch, not a text for a person.
var sqlCond = regexp.MustCompile(`^[a-z_][a-z0-9_.]* ((=|<>|!=) '[^']*'|IS (NOT )?NULL)$`)

func skip(s string) bool {
	if len(s) > 4000 || !nl.MatchString(s) || sqlCond.MatchString(s) {
		return true
	}
	u := strings.ToUpper(s)
	for _, k := range []string{"SELECT ", "INSERT INTO", "UPDATE ", "DELETE FROM", "CREATE TABLE", " WHERE "} {
		if strings.Contains(u, k) && strings.Contains(s, " ") && (strings.Contains(s, "$1") || strings.Contains(u, "FROM ") || strings.Contains(u, "SET ")) {
			return true
		}
	}
	if strings.Contains(s, "\n") && (strings.Contains(s, "#!/") || strings.Contains(s, "set -e") || strings.Count(s, "\n") > 6) {
		return true
	}
	return false
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "gebruik: goextract <map>  (JSON-regels op stdout)")
		os.Exit(2)
	}
	root := os.Args[1]
	var res []out
	seen := map[string]bool{}
	add := func(pos token.Pos, c, p string) {
		if skip(p) {
			return
		}
		ps := fset.Position(pos)
		rel, _ := filepath.Rel(root, ps.Filename)
		k := p
		if seen[k] {
			return
		}
		seen[k] = true
		res = append(res, out{rel, ps.Line, c, p})
	}
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			n := info.Name()
			if n == "web" || n == "node_modules" || n == "vendor" || n == "testdata" || n == "gen" || strings.HasPrefix(n, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return nil
		}
		done := map[ast.Node]bool{}
		var stack []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			stack = append(stack, n)
			if done[n] {
				return true
			}
			// context: nearest enclosing call
			ctx := ""
			for i := len(stack) - 2; i >= 0; i-- {
				if c, ok := stack[i].(*ast.CallExpr); ok {
					ctx = callee(c)
					break
				}
			}
			if isLog(ctx) {
				return true
			}
			switch x := n.(type) {
			case *ast.ImportSpec, *ast.Field:
				// tags / imports
				if fl, ok := x.(*ast.Field); ok && fl.Tag != nil {
					done[fl.Tag] = true
				}
				if _, ok := x.(*ast.ImportSpec); ok {
					return false
				}
			case *ast.CallExpr:
				c := callee(x)
				if isLog(c) {
					return false
				}
				if strings.HasSuffix(c, "printf") || strings.HasSuffix(c, "Sprintf") || strings.HasSuffix(c, "Errorf") || strings.HasSuffix(c, "Printf") {
					for _, a := range x.Args {
						if s, ok := constCat(a); ok && strings.Contains(s, "%") {
							markDone(a, done)
							add(a.Pos(), c, s)
							break
						}
						if s, ok := lit(a); ok && strings.Contains(s, "%") {
							done[a] = true
							add(a.Pos(), c, s)
							break
						}
						if s, ok := lit(a); ok {
							done[a] = true
							add(a.Pos(), c, strings.ReplaceAll(s, "%", "%%"))
							break
						}
					}
				}
			case *ast.BinaryExpr:
				if x.Op != token.ADD {
					return true
				}
				// flatten
				var parts []ast.Expr
				var flat func(e ast.Expr)
				flat = func(e ast.Expr) {
					if b, ok := e.(*ast.BinaryExpr); ok && b.Op == token.ADD {
						done[b] = true
						flat(b.X)
						flat(b.Y)
						return
					}
					if p, ok := e.(*ast.ParenExpr); ok {
						if b, ok := p.X.(*ast.BinaryExpr); ok && b.Op == token.ADD {
							flat(b)
							return
						}
					}
					parts = append(parts, e)
				}
				flat(x)
				var sb strings.Builder
				hasLit := false
				for _, p := range parts {
					if s, ok := lit(p); ok {
						done[p] = true
						hasLit = true
						sb.WriteString(strings.ReplaceAll(s, "%", "%%"))
					} else {
						sb.WriteString("%s")
					}
				}
				if hasLit {
					add(x.Pos(), "+", sb.String())
				}
			case *ast.BasicLit:
				if s, ok := lit(x); ok {
					add(x.Pos(), ctx, strings.ReplaceAll(s, "%", "%%"))
				}
			}
			return true
		})
		return nil
	})
	enc := json.NewEncoder(os.Stdout)
	for _, r := range res {
		_ = enc.Encode(r)
	}
	fmt.Fprintln(os.Stderr, len(res))
}
