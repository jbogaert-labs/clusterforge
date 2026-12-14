package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/precopy"
)

// Een cluster zonder database (Mailrelay) gaf databases: null en liet
// Specificatie → Wijzigen crashen.
func TestPreCopyAdviceEmptyLists(t *testing.T) {
	b, err := json.Marshal(toAPIPreCopyAdvice(precopy.Advice{}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"databases":[]`) || !strings.Contains(string(b), `"notes":[]`) {
		t.Fatalf("lege lijsten moeten [] zijn: %s", b)
	}
}
