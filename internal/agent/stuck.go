package agent

// Testronde 30/11, punt 10 en 11: wat vastzit in de kernel. Een FUSE-mount
// (weed mount) die niet meer antwoordt, trekt elk proces dat erop leest in
// D-state; een grijze Proxmox-node heeft pvestatd of iscsiadm in D-state.
// stuckWatch kijkt elke minuut:
//   - welke processen in D-state staan, en meldt die welke er ook de ronde
//     ervoor al stonden (een korte D-state bij gewone schijf-I/O telt niet);
//   - of elke FUSE-mount een lookup van een naam die niet bestaat binnen
//     ProbeTimeout beantwoordt; zo'n lookup gaat altijd naar de daemon, de
//     kernel kan hem niet uit zijn cache halen.
//
// Een lookup op een vastzittende mount komt zelf in D-state. Daarom loopt
// er per mount hoogstens één tegelijk: zolang de vorige niet terug is, start
// er geen nieuwe en telt de mount als vast.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const (
	stuckEvery        = time.Minute
	stuckProbeTimeout = 10 * time.Second
	// stuckMountAfter: zo lang moet een lookup hangen voor de mount als
	// vast telt.
	stuckMountAfter = 30 * time.Second
)

type stuckWatch struct {
	root  string
	now   func() time.Time
	probe func(path string) error
	// wait is hoe lang scan op een lookup wacht.
	wait time.Duration

	mu       sync.Mutex
	seen     map[int]time.Time // pid → eerst in D-state gezien
	inflight map[string]time.Time
	last     *protocol.StuckFacts
	lastKey  string
}

func newStuckWatch(root string) *stuckWatch {
	return &stuckWatch{root: root, now: time.Now, wait: stuckProbeTimeout, seen: map[int]time.Time{}, inflight: map[string]time.Time{},
		probe: func(p string) error {
			_, err := os.Lstat(filepath.Join(p, ".cf-agent-bestaat-niet"))
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}}
}

func (w *stuckWatch) path(p string) string {
	if w.root == "" {
		return p
	}
	return filepath.Join(w.root, p)
}

func (w *stuckWatch) read(p string) string {
	b, err := os.ReadFile(w.path(p))
	if err != nil {
		return ""
	}
	return string(b)
}

// procState leest naam en toestand uit /proc/<pid>/stat.
func procState(stat string) (comm string, state byte, ok bool) {
	i, j := strings.IndexByte(stat, '('), strings.LastIndexByte(stat, ')')
	if i < 0 || j < i || j+2 >= len(stat) {
		return "", 0, false
	}
	return stat[i+1 : j], stat[j+2], true
}

// owner geeft de unit of container van een proces.
func (w *stuckWatch) owner(pid int) (unit, container string) {
	return cgroupOwner(w.read("/proc/" + strconv.Itoa(pid) + "/cgroup"))
}

// fuseMounts geeft de FUSE-mounts uit /proc/mounts.
func (w *stuckWatch) fuseMounts() [][2]string {
	var out [][2]string
	for line := range strings.SplitSeq(w.read("/proc/mounts"), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || !strings.HasPrefix(f[2], "fuse.") {
			continue
		}
		// \040 is een spatie in /proc/mounts.
		out = append(out, [2]string{strings.ReplaceAll(f[1], `\040`, " "), f[2]})
	}
	return out
}

// mountOwner zoekt het proces dat de mount bedient: een proces waarvan een
// argument het pad is (weed mount -dir=/mnt/x, sshfs host: /mnt/x).
func (w *stuckWatch) mountOwner(mp string, pids []int) (unit, container string) {
	for _, pid := range pids {
		args := strings.Split(strings.TrimRight(w.read("/proc/"+strconv.Itoa(pid)+"/cmdline"), "\x00"), "\x00")
		if slices.ContainsFunc(args, func(a string) bool { return a == mp || strings.HasSuffix(a, "="+mp) }) {
			if u, c := w.owner(pid); u != "" || c != "" {
				return u, c
			}
		}
	}
	return "", ""
}

// scan kijkt één keer en geeft de stand, en of die anders is dan de vorige.
func (w *stuckWatch) scan() (*protocol.StuckFacts, bool) {
	now := w.now()
	ents, _ := os.ReadDir(w.path("/proc"))
	var pids []int
	type dproc struct {
		pid  int
		comm string
	}
	var ds []dproc
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		pids = append(pids, pid)
		comm, state, ok := procState(w.read("/proc/" + e.Name() + "/stat"))
		if ok && state == 'D' {
			ds = append(ds, dproc{pid, comm})
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	out := &protocol.StuckFacts{At: now.UTC()}
	next := map[int]time.Time{}
	for _, d := range ds {
		first, ok := w.seen[d.pid]
		if !ok {
			next[d.pid] = now
			continue
		}
		next[d.pid] = first
		if len(out.Processes) >= protocol.StuckMaxProcesses {
			out.More++
			continue
		}
		p := protocol.StuckProcess{PID: d.pid, Comm: d.comm, WChan: strings.TrimSpace(w.read("/proc/" + strconv.Itoa(d.pid) + "/wchan")), Since: first.UTC()}
		p.Unit, p.Container = w.owner(d.pid)
		out.Processes = append(out.Processes, p)
	}
	w.seen = next

	for _, m := range w.fuseMounts() {
		mp, typ := m[0], m[1]
		start, busy := w.inflight[mp]
		if !busy {
			start = now
			w.inflight[mp] = now
			done := make(chan struct{})
			go func() {
				_ = w.probe(w.path(mp))
				w.mu.Lock()
				delete(w.inflight, mp)
				w.mu.Unlock()
				close(done)
			}()
			w.mu.Unlock()
			select {
			case <-done:
			case <-time.After(w.wait):
			}
			w.mu.Lock()
			if _, still := w.inflight[mp]; !still {
				continue
			}
		}
		if now.Sub(start) < stuckMountAfter && w.wait < stuckMountAfter {
			// Net gestart en nog niet terug: de volgende ronde beslist.
			continue
		}
		sm := protocol.StuckMount{Path: mp, FSType: typ, Since: start.UTC()}
		sm.Unit, sm.Container = w.mountOwner(mp, pids)
		out.Mounts = append(out.Mounts, sm)
	}
	sort.Slice(out.Processes, func(i, j int) bool { return out.Processes[i].PID < out.Processes[j].PID })
	sort.Slice(out.Mounts, func(i, j int) bool { return out.Mounts[i].Path < out.Mounts[j].Path })
	if len(out.Processes) == 0 && len(out.Mounts) == 0 && out.More == 0 {
		out = nil
	}
	key := stuckKey(out)
	changed := key != w.lastKey
	w.last, w.lastKey = out, key
	return out, changed
}

// stuckKey is wat telt als verandering: welke mounts en welke processen.
func stuckKey(f *protocol.StuckFacts) string {
	if f == nil {
		return ""
	}
	var b strings.Builder
	for _, m := range f.Mounts {
		b.WriteString("m:" + m.Path + ";")
	}
	for _, p := range f.Processes {
		b.WriteString(strconv.Itoa(p.PID) + ";")
	}
	return b.String()
}

// current geeft de laatste stand.
func (w *stuckWatch) current() *protocol.StuckFacts {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.last
}

// stuckLoop kijkt elke minuut en stuurt meteen facts als er iets bijkomt
// of weggaat.
func (a *Agent) stuckLoop(ctx context.Context) {
	t := time.NewTicker(stuckEvery)
	defer t.Stop()
	for {
		if _, changed := a.stuck.scan(); changed {
			a.signal(a.factsNow)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
