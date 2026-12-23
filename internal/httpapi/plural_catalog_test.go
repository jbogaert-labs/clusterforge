package httpapi

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/locale"
)

// pluralTexts finds every plural(n, "one", "many") call in this package and
// gives the texts it can produce, with the string literals around it in the
// same concatenation: "1 one…" and "%d many…". Other operands become %s.
func pluralTexts(t *testing.T) map[string]string {
	t.Helper()
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	out := map[string]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		inChain := map[ast.Node]bool{}
		chained := map[*ast.CallExpr]bool{}
		ast.Inspect(file, func(n ast.Node) bool {
			if b, ok := n.(*ast.BinaryExpr); ok && b.Op == token.ADD && !inChain[b] {
				var parts []ast.Expr
				var flat func(e ast.Expr)
				flat = func(e ast.Expr) {
					if bb, ok := e.(*ast.BinaryExpr); ok && bb.Op == token.ADD {
						inChain[bb] = true
						flat(bb.X)
						flat(bb.Y)
						return
					}
					parts = append(parts, e)
				}
				flat(b)
				for _, p := range parts {
					if c, ok := p.(*ast.CallExpr); ok && isPlural(c) {
						chained[c] = true
					}
				}
				collect(fset, parts, out)
				return true
			}
			if c, ok := n.(*ast.CallExpr); ok && isPlural(c) && !chained[c] {
				// A plural call that is not part of a concatenation.
				collect(fset, []ast.Expr{c}, out)
			}
			return true
		})
	}
	return out
}

func isPlural(c *ast.CallExpr) bool {
	id, ok := c.Fun.(*ast.Ident)
	return ok && id.Name == "plural" && len(c.Args) == 3
}

func collect(fset *token.FileSet, parts []ast.Expr, out map[string]string) {
	idx := -1
	for i, p := range parts {
		if c, ok := p.(*ast.CallExpr); ok && isPlural(c) {
			idx = i
		}
	}
	if idx < 0 {
		return
	}
	c := parts[idx].(*ast.CallExpr)
	one, err1 := strconv.Unquote(lit(c.Args[1]))
	many, err2 := strconv.Unquote(lit(c.Args[2]))
	if err1 != nil || err2 != nil {
		return
	}
	for _, form := range []string{"1 " + one, "%d " + many} {
		var b strings.Builder
		for i, p := range parts {
			switch {
			case i == idx:
				b.WriteString(form)
			case lit(p) != "":
				s, _ := strconv.Unquote(lit(p))
				b.WriteString(s)
			default:
				b.WriteString("%s")
			}
		}
		out[b.String()] = fset.Position(c.Pos()).String()
	}
}

func lit(e ast.Expr) string {
	if l, ok := e.(*ast.BasicLit); ok && l.Kind == token.STRING {
		return l.Value
	}
	return ""
}

// TestPluralTextsTranslated: every count text (such as "3 schijven zijn
// (bijna) vol") must have its English form in the catalogue, for one and for
// more, so /attention and the other overviews are English in English.
func TestPluralTextsTranslated(t *testing.T) {
	texts := pluralTexts(t)
	if len(texts) < 50 {
		t.Fatalf("only %d plural texts found", len(texts))
	}
	for text, pos := range texts {
		sample := strings.ReplaceAll(strings.ReplaceAll(text, "%d", "7"), "%s", "node-a")
		if got := locale.Translate("en", sample); dutchWords.MatchString(literals.ReplaceAllString(got, " ")) {
			t.Errorf("%s: %q has no English form (got %q)", pos, text, got)
		}
	}
}
