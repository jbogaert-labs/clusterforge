package agent

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Bug 7/12 (Z2mini): een sensor die ~61 s hangt, mag niet bij elke ronde
// een nieuwe hangende lezing (D-state-thread) starten.
func TestReadSensorSlowSkipped(t *testing.T) {
	oldT, oldS := sensorTimeout, sensorSkip
	sensorTimeout, sensorSkip = 100*time.Millisecond, time.Hour
	t.Cleanup(func() { sensorTimeout, sensorSkip = oldT, oldS })

	dir := t.TempDir()
	ok := filepath.Join(dir, "temp1_input")
	if err := os.WriteFile(ok, []byte("42000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v, good := readSensor(ok); !good || v != "42000" {
		t.Fatalf("snelle sensor: %q %v", v, good)
	}

	// Een FIFO zonder schrijver blokkeert bij openen, zoals een hangende zone.
	slow := filepath.Join(dir, "temp2_input")
	if err := syscall.Mkfifo(slow, 0o644); err != nil {
		t.Skip("geen fifo:", err)
	}
	start := time.Now()
	if _, good := readSensor(slow); good {
		t.Fatal("trage sensor gaf een waarde")
	}
	if time.Since(start) > time.Second {
		t.Fatal("wachtte langer dan de timeout")
	}
	// Opnieuw: overgeslagen, meteen, zonder nieuwe lezing.
	start = time.Now()
	if _, good := readSensor(slow); good || time.Since(start) > 20*time.Millisecond {
		t.Fatal("trage sensor niet overgeslagen")
	}
	sensors.Lock()
	busy := sensors.busy[slow]
	sensors.Unlock()
	if !busy {
		t.Fatal("de hangende lezing hoort nog bezig te zijn")
	}
	// Ook na de overslaantijd geen tweede lezing zolang de eerste hangt.
	sensors.Lock()
	sensors.slow[slow] = time.Now().Add(-time.Second)
	sensors.Unlock()
	if _, good := readSensor(slow); good {
		t.Fatal("tweede lezing gestart terwijl de eerste hangt")
	}
	// Lezing losmaken zodat de goroutine eindigt.
	if f, err := os.OpenFile(slow, os.O_WRONLY, 0); err == nil {
		_ = f.Close()
	}
}
