package agent

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Items for what a ZFS pool says about its own data, from zpool status. A
// pool that is ONLINE can still hold blocks it cannot read back: only a
// scrub finds those, and only the error counts show a disk that starts to
// fail while the pool still works.
//
//	cf.pool.zfs[<pool>,errors]         data errors the pool knows of: blocks it could not repair
//	cf.pool.zfs[<pool>,device.errors]  read, write and checksum errors counted on its disks
//	cf.pool.zfs[<pool>,scrub.errors]   errors the last scrub that finished left unrepaired
//	cf.pool.zfs[<pool>,scrub.age]      seconds since the pool was last scrubbed
//
// They have a key of their own: an agent from before them answers that it
// does not know the key, and the server reads that as "update the agent".
//
// The counts of the disks stay until someone clears them (zpool clear) or
// the pool is imported again; the data errors stay until what was damaged
// is gone and a scrub finished after that.
//
// zpool keeps one scan per pool and shows that one: while a scrub runs,
// after one was stopped, after a resilver and after a scrub of the known
// errors only (zpool scrub -e), the result of the scrub before it is not
// shown, and scrub.errors does not apply until the next scrub finishes.
// scrub.age then counts from the scan that is shown: 0 while a scrub runs,
// from the moment a scrub was stopped, from the last resilver or scrub of
// the known errors, and from the making of a pool that never had a scan.
// It is then at most too low, so "not scrubbed for too long" comes late
// and never too early.

// poolHealthItems are the values of cf.pool.zfs.
var poolHealthItems = []string{"errors", "device.errors", "scrub.errors", "scrub.age"}

func init() {
	nativeItems["cf.pool.zfs"] = itemPoolZFS
}

func itemPoolZFS(ctx context.Context, r *itemReader, p []string) (string, error) {
	name, what := param(p, 0), param(p, 1)
	if name == "" || !slices.Contains(poolHealthItems, what) {
		return "", errors.New("geef een ZFS-pool en kies errors, device.errors, scrub.errors of scrub.age: cf.pool.zfs[rpool,scrub.age]")
	}
	pool, err := r.storagePool(ctx, name)
	if err != nil {
		return "", err
	}
	if pool.kind != poolZFS {
		return "", itemNotApplicable("alleen een ZFS-pool telt fouten en heeft een scrub")
	}
	return r.zfsHealthItem(ctx, pool.name, what)
}

// How far a scan of a pool got.
const (
	scanFinished = "finished"
	scanRunning  = "running"
	// scanStopped: canceled or paused.
	scanStopped = "stopped"
)

// zpoolScan is one scan of a pool as zpool status shows it.
type zpoolScan struct {
	state string
	// at is when it finished or stopped, or when a running one started;
	// zero when the agent could not read the moment.
	at time.Time
	// errors is what a finished scan could not repair.
	errors uint64
}

// zpoolStatus is what zpool status says about one pool.
type zpoolStatus struct {
	// scrub is the last scrub of the whole pool, nil when zpool does not
	// show one.
	scrub *zpoolScan
	// other is the last scan of another kind zpool shows: a resilver onto
	// a new disk, or a scrub of the known errors. Both read a part of
	// the pool.
	other *zpoolScan
	// unknown is the first line about a scan that the agent does not
	// know.
	unknown string
	// deviceErrors sums the read, write and checksum errors of the disks;
	// devices says whether the table with them was there.
	deviceErrors uint64
	devices      bool
	// dataErrors is the number of data errors; dataKnown says whether the
	// line with them was there.
	dataErrors uint64
	dataKnown  bool
}

// The lines zpool status writes about a scan: after "scan:" for a scrub or
// a resilver, and after "scrub:" for a scrub of the known errors. A
// sequential resilver names its device between brackets.
var (
	// "scrub repaired 0B in 00:02:11 with 0 errors on Sun Dec 13 00:26:12 2026";
	// older versions write the duration as "0 days 00:02:11" or "0h2m".
	scanDone = regexp.MustCompile(`^(scrub repaired|resilvered) .+ with (\d+) errors on (.+)$`)
	// "scrubbed 3 error blocks in 0 days 00:00:01 on Sun Dec 13 00:26:12 2026".
	scanErrDone = regexp.MustCompile(`^scrubbed \d+ error blocks in .+ on (.+)$`)
	scanStop    = regexp.MustCompile(`^(scrub|resilver|error scrub)(?: \(\S+\))? (?:canceled on|paused since) (.+)$`)
	scanBusy    = regexp.MustCompile(`^(scrub|resilver|error scrub)(?: \(\S+\))? in progress since (.+)$`)
	dataErrorsN = regexp.MustCompile(`^(\d+) data errors`)
)

// zpoolTime is how zpool writes a moment (ctime), in the time zone of the
// node.
const zpoolTime = "Mon Jan _2 15:04:05 2006"

// parseZpoolStatus reads the output of zpool status for one pool; loc is
// the time zone its dates are in.
func parseZpoolStatus(out string, loc *time.Location) zpoolStatus {
	var st zpoolStatus
	// The rows of the table with the devices: how far each is indented and
	// what it counted. A group of devices has a row of its own with what
	// could not be repaired at its level, so only the disks themselves
	// count: the rows without a row below them.
	type row struct {
		indent int
		errors uint64
	}
	var rows []row
	section := ""
	for _, line := range strings.Split(out, "\n") {
		// A line that opens a part has no tab in front; the lines that
		// continue a part and the rows of the devices start with one.
		if key, value, ok := strings.Cut(line, ":"); ok && !strings.HasPrefix(line, "\t") {
			section = strings.TrimSpace(key)
			value = strings.TrimSpace(value)
			switch section {
			case "scan", "scrub":
				st.addScan(value, loc)
			case "errors":
				if value == "No known data errors" {
					st.dataKnown = true
				} else if m := dataErrorsN.FindStringSubmatch(value); m != nil {
					st.dataErrors, _ = strconv.ParseUint(m[1], 10, 64)
					st.dataKnown = true
				}
			}
			continue
		}
		if section != "config" || !strings.HasPrefix(line, "\t") {
			continue
		}
		body := strings.TrimPrefix(line, "\t")
		f := strings.Fields(body)
		if len(f) >= 5 && f[0] == "NAME" && f[1] == "STATE" {
			st.devices = true
			continue
		}
		if len(f) == 0 {
			continue
		}
		r := row{indent: len(body) - len(strings.TrimLeft(body, " "))}
		if len(f) >= 5 {
			// Three counts after the name and the state; a spare or a
			// heading (logs, cache) has none.
			for _, s := range f[2:5] {
				r.errors += zpoolCount(s)
			}
		}
		rows = append(rows, r)
	}
	for i, r := range rows {
		if i+1 == len(rows) || rows[i+1].indent <= r.indent {
			st.deviceErrors += r.errors
		}
	}
	return st
}

// addScan reads one line about a scan. zpool shows the last scrub first
// and can show a resilver below it; an older zpool says "none requested"
// for a pool without a scan, where a newer one says nothing.
func (st *zpoolStatus) addScan(value string, loc *time.Location) {
	when := func(s string) time.Time {
		t, err := time.ParseInLocation(zpoolTime, strings.TrimSpace(s), loc)
		if err != nil {
			return time.Time{}
		}
		return t
	}
	var scan zpoolScan
	what := ""
	if value == "none requested" {
		return
	} else if m := scanDone.FindStringSubmatch(value); m != nil {
		what, scan = m[1], zpoolScan{state: scanFinished, at: when(m[3])}
		scan.errors, _ = strconv.ParseUint(m[2], 10, 64)
	} else if m := scanErrDone.FindStringSubmatch(value); m != nil {
		what, scan = "error scrub", zpoolScan{state: scanFinished, at: when(m[1])}
	} else if m := scanStop.FindStringSubmatch(value); m != nil {
		what, scan = m[1], zpoolScan{state: scanStopped, at: when(m[2])}
	} else if m := scanBusy.FindStringSubmatch(value); m != nil {
		what, scan = m[1], zpoolScan{state: scanRunning, at: when(m[2])}
	} else {
		if st.unknown == "" {
			st.unknown = value
		}
		return
	}
	if what == "scrub" || what == "scrub repaired" {
		st.scrub = &scan
	} else if st.other == nil || scan.at.After(st.other.at) {
		st.other = &scan
	}
}

// zpoolCount reads an error count: exact with zpool status -p, and rounded
// with a letter (1.2K, in steps of 1024) from a zpool that does not know
// -p.
func zpoolCount(s string) uint64 {
	if n, err := strconv.ParseUint(s, 10, 64); err == nil {
		return n
	}
	if len(s) < 2 {
		return 0
	}
	step := strings.IndexByte("KMGTPE", s[len(s)-1])
	f, err := strconv.ParseFloat(s[:len(s)-1], 64)
	if step < 0 || err != nil || f < 0 {
		return 0
	}
	return uint64(f * float64(uint64(1)<<(10*(step+1))))
}

// zpoolRead is the status of one pool, read once per request.
type zpoolRead struct {
	once sync.Once
	st   zpoolStatus
	err  error
}

// zpoolStatus reads what zpool status says about a pool.
func (r *itemReader) zpoolStatus(ctx context.Context, pool string) (zpoolStatus, error) {
	r.poolMu.Lock()
	if r.poolStatus == nil {
		r.poolStatus = map[string]*zpoolRead{}
	}
	read := r.poolStatus[pool]
	if read == nil {
		read = &zpoolRead{}
		r.poolStatus[pool] = read
	}
	r.poolMu.Unlock()
	read.once.Do(func() {
		// -p gives the counts as numbers. A zpool from before 0.8 does not
		// know it and says so; it gets the question without.
		out, err := r.poolExec(ctx, poolQuick, "zpool", "status", "-p", pool)
		if err != nil && strings.Contains(string(out), "invalid option") {
			out, err = r.poolExec(ctx, poolQuick, "zpool", "status", pool)
		}
		if err != nil {
			read.err = errors.New("zpool status: " + failure(out, err))
			return
		}
		read.st = parseZpoolStatus(string(out), r.now().Location())
	})
	return read.st, read.err
}

// zfsHealthItem gives one of poolHealthItems for a ZFS pool.
func (r *itemReader) zfsHealthItem(ctx context.Context, pool, what string) (string, error) {
	st, err := r.zpoolStatus(ctx, pool)
	if err != nil {
		return "", err
	}
	switch what {
	case "errors":
		if !st.dataKnown {
			return "", errors.New("zpool status zegt niet hoeveel datafouten de pool " + pool + " heeft")
		}
		return strconv.FormatUint(st.dataErrors, 10), nil
	case "device.errors":
		if !st.devices {
			return "", errors.New("zpool status toont de schijven van de pool " + pool + " niet")
		}
		return strconv.FormatUint(st.deviceErrors, 10), nil
	}
	// The scrub when zpool shows one. A line the agent cannot read may be
	// about a scrub, so nothing is said then.
	scan, scrub := st.other, false
	switch {
	case st.scrub != nil:
		scan, scrub = st.scrub, true
	case st.unknown != "":
		return "", errors.New("de agent kent deze regel van zpool status niet: " + st.unknown)
	case scan == nil && !st.devices:
		// zpool writes its scans with the table of the devices: without
		// the table, no line about a scan does not say there was none.
		return "", errors.New("zpool status toont de schijven van de pool " + pool + " niet")
	}
	if what == "scrub.errors" {
		switch {
		case scrub && scan.state == scanFinished:
			return strconv.FormatUint(scan.errors, 10), nil
		case scrub && scan.state == scanRunning:
			return "", itemNotApplicable("er loopt een scrub: de uitslag komt als hij klaar is")
		case scan == nil:
			return "", itemNotApplicable("deze pool is nog nooit gescrubd")
		}
		return "", itemNotApplicable("zpool toont alleen de laatste scan, en dat was geen afgeronde scrub: de uitslag komt met de volgende scrub")
	}
	// scrub.age
	if scrub && scan.state == scanRunning {
		return "0", nil
	}
	var since time.Time
	if scan == nil {
		// Never scanned: the pool is as old as its root dataset.
		out, err := r.poolExec(ctx, poolQuick, "zfs", "get", "-H", "-p", "-o", "value", "creation", pool)
		sec, perr := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
		if err != nil || perr != nil || sec <= 0 {
			return "", errors.New("de pool " + pool + " is nooit gescrubd en zegt niet wanneer ze gemaakt is: " + failure(out, err))
		}
		since = time.Unix(sec, 0)
	} else if since = scan.at; since.IsZero() {
		return "", errors.New("de agent kan niet lezen wanneer de laatste scan van de pool " + pool + " was")
	}
	age := r.now().Sub(since)
	if age < 0 {
		age = 0
	}
	return strconv.FormatInt(int64(age/time.Second), 10), nil
}
