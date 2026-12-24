package agent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// zpoolAnswer writes what zpool status answers for the pool tank: its
// lines about scans, the rows of its devices as zpool indents them, and its
// line about data errors. The texts are those of the zpool program.
func zpoolAnswer(scans []string, rows []string, dataErrors string) string {
	out := []string{"  pool: tank", " state: ONLINE"}
	out = append(out, scans...)
	out = append(out, "config:", "", "\tNAME        STATE     READ WRITE CKSUM")
	for _, r := range rows {
		out = append(out, "\t"+r)
	}
	return strings.Join(append(out, "", "errors: "+dataErrors, ""), "\n")
}

// A mirror of two disks without an error.
var zpoolMirror = []string{
	"tank        ONLINE       0     0     0",
	"  mirror-0  ONLINE       0     0     0",
	"    sda     ONLINE       0     0     0",
	"    sdb     ONLINE       0     0     0",
}

const (
	zpoolNoErrors  = "No known data errors"
	zpoolScrubDone = "  scan: scrub repaired 0B in 00:02:11 with 0 errors on Sun Feb  8 00:26:12 2026"
)

// What zpool status says about scans, in the words of each version of
// OpenZFS: the scrub of the whole pool decides, another scan only counts
// when zpool shows no scrub, and a line the agent does not know is kept
// apart so that nothing is guessed.
func TestParseZpoolScan(t *testing.T) {
	utc := func(month time.Month, day, hour, min, sec int) time.Time {
		return time.Date(2026, month, day, hour, min, sec, 0, time.UTC)
	}
	type scan = zpoolScan
	for name, c := range map[string]struct {
		lines   []string
		scrub   *scan
		other   *scan
		unknown string
	}{
		"a scrub that finished": {
			lines: []string{zpoolScrubDone},
			scrub: &scan{state: scanFinished, at: utc(2, 8, 0, 26, 12)},
		},
		"a scrub that left errors, as 0.8 writes how long it took": {
			lines: []string{"  scan: scrub repaired 1.50M in 0 days 01:12:45 with 3 errors on Sun Feb  8 01:36:45 2026"},
			scrub: &scan{state: scanFinished, at: utc(2, 8, 1, 36, 45), errors: 3},
		},
		"a scrub as 0.7 writes it": {
			lines: []string{"  scan: scrub repaired 0 in 0h2m with 12 errors on Sun Feb  8 00:26:12 2026"},
			scrub: &scan{state: scanFinished, at: utc(2, 8, 0, 26, 12), errors: 12},
		},
		"a scrub that runs": {
			lines: []string{
				"  scan: scrub in progress since Sun Mar  1 00:24:01 2026",
				"\t1.23T / 4.56T scanned at 1.2G/s, 600G / 4.56T issued at 300M/s",
				"\t0B repaired, 13.16% done, 03:45:12 to go",
			},
			scrub: &scan{state: scanRunning, at: utc(3, 1, 0, 24, 1)},
		},
		"a scrub that is paused": {
			lines: []string{
				"  scan: scrub paused since Sat Feb 28 08:00:00 2026",
				"\tscrub started on Sat Feb 28 00:24:01 2026",
				"\t0B repaired, 13.16% done",
			},
			scrub: &scan{state: scanStopped, at: utc(2, 28, 8, 0, 0)},
		},
		"a scrub that was canceled": {
			lines: []string{"  scan: scrub canceled on Sun Feb 15 09:30:00 2026"},
			scrub: &scan{state: scanStopped, at: utc(2, 15, 9, 30, 0)},
		},
		"a resilver that finished": {
			lines: []string{"  scan: resilvered 1.20G in 00:00:45 with 0 errors on Tue Feb 24 10:00:45 2026"},
			other: &scan{state: scanFinished, at: utc(2, 24, 10, 0, 45)},
		},
		"a resilver that runs": {
			lines: []string{
				"  scan: resilver in progress since Sun Mar  1 11:00:00 2026",
				"\t1.23T / 4.56T scanned, 600G / 4.56T issued at 300M/s",
				"\t12.0G resilvered, 13.16% done, 03:45:12 to go",
			},
			other: &scan{state: scanRunning, at: utc(3, 1, 11, 0, 0)},
		},
		"a resilver that was canceled": {
			lines: []string{"  scan: resilver canceled on Tue Feb 24 10:00:45 2026"},
			other: &scan{state: scanStopped, at: utc(2, 24, 10, 0, 45)},
		},
		// zpool shows the last scrub, and below it a sequential resilver.
		"a scrub and a sequential resilver after it": {
			lines: []string{
				zpoolScrubDone,
				"  scan: resilvered (mirror-0) 1.20G in 00:00:45 with 0 errors on Tue Feb 24 10:00:45 2026",
			},
			scrub: &scan{state: scanFinished, at: utc(2, 8, 0, 26, 12)},
			other: &scan{state: scanFinished, at: utc(2, 24, 10, 0, 45)},
		},
		"a scrub and a sequential resilver that runs": {
			lines: []string{
				"  scan: scrub repaired 0B in 00:02:11 with 2 errors on Sun Feb  8 00:26:12 2026",
				"  scan: resilver (draid2:4d:11c:1s-0) in progress since Sun Mar  1 11:00:00 2026",
				"\t1.23T / 4.56T scanned, 600G / 4.56T issued",
			},
			scrub: &scan{state: scanFinished, at: utc(2, 8, 0, 26, 12), errors: 2},
			other: &scan{state: scanRunning, at: utc(3, 1, 11, 0, 0)},
		},
		"a sequential resilver that was canceled": {
			lines: []string{"  scan: resilver (mirror-0) canceled on Tue Feb 24 10:00:45 2026"},
			other: &scan{state: scanStopped, at: utc(2, 24, 10, 0, 45)},
		},
		// A scrub of the known errors takes the place of the line of the
		// scrub before it; the last of two other scans counts.
		"a scrub of the known errors after a resilver": {
			lines: []string{
				" scrub: scrubbed 3 error blocks in 0 days 00:00:01 on Wed Feb 25 10:00:00 2026",
				"  scan: resilvered 1.20G in 00:00:45 with 0 errors on Tue Feb 24 10:00:45 2026",
			},
			other: &scan{state: scanFinished, at: utc(2, 25, 10, 0, 0)},
		},
		"a resilver after a scrub of the known errors": {
			lines: []string{
				" scrub: error scrub canceled on Mon Feb 23 10:00:00 2026",
				"  scan: resilvered 1.20G in 00:00:45 with 0 errors on Tue Feb 24 10:00:45 2026",
			},
			other: &scan{state: scanFinished, at: utc(2, 24, 10, 0, 45)},
		},
		"a scrub of the known errors that runs": {
			lines: []string{
				" scrub: error scrub in progress since Sun Mar  1 11:00:00 2026",
				"\t13.16% done, issued I/O for 3 error blocks",
			},
			other: &scan{state: scanRunning, at: utc(3, 1, 11, 0, 0)},
		},
		"a scrub of the known errors that is paused": {
			lines: []string{
				" scrub: error scrub paused since Sun Mar  1 11:00:00 2026",
				"\terror scrub started on Sun Mar  1 10:00:00 2026",
			},
			other: &scan{state: scanStopped, at: utc(3, 1, 11, 0, 0)},
		},
		// A pool that never had a scan: nothing from 2.0 on, and a line
		// that says so before.
		"no scan, as 2.x shows it": {},
		"no scan, as 0.8 shows it": {
			lines: []string{"  scan: none requested"},
		},
		"a line the agent does not know": {
			lines:   []string{"  scan: scrub verified 4 pools on Sun Feb  8 00:26:12 2026"},
			unknown: "scrub verified 4 pools on Sun Feb  8 00:26:12 2026",
		},
		"a line the agent does not know next to a resilver": {
			lines: []string{
				"  scan: scrub verified 4 pools on Sun Feb  8 00:26:12 2026",
				"  scan: resilvered 1.20G in 00:00:45 with 0 errors on Tue Feb 24 10:00:45 2026",
			},
			other:   &scan{state: scanFinished, at: utc(2, 24, 10, 0, 45)},
			unknown: "scrub verified 4 pools on Sun Feb  8 00:26:12 2026",
		},
		"a date the agent cannot read": {
			lines: []string{"  scan: scrub canceled on the day before yesterday"},
			scrub: &scan{state: scanStopped},
		},
		// The warning about a checkpoint is no scan.
		"a warning about a checkpoint": {
			lines: []string{
				zpoolScrubDone,
				"    scan warning: skipping blocks that are only referenced by the checkpoint.",
			},
			scrub: &scan{state: scanFinished, at: utc(2, 8, 0, 26, 12)},
		},
	} {
		st := parseZpoolStatus(zpoolAnswer(c.lines, zpoolMirror, zpoolNoErrors), time.UTC)
		same := func(got, want *scan) bool {
			if got == nil || want == nil {
				return got == nil && want == nil
			}
			return got.state == want.state && got.at.Equal(want.at) && got.errors == want.errors
		}
		if !same(st.scrub, c.scrub) || !same(st.other, c.other) || st.unknown != c.unknown {
			t.Errorf("%s: scrub %+v, other %+v, unknown %q", name, st.scrub, st.other, st.unknown)
		}
		// Whatever the scan says, the rest of the answer is read, and no
		// line about a scan counts as a device.
		if !st.devices || st.deviceErrors != 0 || !st.dataKnown || st.dataErrors != 0 {
			t.Errorf("%s: the rest of the answer: %+v", name, st)
		}
	}

	// zpool writes its dates in the time zone of the node.
	st := parseZpoolStatus(zpoolAnswer([]string{zpoolScrubDone}, zpoolMirror, zpoolNoErrors), time.FixedZone("CET", 3600))
	if st.scrub == nil || !st.scrub.at.Equal(utc(2, 7, 23, 26, 12)) {
		t.Errorf("a date in the time zone of the node: %+v", st.scrub)
	}
}

// The error counts of the disks, and the data errors of the pool. A group
// of disks has a row with counts of its own: only the disks count, each
// once, wherever they are in the pool.
func TestParseZpoolErrors(t *testing.T) {
	for name, c := range map[string]struct {
		rows       []string
		dataErrors string
		devices    uint64
		data       uint64
	}{
		"no errors": {rows: zpoolMirror, dataErrors: zpoolNoErrors},
		"a single disk": {
			rows: []string{
				"tank        ONLINE       0     0     0",
				"  sda       ONLINE       1     2     3",
			},
			dataErrors: zpoolNoErrors, devices: 6,
		},
		// The counts of the pool and of the mirror are not those of a
		// disk. The log, the cache and the spare are disks too.
		"disks, groups and the other kinds of device": {
			rows: []string{
				"tank        DEGRADED     0     0     5",
				"  mirror-0  DEGRADED     0     0    10",
				"    sda     ONLINE       2     0    14",
				"    sdb     FAULTED      0     7     0  too many errors",
				"logs\t",
				"  sdc       ONLINE       0     0     1",
				"cache",
				"  sdd       ONLINE       0     0     0",
				"spares",
				"  sde       AVAIL   ",
			},
			dataErrors: "3 data errors, use '-v' for a list", devices: 24, data: 3,
		},
		"a spare that took the place of a disk": {
			rows: []string{
				"tank         DEGRADED     0     0     0",
				"  mirror-0   DEGRADED     0     0     0",
				"    spare-0  DEGRADED     0     0     0",
				"      sda    FAULTED      3    12     0  too many errors",
				"      sdf    ONLINE       0     0     0",
				"    sdb      ONLINE       0     0     0",
				"spares",
				"  sdf        INUSE     currently in use",
			},
			dataErrors: zpoolNoErrors, devices: 15,
		},
		"two groups and a mirrored log": {
			rows: []string{
				"tank        ONLINE       0     0     0",
				"  raidz1-0  ONLINE       0     0     0",
				"    sda     ONLINE       0     0     1",
				"    sdb     ONLINE       0     0     0",
				"  raidz1-1  ONLINE       0     0     0",
				"    sdc     ONLINE       0     0     0",
				"    sdd     ONLINE       0    20     0",
				"logs\t",
				"  mirror-2  ONLINE       0     0     0",
				"    sde     ONLINE       0     0     0",
				"    sdf     ONLINE     300     0     0",
			},
			dataErrors: zpoolNoErrors, devices: 321,
		},
		// A name with a colon in it opens no part of the answer.
		"names with a colon": {
			rows: []string{
				"tank                               ONLINE       0     0     0",
				"  draid2:4d:11c:1s-0               ONLINE       0     0     0",
				"    pci-0000:03:00.0-scsi-0:0:1:0  ONLINE       0     0     4",
				"    pci-0000:03:00.0-scsi-0:0:2:0  ONLINE       0     5     0",
				"spares",
				"  draid2-0-0                       AVAIL   ",
			},
			dataErrors: zpoolNoErrors, devices: 9,
		},
		// Without -p a large count is rounded, in steps of 1024.
		"rounded counts": {
			rows: []string{
				"tank        ONLINE       0     0     0",
				"  raidz1-0  ONLINE       0     0     0",
				"    sda     ONLINE       0     0 1.20K",
				"    sdb     ONLINE       0    2M     0",
				"    sdc     ONLINE       0     0     3",
			},
			dataErrors: zpoolNoErrors, devices: 1228 + 2<<20 + 3,
		},
		"very many data errors": {rows: zpoolMirror, dataErrors: "18446744073709551615 data errors, use '-v' for a list", data: 1<<64 - 1},
	} {
		st := parseZpoolStatus(zpoolAnswer([]string{zpoolScrubDone}, c.rows, c.dataErrors), time.UTC)
		if !st.devices || st.deviceErrors != c.devices || !st.dataKnown || st.dataErrors != c.data {
			t.Errorf("%s: %+v", name, st)
		}
	}

	// An answer with the reason of a problem in it: its lines are no
	// devices, and the address after "see" is no part of its own.
	full := strings.Join([]string{
		"  pool: tank",
		" state: DEGRADED",
		"status: One or more devices has experienced an error resulting in data",
		"\tcorruption.  Applications may be affected.",
		"action: Restore the file in question if possible.  Otherwise restore the",
		"\tentire pool from backup.",
		"   see: https://openzfs.github.io/openzfs-docs/msg/ZFS-8000-8A",
		"  scan: scrub repaired 1.50M in 0 days 01:12:45 with 3 errors on Sun Feb  8 01:36:45 2026",
		"remove: Removal of vdev 1 copied 1.20G in 0h0m, completed on Sat Feb  7 10:00:00 2026",
		"\t144 memory used for removed device mappings",
		"config:",
		"",
		"\tNAME        STATE     READ WRITE CKSUM",
		"\ttank        DEGRADED     0     0     0",
		"\t  sda       ONLINE       0     0     9",
		"",
		"errors: 3 data errors, use '-v' for a list",
		"",
	}, "\n")
	st := parseZpoolStatus(full, time.UTC)
	if st.deviceErrors != 9 || st.dataErrors != 3 || st.scrub == nil || st.scrub.errors != 3 || st.other != nil || st.unknown != "" {
		t.Errorf("an answer with a reason: %+v (scrub %+v)", st, st.scrub)
	}

	// What the agent cannot read is said, not counted as nothing.
	for name, c := range map[string]struct {
		out             string
		devices, counts bool
	}{
		"no devices":        {out: "  pool: tank\n state: UNAVAIL\nconfig: The configuration cannot be determined.\n"},
		"another data line": {out: strings.Replace(zpoolAnswer(nil, zpoolMirror, zpoolNoErrors), zpoolNoErrors, "List of errors unavailable: permission denied", 1), devices: true},
		"something else":    {out: "internal error: out of memory\n"},
		"nothing":           {},
	} {
		if st := parseZpoolStatus(c.out, time.UTC); st.devices != c.devices || st.dataKnown {
			t.Errorf("%s: %+v", name, st)
		}
	}
}

// healthNode is a node with the ZFS pool tank and a thin pool; status is
// what zpool status -p answers for tank.
func healthNode(t *testing.T, status string) *poolNode {
	t.Helper()
	n := newPoolNode(t)
	n.out["zpool list"] = "tank\tONLINE\n"
	n.out["zfs list -H -p -d 0"] = "tank\t400\t600\n"
	n.out["lvs"] = lvsReport([9]string{"pve", "data", "twi-aotz--", "1000", "50.00", "3.00", "", "", ""})
	n.out["zpool status -p tank"] = status
	return n
}

// The four values of a pool that come from zpool status.
func TestItemPoolHealth(t *testing.T) {
	// The node reads 1 March 2026 12:00 UTC.
	const day = 24 * 3600
	sickRows := []string{
		"tank        DEGRADED     0     0     5",
		"  mirror-0  DEGRADED     0     0    10",
		"    sda     ONLINE       2     0    14",
		"    sdb     ONLINE       0     7     0",
	}
	na := "not applicable"
	for name, c := range map[string]struct {
		status string
		// want per value; na for a value that does not apply, and a text
		// that starts with "error:" for an error that holds the rest.
		errors, devices, scrubErrors, scrubAge string
	}{
		"a clean scrub three weeks ago": {
			status: zpoolAnswer([]string{zpoolScrubDone}, zpoolMirror, zpoolNoErrors),
			errors: "0", devices: "0", scrubErrors: "0", scrubAge: "1856028",
		},
		"a scrub that left errors": {
			status: zpoolAnswer([]string{"  scan: scrub repaired 1.50M in 01:12:45 with 3 errors on Sun Feb  8 01:36:45 2026"}, sickRows, "3 data errors, use '-v' for a list"),
			errors: "3", devices: "23", scrubErrors: "3", scrubAge: "1851795",
		},
		// While a scrub runs the pool is being scrubbed: age 0, and the
		// result of the scrub before it is gone.
		"a scrub that runs": {
			status: zpoolAnswer([]string{"  scan: scrub in progress since Sun Mar  1 00:24:01 2026", "\t0B repaired, 13.16% done, 03:45:12 to go"}, zpoolMirror, zpoolNoErrors),
			errors: "0", devices: "0", scrubErrors: na, scrubAge: "0",
		},
		"a scrub that was canceled two weeks ago": {
			status: zpoolAnswer([]string{"  scan: scrub canceled on Sun Feb 15 12:00:00 2026"}, zpoolMirror, zpoolNoErrors),
			errors: "0", devices: "0", scrubErrors: na, scrubAge: "1209600",
		},
		"a scrub that is paused since yesterday": {
			status: zpoolAnswer([]string{"  scan: scrub paused since Sat Feb 28 12:00:00 2026", "\tscrub started on Sat Feb 28 00:24:01 2026"}, zpoolMirror, zpoolNoErrors),
			errors: "0", devices: "0", scrubErrors: na, scrubAge: "86400",
		},
		// zpool shows the resilver and no longer the scrub before it.
		"a resilver five days ago": {
			status: zpoolAnswer([]string{"  scan: resilvered 1.20G in 00:00:45 with 0 errors on Tue Feb 24 12:00:00 2026"}, zpoolMirror, zpoolNoErrors),
			errors: "0", devices: "0", scrubErrors: na, scrubAge: "432000",
		},
		"a resilver that runs since an hour": {
			status: zpoolAnswer([]string{"  scan: resilver in progress since Sun Mar  1 11:00:00 2026"}, zpoolMirror, zpoolNoErrors),
			errors: "0", devices: "0", scrubErrors: na, scrubAge: "3600",
		},
		// A sequential resilver stands below the scrub and hides nothing.
		"a scrub and a sequential resilver after it": {
			status: zpoolAnswer([]string{
				"  scan: scrub repaired 0B in 00:02:11 with 4 errors on Sun Feb  8 00:26:12 2026",
				"  scan: resilvered (mirror-0) 1.20G in 00:00:45 with 0 errors on Tue Feb 24 12:00:00 2026",
			}, zpoolMirror, zpoolNoErrors),
			errors: "0", devices: "0", scrubErrors: "4", scrubAge: "1856028",
		},
		"a scrub of the known errors four days ago": {
			status: zpoolAnswer([]string{" scrub: scrubbed 3 error blocks in 0 days 00:00:01 on Wed Feb 25 12:00:00 2026"}, zpoolMirror, zpoolNoErrors),
			errors: "0", devices: "0", scrubErrors: na, scrubAge: "345600",
		},
		// Never scanned: as old as the pool, made on 1 February.
		"a pool that never had a scan": {
			status: zpoolAnswer(nil, zpoolMirror, zpoolNoErrors),
			errors: "0", devices: "0", scrubErrors: na, scrubAge: "2462400",
		},
		"a pool that never had a scan, as 0.8 says it": {
			status: zpoolAnswer([]string{"  scan: none requested"}, zpoolMirror, zpoolNoErrors),
			errors: "0", devices: "0", scrubErrors: na, scrubAge: "2462400",
		},
		// The clock of the node is behind the date zpool gives.
		"a scrub that ends tomorrow": {
			status: zpoolAnswer([]string{"  scan: scrub repaired 0B in 00:02:11 with 0 errors on Mon Mar  2 00:26:12 2026"}, zpoolMirror, zpoolNoErrors),
			errors: "0", devices: "0", scrubErrors: "0", scrubAge: "0",
		},
		// Nothing is guessed about a line the agent does not know: it may
		// be about a scrub. The errors of the pool do not depend on it.
		"a line about a scan the agent does not know": {
			status: zpoolAnswer([]string{"  scan: scrub verified 4 pools on Sun Feb  8 00:26:12 2026"}, sickRows, zpoolNoErrors),
			errors: "0", devices: "23", scrubErrors: "error: scrub verified 4 pools", scrubAge: "error: scrub verified 4 pools",
		},
		"an unknown line next to a resilver": {
			status: zpoolAnswer([]string{
				"  scan: scrub verified 4 pools on Sun Feb  8 00:26:12 2026",
				"  scan: resilvered 1.20G in 00:00:45 with 0 errors on Tue Feb 24 12:00:00 2026",
			}, zpoolMirror, zpoolNoErrors),
			errors: "0", devices: "0", scrubErrors: "error: scrub verified 4 pools", scrubAge: "error: scrub verified 4 pools",
		},
		"a date the agent cannot read": {
			status: zpoolAnswer([]string{"  scan: scrub canceled on the day before yesterday"}, zpoolMirror, zpoolNoErrors),
			errors: "0", devices: "0", scrubErrors: na, scrubAge: "error: tank",
		},
		// zpool writes its scans with the table of the devices: without
		// the table, no line about a scan does not say there was none.
		"no table of devices": {
			status: "  pool: tank\n state: UNAVAIL\nconfig: The configuration cannot be determined.\n",
			errors: "error: tank", devices: "error: tank", scrubErrors: "error: tank", scrubAge: "error: tank",
		},
		"no table of devices and a scan": {
			status: "  pool: tank\n state: UNAVAIL\n" + zpoolScrubDone + "\nconfig: The configuration cannot be determined.\n",
			errors: "error: tank", devices: "error: tank", scrubErrors: "0", scrubAge: "1856028",
		},
		// An answer that is not the one of zpool status says nothing: not
		// even that the pool never had a scan.
		"an answer the agent does not know": {
			status: "everything is fine\n",
			errors: "error: tank", devices: "error: tank", scrubErrors: "error: tank", scrubAge: "error: tank",
		},
	} {
		n := healthNode(t, c.status)
		n.out["zfs get -H -p -o value creation tank"] = "1769904000\n"
		r := n.reader()
		for what, want := range map[string]string{"errors": c.errors, "device.errors": c.devices, "scrub.errors": c.scrubErrors, "scrub.age": c.scrubAge} {
			v := readItem(r, "cf.pool.zfs[tank,"+what+"]")
			switch {
			case want == na:
				if !v.NotApplicable || v.Error == "" {
					t.Errorf("%s: %s = %+v, want it not to apply", name, what, v)
				}
			case strings.HasPrefix(want, "error: "):
				if v.NotApplicable || !strings.Contains(v.Error, strings.TrimPrefix(want, "error: ")) {
					t.Errorf("%s: %s = %+v, want an error with %q", name, what, v, want)
				}
			default:
				if v.Value != want || v.Error != "" {
					t.Errorf("%s: %s = %q (%s), want %q", name, what, v.Value, v.Error, want)
				}
			}
		}
		// One request asks zpool status once, whatever it reads, and the
		// age of the pool only where there is no scan.
		status, creation := 0, 0
		for _, call := range n.calls {
			if strings.HasPrefix(call, "zpool status") {
				status++
			}
			if strings.HasPrefix(call, "zfs get") {
				creation++
			}
		}
		wantCreation := 0
		if c.scrubAge == "2462400" {
			wantCreation = 1
		}
		if status != 1 || creation != wantCreation {
			t.Errorf("%s: zpool status ran %d times and zfs get %d times: %v", name, status, creation, n.calls)
		}
	}

	// A thin pool has none of this.
	n := healthNode(t, zpoolAnswer(nil, zpoolMirror, zpoolNoErrors))
	r := n.reader()
	for _, what := range poolHealthItems {
		if v := readItem(r, "cf.pool.zfs[pve/data,"+what+"]"); !v.NotApplicable {
			t.Errorf("%s of a thin pool: %+v, want it not to apply", what, v)
		}
	}
	for _, call := range n.calls {
		if strings.HasPrefix(call, "zpool status") {
			t.Errorf("a thin pool asked %q", call)
		}
	}
}

// A zpool from before 0.8 does not know -p: it is asked again without, and
// its rounded counts are read.
func TestItemPoolHealthOldZpool(t *testing.T) {
	n := healthNode(t, "invalid option 'p'\nusage:\n\tstatus [-c [script1,script2,...]] [-gLPvxD][-T d|u] [pool] ... \n\t    [interval [count]]\n")
	n.err["zpool status -p tank"] = errors.New("exit status 2")
	n.out["zpool status tank"] = zpoolAnswer([]string{"  scan: scrub repaired 0 in 0h2m with 0 errors on Sun Feb  8 00:26:12 2026"}, []string{
		"tank        ONLINE       0     0     0",
		"  sda       ONLINE       0     0 1.20K",
	}, zpoolNoErrors)
	r := n.reader()
	for what, want := range map[string]string{"errors": "0", "device.errors": "1228", "scrub.errors": "0", "scrub.age": "1856028"} {
		if v := readItem(r, "cf.pool.zfs[tank,"+what+"]"); v.Value != want || v.Error != "" {
			t.Errorf("%s = %q (%s), want %q", what, v.Value, v.Error, want)
		}
	}
	var asked []string
	for _, call := range n.calls {
		if strings.HasPrefix(call, "zpool status") {
			asked = append(asked, call)
		}
	}
	if len(asked) != 2 || asked[0] != "zpool status -p tank" || asked[1] != "zpool status tank" {
		t.Errorf("an old zpool was asked %v", asked)
	}
}

// A zpool status that fails is an error with what it said, for every value
// and without a second try; so is a pool that cannot say how old it is.
func TestItemPoolHealthFailure(t *testing.T) {
	n := healthNode(t, "cannot open 'tank': pool I/O is currently suspended\n")
	n.err["zpool status -p tank"] = errors.New("exit status 1")
	r := n.reader()
	for _, what := range poolHealthItems {
		if v := readItem(r, "cf.pool.zfs[tank,"+what+"]"); v.NotApplicable || !strings.Contains(v.Error, "currently suspended") {
			t.Errorf("%s with a failing zpool status: %+v", what, v)
		}
	}
	asked := 0
	for _, call := range n.calls {
		if strings.HasPrefix(call, "zpool status") {
			asked++
		}
	}
	if asked != 1 {
		t.Errorf("a failing zpool status ran %d times: %v", asked, n.calls)
	}

	for name, answer := range map[string]struct {
		out string
		err error
	}{
		"fails":          {"cannot open 'tank': dataset does not exist\n", errors.New("exit status 1")},
		"fails halfway":  {"1769904000\n", errors.New("signal: killed")},
		"no number":      {"-\n", nil},
		"before the era": {"0\n", nil},
	} {
		n = healthNode(t, zpoolAnswer(nil, zpoolMirror, zpoolNoErrors))
		n.out["zfs get -H -p -o value creation tank"] = answer.out
		if answer.err != nil {
			n.err["zfs get -H -p -o value creation tank"] = answer.err
		}
		if v := readItem(n.reader(), "cf.pool.zfs[tank,scrub.age]"); v.NotApplicable || !strings.Contains(v.Error, "nooit gescrubd") || v.Value != "" {
			t.Errorf("a pool without a scan whose age %s: %+v", name, v)
		}
	}
}

// The key asks for a ZFS pool of this node and one of its four values. A
// key that asks something else runs nothing, and the key of the pools
// itself does not know these values.
func TestItemPoolZFSKey(t *testing.T) {
	n := healthNode(t, zpoolAnswer(nil, zpoolMirror, zpoolNoErrors))
	// A key that is not complete gets the way to write it.
	for _, key := range []string{"cf.pool.zfs", "cf.pool.zfs[tank]", "cf.pool.zfs[tank,pused]", "cf.pool.zfs[,errors]"} {
		if v := readItem(n.reader(), key); !strings.Contains(v.Error, "cf.pool.zfs[rpool,scrub.age]") || v.NotApplicable || v.Value != "" {
			t.Errorf("%s: %+v, want how to write the key", key, v)
		}
	}
	for _, key := range []string{"cf.pool.zfs[nope,errors]", "cf.pool.zfs[-p,errors]", "cf.pool[tank,errors]", "cf.pool[tank,scrub.age]"} {
		if v := readItem(n.reader(), key); v.Error == "" || v.NotApplicable || v.Value != "" {
			t.Errorf("%s: %+v, want an error", key, v)
		}
	}
	for _, call := range n.calls {
		if strings.HasPrefix(call, "zpool status") || strings.HasPrefix(call, "zfs get") {
			t.Errorf("a key that asks nothing of a pool ran %q", call)
		}
	}

	// In a container the pools are those of the host.
	n = newPoolNode(t)
	if err := os.MkdirAll(filepath.Join(n.root, "run/systemd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(n.root, "run/systemd/container"), []byte("lxc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := readItem(n.reader(), "cf.pool.zfs[rpool,errors]"); !v.NotApplicable {
		t.Errorf("a pool in a container: %+v, want it not to apply", v)
	}
	if len(n.calls) != 0 {
		t.Errorf("a container ran %v", n.calls)
	}
}
