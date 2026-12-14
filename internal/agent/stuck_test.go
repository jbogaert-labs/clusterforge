package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestStuckWatch: een proces telt pas als vast na twee rondes in D-state;
// een FUSE-mount waarvan de lookup blijft hangen, telt als vast met de unit
// van de daemon; er loopt per mount hoogstens één lookup.
func TestStuckWatch(t *testing.T) {
	root := t.TempDir()
	write := func(p, data string) {
		t.Helper()
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("proc/100/stat", "100 (lidarr) D 1 100 100 0")
	write("proc/100/wchan", "request_wait_answer")
	write("proc/100/cgroup", "0::/system.slice/docker-"+"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef.scope\n")
	write("proc/200/stat", "200 (weed) S 1 200 200 0")
	write("proc/200/cmdline", "weed\x00mount\x00-dir=/mnt/media\x00")
	write("proc/200/cgroup", "0::/system.slice/cf-platform-mount.service\n")
	write("proc/300/stat", "300 (bash (x)) R 1")
	write("proc/mounts", "weed /mnt/media fuse.weed rw 0 0\nlxcfs /var/lib/lxcfs fuse.lxcfs rw 0 0\nproc /proc proc rw 0 0\n")

	w := newStuckWatch(root)
	w.wait = 20 * time.Millisecond
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	w.now = func() time.Time { return clock }
	hang := make(chan struct{})
	probes := map[string]int{}
	w.probe = func(p string) error {
		w.mu.Lock()
		probes[p]++
		w.mu.Unlock()
		if p == filepath.Join(root, "/mnt/media") {
			<-hang
		}
		return nil
	}
	defer close(hang)

	f, changed := w.scan()
	if f != nil || changed {
		t.Fatalf("eerste ronde: %+v %v", f, changed)
	}
	clock = clock.Add(time.Minute)
	f, changed = w.scan()
	if f == nil || !changed || len(f.Processes) != 1 || f.Processes[0].Comm != "lidarr" || f.Processes[0].WChan != "request_wait_answer" ||
		f.Processes[0].Container != "0123456789ab" || len(f.Mounts) != 1 {
		t.Fatalf("tweede ronde: %+v", f)
	}
	m := f.Mounts[0]
	if m.Path != "/mnt/media" || m.FSType != "fuse.weed" || m.Unit != "cf-platform-mount.service" || !m.Since.Equal(clock.Add(-time.Minute)) {
		t.Fatalf("mount: %+v", m)
	}
	if _, changed := w.scan(); changed {
		t.Fatal("niets nieuws gaf toch een verandering")
	}
	w.mu.Lock()
	n, lx := probes[filepath.Join(root, "/mnt/media")], probes[filepath.Join(root, "/var/lib/lxcfs")]
	w.mu.Unlock()
	if n != 1 || lx != 3 {
		t.Fatalf("lookups: media %d, lxcfs %d", n, lx)
	}
	// Het proces is weg: dat is een verandering.
	write("proc/100/stat", "100 (lidarr) S 1")
	if f, changed := w.scan(); !changed || len(f.Processes) != 0 || len(f.Mounts) != 1 {
		t.Fatalf("proces weg: %+v %v", f, changed)
	}
}

func TestProcState(t *testing.T) {
	if c, s, ok := procState("42 (a) b) D 1 2"); !ok || c != "a) b" || s != 'D' {
		t.Fatalf("%q %c %v", c, s, ok)
	}
	if _, _, ok := procState("kapot"); ok {
		t.Fatal("kapotte stat aanvaard")
	}
}
