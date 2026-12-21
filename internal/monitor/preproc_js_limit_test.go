package monitor

import (
	"strings"
	"testing"
)

// TestRunJSLimits: a JavaScript step that keeps allocating is stopped, and
// oversized values are refused (security review CF-17).
func TestRunJSLimits(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates a few hundred MiB")
	}
	_, err := runJS(`var a = []; while (true) { a.push(new Array(1 << 16).fill(value)); }`, "x")
	if err == nil || !strings.Contains(err.Error(), "geheugen") {
		t.Fatalf("allocating script: %v", err)
	}
	if _, err := runJS(`return value;`, strings.Repeat("x", maxJSValue+1)); err == nil {
		t.Fatal("oversized input accepted")
	}
	if _, err := runJS(`return value.repeat(5);`, strings.Repeat("x", maxJSValue/4)); err == nil {
		t.Fatal("oversized output accepted")
	}
	if out, err := runJS(`return value + "!";`, "ok"); err != nil || out != "ok!" {
		t.Fatalf("normal step: %q %v", out, err)
	}
}
