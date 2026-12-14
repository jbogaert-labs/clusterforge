package textdiff

import (
	"strings"
	"testing"
)

func TestDiff(t *testing.T) {
	if d, n := Diff("a\nb\n", "a\nb\n", "oud", "nieuw"); d != "" || n != 0 {
		t.Fatalf("gelijk: %q %d", d, n)
	}
	a := "een\ntwee\ndrie\nvier\nvijf\nzes\nzeven\nacht\n"
	b := "een\ntwee\ndrie\nVIER\nvijf\nzes\nzeven\nacht\nnegen\n"
	d, n := Diff(a, b, "oud", "nieuw")
	if n != 2 {
		t.Fatalf("aantal gewijzigde regels: %d\n%s", n, d)
	}
	for _, want := range []string{"--- oud", "+++ nieuw", "-vier", "+VIER", "+negen", " drie"} {
		if !strings.Contains(d, want) {
			t.Errorf("diff mist %q:\n%s", want, d)
		}
	}
	// Ver uit elkaar: twee blokken met elk drie regels context.
	var lines []string
	for i := range 30 {
		lines = append(lines, strings.Repeat("r", i+1))
	}
	x := strings.Join(lines, "\n") + "\n"
	lines[2], lines[25] = "A", "B"
	d, n = Diff(x, strings.Join(lines, "\n")+"\n", "a", "b")
	if n != 2 || strings.Count(d, "@@ -") != 2 || strings.Contains(d, " "+strings.Repeat("r", 10)+"\n") {
		t.Fatalf("twee blokken verwacht (%d):\n%s", n, d)
	}
	big := strings.Repeat("x\n", 2000)
	if d, n := Diff(big, big+"y\n"+big, "a", "b"); d != "" || n != -1 {
		t.Fatalf("te groot: %d", n)
	}
}
