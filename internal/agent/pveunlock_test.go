package agent

import (
	"slices"
	"testing"
)

// TestActiveTasks: Slot vrijgeven weigert zolang Proxmox nog een taak voor
// de gast heeft (testronde 30/11, punt 12).
func TestActiveTasks(t *testing.T) {
	got, err := activeTasks([]byte(`[{"type":"vzdump","upid":"UPID:i9:1"},{"type":"qmstart","status":"OK"}]`))
	if err != nil || !slices.Equal(got, []string{"vzdump"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, err := activeTasks([]byte(`[]`)); err != nil || len(got) != 0 {
		t.Fatalf("leeg: %v, %v", got, err)
	}
	if _, err := activeTasks([]byte(`kapot`)); err == nil {
		t.Fatal("kapotte uitvoer moet een fout geven")
	}
}
