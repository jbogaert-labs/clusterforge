package httpapi

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// attentionIDsInSource zoekt in de broncode van dit pakket elk vast id van
// een regel in Aandacht nodig: add("id", …) en AttentionItem{Id: "id"} of
// Id: "prefix-" + …. Voor een samengesteld id telt het vaste begin. Een
// AttentionItem dat zelf een Help meegeeft, heeft zijn uitleg al.
func attentionIDsInSource(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	ids := map[string]string{}
	lit := func(e ast.Expr) (string, bool) {
		for {
			b, ok := e.(*ast.BinaryExpr)
			if !ok || b.Op != token.ADD {
				break
			}
			e = b.X
		}
		bl, ok := e.(*ast.BasicLit)
		if !ok || bl.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(bl.Value)
		return s, err == nil && s != ""
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "add" && len(x.Args) >= 5 {
					if s, ok := lit(x.Args[0]); ok {
						ids[s] = fset.Position(x.Pos()).String()
					}
				}
			case *ast.CompositeLit:
				sel, ok := x.Type.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "AttentionItem" {
					return true
				}
				id, hasHelp := "", false
				for _, el := range x.Elts {
					kv, ok := el.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					k, ok := kv.Key.(*ast.Ident)
					if !ok {
						continue
					}
					switch k.Name {
					case "Id":
						id, _ = lit(kv.Value)
					case "Help":
						hasHelp = true
					}
				}
				if id != "" && !hasHelp {
					ids[id] = fset.Position(x.Pos()).String()
				}
			}
			return true
		})
	}
	return ids
}

// Backlog 68: elke regel in Aandacht nodig heeft een uitleg "Wat kun je
// doen". Een nieuwe regel zonder uitleg laat deze test falen.
func TestAttentionIDsHaveHelp(t *testing.T) {
	ids := attentionIDsInSource(t)
	if len(ids) < 35 {
		t.Fatalf("maar %d ids gevonden; zoekt de test nog goed?", len(ids))
	}
	var missing []string
	for id, pos := range ids {
		if helpFor(id) == "" {
			missing = append(missing, id+" ("+pos+")")
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("geen uitleg in attentionHelp voor:\n%s", strings.Join(missing, "\n"))
	}
}
