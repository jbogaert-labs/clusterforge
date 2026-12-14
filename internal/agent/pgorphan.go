package agent

// Een achtergebleven postmaster onder Patroni (protocol.DBPGOrphan, incident
// 6/12). De agent leest of Patroni draait, welke postmaster er volgens
// postmaster.pid in de datamap draait en wie zijn ouder is. Is dat niet de
// Patroni van nu, dan is de postmaster achtergebleven van een Patroni die
// hard gestopt werd. Stoppen gebeurt alleen op verzoek van de server, met
// SIGQUIT: dat is wat pg_ctl stop -m immediate doet.

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// pgSignal stuurt een signaal naar een proces; tests vervangen het.
var pgSignal = syscall.Kill

// pgOrphanWait is hoe lang de agent wacht tot de postmaster weg is.
var pgOrphanWait = 30 * time.Second

func (a *Agent) dbPGOrphan(ctx context.Context, req *protocol.DBPGOrphanRequest) protocol.DBResponse {
	res := protocol.DBResponse{Servers: []protocol.DBServer{}}
	if req == nil {
		res.Error = "geen actie in het verzoek"
		return res
	}
	st, err := a.pgOrphanInspect(ctx)
	res.PGOrphan = st
	if err != nil {
		res.Error = err.Error()
		return res
	}
	switch req.Action {
	case protocol.PGOrphanInspect:
		return res
	case protocol.PGOrphanStop:
		if !st.Stuck() || st.PostmasterPID != req.PID || req.PID <= 1 {
			res.Error = fmt.Sprintf("postmaster %d is niet (meer) achtergebleven; niets gestopt", req.PID)
			return res
		}
		if err := pgSignal(req.PID, syscall.SIGQUIT); err != nil {
			res.Error = fmt.Sprintf("postmaster %d stoppen (immediate): %v", req.PID, err)
			return res
		}
		deadline := time.Now().Add(pgOrphanWait)
		for a.procAlive(req.PID) && time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				res.Error = ctx.Err().Error()
				return res
			case <-time.After(500 * time.Millisecond):
			}
		}
		if a.procAlive(req.PID) {
			res.Error = fmt.Sprintf("postmaster %d draait na %s nog", req.PID, pgOrphanWait)
			return res
		}
		st.Done = fmt.Sprintf("achtergebleven postmaster %d gestopt (immediate); Patroni start PostgreSQL zelf opnieuw", req.PID)
		if again, err := a.pgOrphanInspect(ctx); err == nil {
			again.Done = st.Done
			res.PGOrphan = again
		}
	default:
		res.Error = fmt.Sprintf("onbekende actie %q", req.Action)
	}
	return res
}

// pgOrphanInspect leest Patroni en de postmaster in zijn datamap.
func (a *Agent) pgOrphanInspect(ctx context.Context) (*protocol.DBPGOrphanResult, error) {
	st := &protocol.DBPGOrphanResult{}
	out, _ := a.dbRun(ctx, "systemctl", "show", "--property=Id,LoadState,ActiveState,MainPID,ExecStart,Environment", "patroni.service")
	kv := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			kv[k] = v
		}
	}
	if kv["LoadState"] == "not-found" || kv["Id"] == "" {
		return st, fmt.Errorf("geen Patroni op deze node")
	}
	st.PatroniActive = kv["ActiveState"] == "active"
	st.PatroniPID, _ = strconv.Atoi(kv["MainPID"])
	file := a.patroniFile(kv)
	if file == "" {
		return st, fmt.Errorf("geen configbestand van Patroni gevonden")
	}
	c, err := a.readPatroni(file)
	if err != nil {
		return st, err
	}
	if c.dataDir == "" {
		return st, fmt.Errorf("de config van Patroni noemt geen data_dir")
	}
	st.DataDir = c.dataDir
	if code, body, err := a.patroniGet(ctx, "/patroni", 3*time.Second); err == nil && code > 0 {
		var v patroniState
		if json.Unmarshal(body, &v) == nil {
			st.PatroniState, st.PatroniRole = v.State, v.Role
		}
	}
	p, err := a.path(filepath.Join(c.dataDir, "postmaster.pid"))
	if err != nil {
		return st, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return st, nil // geen postmaster
	}
	first, _, _ := strings.Cut(string(b), "\n")
	pid, _ := strconv.Atoi(strings.TrimSpace(first))
	if pid <= 1 || !a.procAlive(pid) {
		return st, nil
	}
	ppid, start, ok := a.procStat(pid)
	if !ok {
		return st, nil
	}
	if comm := strings.TrimSpace(a.procFile(pid, "comm")); comm != "" && comm != "postgres" && comm != "postmaster" {
		return st, nil // postmaster.pid wijst naar een ander proces
	}
	st.PostmasterPID, st.PostmasterPPID = pid, ppid
	if f := strings.Fields(a.procRead("/proc/uptime")); len(f) > 0 {
		if up, err := strconv.ParseFloat(f[0], 64); err == nil {
			st.AgeSeconds = max(int64(up)-int64(start/clockTicks), 0)
		}
	}
	st.Processes = a.procChildren(pid)
	// Wees: Patroni draait, is niet de ouder, en beheert de postmaster niet
	// (bug 8/12). Een Patroni die na een herstart de draaiende postmaster
	// overnam, meldt running: dat is geen wees, ook al is PID 1 de ouder.
	st.Orphan = st.PatroniActive && st.PatroniPID > 0 && ppid != st.PatroniPID &&
		protocol.PatroniStuck(st.PatroniState, st.PatroniRole)
	return st, nil
}

func (a *Agent) procRead(p string) string {
	q, err := a.path(p)
	if err != nil {
		return ""
	}
	b, _ := os.ReadFile(q)
	return string(b)
}

func (a *Agent) procFile(pid int, name string) string {
	return a.procRead("/proc/" + strconv.Itoa(pid) + "/" + name)
}

func (a *Agent) procAlive(pid int) bool {
	q, err := a.path("/proc/" + strconv.Itoa(pid))
	if err != nil {
		return false
	}
	if _, err := os.Stat(q); err != nil {
		return false
	}
	// Een zombie telt niet als levend.
	stat := a.procFile(pid, "stat")
	if i := strings.LastIndexByte(stat, ')'); i >= 0 {
		if f := strings.Fields(stat[i+1:]); len(f) > 0 && f[0] == "Z" {
			return false
		}
	}
	return true
}

// procStat geeft de ouder en de starttijd (in ticks sinds de boot).
func (a *Agent) procStat(pid int) (ppid int, start uint64, ok bool) {
	stat := a.procFile(pid, "stat")
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, 0, false
	}
	// Na de naam: state ppid pgrp ... veld 22 (starttime) is index 19.
	f := strings.Fields(stat[i+1:])
	if len(f) < 20 {
		return 0, 0, false
	}
	ppid, _ = strconv.Atoi(f[1])
	start, _ = strconv.ParseUint(f[19], 10, 64)
	return ppid, start, true
}

// procChildren geeft de procestitels van de kinderen van pid, hoogstens 16.
func (a *Agent) procChildren(pid int) []string {
	root, err := a.path("/proc")
	if err != nil {
		return nil
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		child, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if pp, _, ok := a.procStat(child); ok && pp == pid {
			cmd := strings.TrimSpace(strings.ReplaceAll(a.procFile(child, "cmdline"), "\x00", " "))
			out = append(out, cmp.Or(cmd, strings.TrimSpace(a.procFile(child, "comm"))))
			if len(out) == 16 {
				break
			}
		}
	}
	return out
}
