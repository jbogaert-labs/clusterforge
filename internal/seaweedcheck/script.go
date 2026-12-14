package seaweedcheck

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// forbidden zijn de vlaggen van volume.fsck (en andere weed-commando's) die
// iets wissen. Ze komen nooit in een script van deze plugin (opdracht Jonas
// 8/12: nooit automatisch purge of reallyDelete); FsckScript weigert ze.
var forbidden = regexp.MustCompile(`(?i)reallyDelete|forcePurg|applyPurg|purge|fs\.rm|volume\.delete|collection\.delete|fix\.replication|-doDelete`)

// FsckTempDir is de map op de node voor de .idx-kopieën van volume.fsck.
const FsckTempDir = "/var/tmp/cf-seaweed-fsck"

// FsckCommand is het enige wat de plugin in weed shell typt: alleen
// zoeken, met het slot van weed shell (volume.fsck vraagt erom), en niets
// wissen.
func FsckCommand(tempDir string) string {
	return "volume.fsck -v -findMissingChunksInFiler -tempPath=" + tempDir
}

func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// FsckScript draait volume.fsck read-only op een node: met de weed van de
// node (/usr/local/bin/weed, of weed in het PATH), anders in de container
// van de master. De uitvoer gaat eerst naar een bestand (sh kent geen
// pipefail) en daarna gefilterd terug: de regels "checking directory" (één
// per map) laat het weg. De laatste regel is "CFFSCK rc=<code>".
func FsckScript(master, container string, timeoutSec int) (string, error) {
	cmdHost := FsckCommand(FsckTempDir)
	cmdCtr := FsckCommand("/tmp")
	for _, c := range []string{cmdHost, cmdCtr, master, container} {
		if forbidden.MatchString(c) {
			return "", fmt.Errorf("weigert: %q wist data", c)
		}
	}
	if timeoutSec <= 0 {
		timeoutSec = 4 * 3600
	}
	s := `set -u
M=` + shq(master) + `
CID=` + shq(container) + `
D=` + FsckTempDir + `
mkdir -p "$D" && chmod 700 "$D"
OUT="$D/uitvoer.txt"
laag() { if command -v ionice >/dev/null 2>&1; then nice -n 19 ionice -c3 "$@"; else nice -n 19 "$@"; fi; }
W=
if [ -x /usr/local/bin/weed ]; then W=/usr/local/bin/weed; elif command -v weed >/dev/null 2>&1; then W=$(command -v weed); fi
if [ -n "$W" ]; then
  printf '%s\n' lock ` + shq(cmdHost) + ` unlock | laag timeout ` + strconv.Itoa(timeoutSec) + ` "$W" shell -master="$M" >"$OUT" 2>&1
  rc=$?
elif [ -n "$CID" ] && command -v docker >/dev/null 2>&1; then
  printf '%s\n' lock ` + shq(cmdCtr) + ` unlock | laag timeout ` + strconv.Itoa(timeoutSec) + ` docker exec -i "$CID" weed shell -master="$M" >"$OUT" 2>&1
  rc=$?
else
  echo "geen weed op deze node en geen container van de master"
  echo "CFFSCK rc=3"
  exit 0
fi
grep -v -e '^checking directory ' -e '^dn .* collected ' -e '^working directory' "$OUT" | head -n 50000
rm -f "$OUT"
rm -rf "$D"/sw_fsck* 2>/dev/null
echo "CFFSCK rc=$rc"
`
	return s, nil
}

// File is een bestand in de filer met chunks die in de volumes ontbreken.
type File struct {
	Path string `json:"path"`
	// Volumes waarin de ontbrekende chunks hoorden te staan.
	Volumes []int `json:"volumes"`
	// Nodes (volume servers) waar ze ontbreken.
	Nodes []string `json:"nodes"`
	// AllCopies: ontbreekt op elke kopie van het volume, dus echt weg
	// (dataverlies). Anders mist alleen een deel van de kopieën het.
	AllCopies bool `json:"all_copies"`
	// VolumeGone: het volume zelf bestaat niet meer.
	VolumeGone bool `json:"volume_gone,omitempty"`
}

// Result is wat volume.fsck zei.
type Result struct {
	Files []File
	// Checked is het aantal (volume server, volume)-paren dat nagekeken is.
	Checked int
	RC      int
	// Errors zijn foutregels van weed shell.
	Errors []string
	// Notes zijn regels die geen fout zijn maar wel tellen (cutoff).
	Notes []string
}

// Lost en Partial tellen de bestanden.
func (r Result) Lost() int {
	n := 0
	for _, f := range r.Files {
		if f.AllCopies {
			n++
		}
	}
	return n
}

func (r Result) Partial() int { return len(r.Files) - r.Lost() }

var (
	reFind     = regexp.MustCompile(`^find missing file chunks in dataNodeId (\S+) volume (\d+)`)
	reVolGone  = regexp.MustCompile(`^(\d+),[0-9a-fA-F]+ (/.*) volume not found$`)
	reRC       = regexp.MustCompile(`^CFFSCK rc=(\d+)`)
	reErr      = regexp.MustCompile(`(?i)^(error|got error|failed|fsck|need to run|rpc error|connect|dial|context deadline)|(?i)\b(error|failed|refused|timeout|no such)\b`)
	reNote     = regexp.MustCompile(`chunks written in the last .* were not checked|WARNING`)
	reNoiseErr = regexp.MustCompile(`^(lock|unlock|> )|acquired|released|^find missing|^collecting|^dn `)
)

// ParseFsck leest de uitvoer van FsckScript.
func ParseFsck(lines []string) Result {
	r := Result{RC: -1}
	type key struct {
		path string
		vol  int
	}
	reporters := map[key]map[string]bool{}
	replicas := map[int]map[string]bool{}
	gone := map[string]map[int]bool{}
	var order []string
	seen := map[string]bool{}
	curNode, curVol := "", -1
	for _, raw := range lines {
		l := strings.TrimRight(raw, "\r")
		// Oude versies van weed shell zetten soms een prompt voor de uitvoer.
		t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), ">"))
		if t == "" {
			continue
		}
		if m := reRC.FindStringSubmatch(t); m != nil {
			r.RC, _ = strconv.Atoi(m[1])
			continue
		}
		if m := reFind.FindStringSubmatch(t); m != nil {
			curNode = m[1]
			curVol, _ = strconv.Atoi(m[2])
			if replicas[curVol] == nil {
				replicas[curVol] = map[string]bool{}
			}
			replicas[curVol][curNode] = true
			r.Checked++
			continue
		}
		if m := reVolGone.FindStringSubmatch(t); m != nil {
			v, _ := strconv.Atoi(m[1])
			if gone[m[2]] == nil {
				gone[m[2]] = map[int]bool{}
			}
			gone[m[2]][v] = true
			if !seen[m[2]] {
				seen[m[2]] = true
				order = append(order, m[2])
			}
			continue
		}
		if strings.HasPrefix(t, "/") && curVol >= 0 {
			k := key{t, curVol}
			if reporters[k] == nil {
				reporters[k] = map[string]bool{}
			}
			reporters[k][curNode] = true
			if !seen[t] {
				seen[t] = true
				order = append(order, t)
			}
			continue
		}
		if reNote.MatchString(t) {
			r.Notes = append(r.Notes, t)
			continue
		}
		if !strings.HasPrefix(t, "/") && !reNoiseErr.MatchString(t) && reErr.MatchString(t) {
			r.Errors = append(r.Errors, t)
		}
	}
	for _, p := range order {
		f := File{Path: p, AllCopies: true}
		nodes := map[string]bool{}
		vols := map[int]bool{}
		for k, rep := range reporters {
			if k.path != p {
				continue
			}
			vols[k.vol] = true
			for n := range rep {
				nodes[n] = true
			}
			// Op alle kopieën weg als elke volume server met dit volume het
			// mist.
			if len(rep) < len(replicas[k.vol]) {
				f.AllCopies = false
			}
		}
		for v := range gone[p] {
			vols[v] = true
			f.VolumeGone = true
		}
		for v := range vols {
			f.Volumes = append(f.Volumes, v)
		}
		for n := range nodes {
			f.Nodes = append(f.Nodes, n)
		}
		sort.Ints(f.Volumes)
		sort.Strings(f.Nodes)
		r.Files = append(r.Files, f)
	}
	// Eerst wat echt weg is.
	sort.SliceStable(r.Files, func(i, j int) bool {
		if r.Files[i].AllCopies != r.Files[j].AllCopies {
			return r.Files[i].AllCopies
		}
		return r.Files[i].Path < r.Files[j].Path
	})
	return r
}

// Failed zegt of de run niet betrouwbaar is: weed gaf een foutcode of een
// foutregel, of keek geen enkel volume na terwijl er geen bestanden gemeld
// zijn.
func (r Result) Failed() string {
	if r.RC < 0 {
		return "geen einde van de controle gezien (afgebroken?)"
	}
	if r.RC == 124 {
		return "volume.fsck duurde te lang en is gestopt"
	}
	if r.RC != 0 {
		msg := fmt.Sprintf("weed shell stopte met code %d", r.RC)
		if len(r.Errors) > 0 {
			msg += ": " + r.Errors[len(r.Errors)-1]
		}
		return msg
	}
	if len(r.Errors) > 0 {
		return r.Errors[len(r.Errors)-1]
	}
	if r.Checked == 0 && len(r.Files) == 0 {
		return "volume.fsck keek geen enkel volume na (geen master of geen volumes bereikt)"
	}
	return ""
}

// --- weed mount ---------------------------------------------------------------

// MountScript leest het journal van de unit van weed mount: hoeveel regels
// de laatste windowMin minuten over een chunk gaan die niet gevonden werd
// (404), welke file ids het vaakst, en de herstarts van de unit.
func MountScript(unit string, windowMin int) string {
	return `set -u
U=` + shq(unit) + `
j=$(journalctl -u "$U" --since=-` + strconv.Itoa(windowMin) + `min -o cat --no-pager 2>/dev/null | grep -E '[0-9]+,[0-9a-fA-F]{8,}' | grep -Ei '404|not ?found')
printf 'CFSW lines %s\n' "$(printf '%s\n' "$j" | grep -c .)"
printf 'CFSW fids %s\n' "$(printf '%s\n' "$j" | grep -oE '[0-9]+,[0-9a-fA-F]{8,}' | sort -u | grep -c .)"
printf '%s\n' "$j" | grep -oE '[0-9]+,[0-9a-fA-F]{8,}' | sort | uniq -c | sort -rn | head -n 5 | awk '{ print "CFSW fid", $1, $2 }'
printf '%s\n' "$j" | grep . | tail -n 2 | cut -c1-300 | sed 's/^/CFSW sample /'
systemctl show -p NRestarts -p Result -p ExecMainStartTimestamp -p ActiveState "$U" 2>/dev/null | sed 's/^/CFSW show /'
`
}

// FidCount is een file id met hoe vaak hij in het journal stond.
type FidCount struct {
	Fid   string `json:"fid"`
	Count int    `json:"count"`
}

// MountMeasure is één meting van een weed mount.
type MountMeasure struct {
	Lines    int        `json:"lines"`
	Fids     int        `json:"fids"`
	Top      []FidCount `json:"top"`
	Samples  []string   `json:"samples"`
	Restarts int        `json:"restarts"`
	Result   string     `json:"result"`
	Started  string     `json:"started"`
	Active   string     `json:"active"`
}

// ParseMount leest de uitvoer van MountScript.
func ParseMount(lines []string) (MountMeasure, bool) {
	m := MountMeasure{Restarts: -1, Top: []FidCount{}, Samples: []string{}}
	ok := false
	for _, l := range lines {
		rest, found := strings.CutPrefix(strings.TrimSpace(l), "CFSW ")
		if !found {
			continue
		}
		kind, val, _ := strings.Cut(rest, " ")
		switch kind {
		case "lines":
			m.Lines, _ = strconv.Atoi(strings.TrimSpace(val))
			ok = true
		case "fids":
			m.Fids, _ = strconv.Atoi(strings.TrimSpace(val))
		case "fid":
			c, fid, _ := strings.Cut(val, " ")
			n, _ := strconv.Atoi(c)
			m.Top = append(m.Top, FidCount{Fid: strings.TrimSpace(fid), Count: n})
		case "sample":
			m.Samples = append(m.Samples, val)
		case "show":
			k, v, _ := strings.Cut(val, "=")
			switch k {
			case "NRestarts":
				if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					m.Restarts = n
				}
			case "Result":
				m.Result = v
			case "ExecMainStartTimestamp":
				m.Started = v
			case "ActiveState":
				m.Active = v
			}
		}
	}
	return m, ok
}

// Unclean zegt of een Result van systemd een harde stop is (OOM, kill,
// crash) en geen gewone herstart.
func Unclean(result string) bool {
	return slices.Contains([]string{"oom-kill", "signal", "core-dump", "exit-code", "watchdog", "timeout"}, result)
}
