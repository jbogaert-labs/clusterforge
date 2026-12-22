package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Blocking by the real visitor address behind a CDN. Behind a CDN every
// connection to Nginx Proxy Manager comes from an address of the CDN, so
// the firewall bouncer cannot block a visitor. NPM knows the real address
// (real_ip), so the bans of CrowdSec go to a geo file that NPM reads:
//
//	http_top.conf: geo $cf_blocked { default 0; include /data/nginx/custom/cf-blocked*.geo; }
//	proxy host:    if ($cf_blocked) { return 403; }
//
// The include is a glob: without the file nginx starts and blocks nothing.
// The file is checked line by line, never holds an address the server
// marked as never-block nor a range wider than /16 or /32, and nginx -t
// runs before every reload; when that fails the previous file comes back.

const (
	edgeBegin = "# >>> ClusterForge edge-block (managed by ClusterForge; do not edit)"
	edgeEnd   = "# <<< ClusterForge edge-block"
	// edgeGeo is the block file, in the custom directory of NPM.
	edgeGeo = "cf-blocked.geo"
	// edgeState remembers what the file holds and when it was written.
	edgeState = "/var/lib/clusterforge/edge-block.json"
	// edgeMaxEntries bounds the file; a larger set is refused.
	edgeMaxEntries = 500000
)

// edgeHTTPBlock is the block in http_top.conf. Inside the container the
// data directory of NPM is /data.
const edgeHTTPBlock = edgeBegin + `
geo $cf_blocked {
    default 0;
    include /data/nginx/custom/cf-blocked*.geo;
}
` + edgeEnd + "\n"

// edgeLine is the only form a line of the geo file may have.
var edgeLine = regexp.MustCompile(`^[0-9a-f.:]+(/[0-9]{1,3})? 1;$`)

type edgeStateFile struct {
	Own       string    `json:"own"`
	Lists     string    `json:"lists"`
	OwnAt     time.Time `json:"own_at"`
	ListsAt   time.Time `json:"lists_at"`
	WrittenAt time.Time `json:"written_at"`
	Count     int       `json:"count"`
}

// edgeNPM gives the running NPM container and its data directory.
func (a *Agent) edgeNPM(ctx context.Context) (container, dataDir string, err error) {
	if a.EdgeNPM != nil {
		return a.EdgeNPM(ctx)
	}
	n, err := a.findNPM(ctx)
	if err != nil {
		return "", "", err
	}
	return n.container, n.dataDir, nil
}

func (a *Agent) crowdSecEdge(ctx context.Context, e protocol.CrowdSecEdge) protocol.CrowdSecEdgeResult {
	if err := e.Validate(); err != nil {
		return protocol.CrowdSecEdgeResult{State: "error", Detail: err.Error()}
	}
	ctr, data, err := a.edgeNPM(ctx)
	if err != nil || ctr == "" {
		// A standby node: its NPM does not run, the sync brings the files.
		return protocol.CrowdSecEdgeResult{State: "skip", Detail: "Nginx Proxy Manager does not run on this node"}
	}
	dir := filepath.Join(data, "nginx", "custom")
	res := protocol.CrowdSecEdgeResult{State: "ok"}
	ready, reloaded, err := a.edgeHTTP(ctx, ctr, dir)
	res.Ready, res.Reloaded = ready, reloaded
	if err != nil {
		res.State, res.Detail = "error", err.Error()
		return res
	}
	now := a.now()
	st := a.edgeLoadState()
	var own, lists []string
	if !e.Off {
		out, err := a.stdout(ctx, "cscli", "decisions", "list", "-a", "-o", "json", "--limit", "0")
		if err != nil {
			// Without the active bans nothing changes: the previous file stays.
			res.State, res.Detail = "error", "reading the bans: "+err.Error()
			return res
		}
		var dropped int
		own, lists, dropped, err = edgeValues(out, e.Never)
		if err != nil {
			res.State, res.Detail = "error", err.Error()
			return res
		}
		res.Dropped = dropped
	}
	res.Own, res.Lists = len(own), len(lists)
	ownHash, listsHash := edgeHash(own), edgeHash(lists)
	geo := filepath.Join(dir, edgeGeo)
	_, statErr := os.Stat(geo)
	exists := statErr == nil
	ownChanged := ownHash != st.Own
	listsChanged := listsHash != st.Lists
	if e.Off {
		if !exists {
			return res
		}
		ownChanged, listsChanged = true, true
	}
	if exists && !ownChanged && !listsChanged {
		res.WrittenAt = st.WrittenAt
		return res
	}
	if !e.Off && exists {
		ownDue := ownChanged && now.Sub(st.WrittenAt) >= time.Duration(e.OwnEvery)*time.Second
		listsDue := listsChanged && now.Sub(st.ListsAt) >= time.Duration(e.ListsEvery)*time.Second
		if !ownDue && !listsDue {
			res.State, res.WrittenAt = "waiting", st.WrittenAt
			res.Detail = "a change waits for its interval"
			return res
		}
		if !listsDue {
			// Only the own detections are due: keep the lists as they were
			// by taking them from the current file.
			if old, err := edgeReadLists(geo); err == nil {
				lists, listsHash = old, st.Lists
			}
		}
	}
	all := slices.Concat(own, lists)
	slices.Sort(all)
	all = slices.Compact(all)
	if len(all) > edgeMaxEntries {
		res.State, res.Detail = "error", fmt.Sprintf("%d entries is more than %d; the previous file stays", len(all), edgeMaxEntries)
		return res
	}
	body := edgeFile(own, lists)
	if e.Off {
		body = ""
	}
	if err := a.edgeWrite(ctx, ctr, geo, body); err != nil {
		res.State, res.Detail = "error", err.Error()
		return res
	}
	res.Reloaded = true
	st.WrittenAt, st.Count = now, len(all)
	if ownHash != st.Own || e.Off {
		st.Own, st.OwnAt = ownHash, now
	}
	if listsHash != st.Lists || e.Off {
		st.Lists, st.ListsAt = listsHash, now
	}
	if e.Off {
		st.Own, st.Lists = "off", "off"
	}
	a.edgeSaveState(st)
	res.WrittenAt = now
	return res
}

// edgeHTTP puts the block that defines $cf_blocked in http_top.conf. The
// rest of the file stays. ready is true when the block is there and
// nginx accepts the configuration.
func (a *Agent) edgeHTTP(ctx context.Context, ctr, dir string) (ready, reloaded bool, err error) {
	f := filepath.Join(dir, "http_top.conf")
	old, rerr := os.ReadFile(f)
	if rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
		return false, false, rerr
	}
	want := withoutEdgeBlock(string(old))
	if want != "" && !strings.HasSuffix(want, "\n") {
		want += "\n"
	}
	want += edgeHTTPBlock
	if string(old) == want {
		return true, false, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, false, err
	}
	if err := writeFileAtomic(f, []byte(want), 0o644); err != nil {
		return false, false, err
	}
	if out, err := a.exec(ctx, "docker", "exec", ctr, "nginx", "-t"); err != nil {
		if rerr == nil {
			_ = writeFileAtomic(f, old, 0o644)
		} else {
			_ = os.Remove(f)
		}
		return false, false, fmt.Errorf("nginx -t fails with the block for $cf_blocked; the previous http_top.conf is back: %s", lastLine(string(out)))
	}
	if out, err := a.exec(ctx, "docker", "exec", ctr, "nginx", "-s", "reload"); err != nil {
		return true, false, fmt.Errorf("nginx reload: %s", lastLine(string(out)))
	}
	return true, true, nil
}

func withoutEdgeBlock(s string) string {
	i := strings.Index(s, edgeBegin)
	if i < 0 {
		return s
	}
	j := strings.Index(s[i:], edgeEnd)
	if j < 0 {
		return s[:i]
	}
	rest := strings.TrimPrefix(s[i+j+len(edgeEnd):], "\n")
	return s[:i] + rest
}

// edgeWrite replaces the geo file, checks it with nginx -t and reloads.
// An empty body removes the file: the glob include then matches nothing.
func (a *Agent) edgeWrite(ctx context.Context, ctr, geo, body string) error {
	for _, l := range strings.Split(body, "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if !edgeLine.MatchString(l) {
			return fmt.Errorf("invalid line %q; the previous file stays", l)
		}
	}
	old, rerr := os.ReadFile(geo)
	if body == "" {
		if rerr != nil {
			return nil
		}
		if err := os.Remove(geo); err != nil {
			return err
		}
	} else if err := writeFileAtomic(geo, []byte(body), 0o644); err != nil {
		return err
	}
	restore := func() {
		if rerr == nil {
			_ = writeFileAtomic(geo, old, 0o644)
		} else {
			_ = os.Remove(geo)
		}
	}
	if out, err := a.exec(ctx, "docker", "exec", ctr, "nginx", "-t"); err != nil {
		restore()
		return fmt.Errorf("nginx -t fails with the new block file; the previous one is back: %s", lastLine(string(out)))
	}
	if out, err := a.exec(ctx, "docker", "exec", ctr, "nginx", "-s", "reload"); err != nil {
		return fmt.Errorf("nginx reload: %s", lastLine(string(out)))
	}
	return nil
}

// edgeValues reads the output of cscli decisions list and gives the bans
// from own detections (crowdsec, cscli) and from blocklists (CAPI, lists,
// imports), without what may never be blocked.
func edgeValues(out []byte, never []string) (own, lists []string, dropped int, err error) {
	var raw []cscliAlert
	if len(strings.TrimSpace(string(out))) > 0 && strings.TrimSpace(string(out)) != "null" {
		if err := json.Unmarshal(out, &raw); err != nil {
			return nil, nil, 0, fmt.Errorf("reading the bans: %w", err)
		}
	}
	var guard []netip.Prefix
	for _, n := range never {
		if p, err := netip.ParsePrefix(n); err == nil {
			guard = append(guard, p.Masked())
		} else if a, err := netip.ParseAddr(n); err == nil {
			guard = append(guard, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	ownSet, listSet := map[string]bool{}, map[string]bool{}
	for _, r := range raw {
		if r.Simulated {
			continue
		}
		for _, d := range r.Decisions {
			if !strings.EqualFold(d.Type, "ban") || !localScope(d.Scope) {
				continue
			}
			norm, ok := edgeAllowed(d.Value, guard)
			if !ok {
				dropped++
				continue
			}
			if isListOrigin(d.Origin) || strings.EqualFold(d.Origin, "cscli-import") || strings.HasPrefix(d.Scenario, protocol.CrowdSecListPrefix) {
				listSet[norm] = true
			} else {
				ownSet[norm] = true
			}
		}
	}
	for v := range ownSet {
		own = append(own, v)
		delete(listSet, v)
	}
	for v := range listSet {
		lists = append(lists, v)
	}
	slices.Sort(own)
	slices.Sort(lists)
	return own, lists, dropped, nil
}

// edgeAllowed normalises a value and says whether it may be blocked.
func edgeAllowed(v string, guard []netip.Prefix) (string, bool) {
	_, norm, err := protocol.ListValue(v)
	if err != nil {
		return "", false
	}
	var p netip.Prefix
	if a, err := netip.ParseAddr(norm); err == nil {
		p = netip.PrefixFrom(a, a.BitLen())
	} else {
		p = netip.MustParsePrefix(norm)
	}
	if p.Addr().Is4() && p.Bits() < 16 || p.Addr().Is6() && p.Bits() < 32 {
		return "", false
	}
	for _, g := range guard {
		if g.Addr().Is4() == p.Addr().Is4() && g.Overlaps(p) {
			return "", false
		}
	}
	return strings.ToLower(norm), true
}

const edgeListsMark = "# blocklists"

func edgeFile(own, lists []string) string {
	var b strings.Builder
	b.WriteString("# Managed by ClusterForge: bans of CrowdSec by real visitor address. Do not edit.\n# own detections\n")
	seen := map[string]bool{}
	for _, v := range own {
		seen[v] = true
		fmt.Fprintf(&b, "%s 1;\n", v)
	}
	b.WriteString(edgeListsMark + "\n")
	for _, v := range lists {
		if !seen[v] {
			fmt.Fprintf(&b, "%s 1;\n", v)
		}
	}
	return b.String()
}

// edgeReadLists gives the blocklist part of the current file.
func edgeReadLists(geo string) ([]string, error) {
	b, err := os.ReadFile(geo)
	if err != nil {
		return nil, err
	}
	_, rest, ok := strings.Cut(string(b), edgeListsMark+"\n")
	if !ok {
		return nil, errors.New("no blocklist part")
	}
	var out []string
	for _, l := range strings.Split(rest, "\n") {
		if v, ok := strings.CutSuffix(l, " 1;"); ok {
			out = append(out, v)
		}
	}
	return out, nil
}

func edgeHash(v []string) string {
	h := sha256.Sum256([]byte(strings.Join(v, "\n")))
	return hex.EncodeToString(h[:12])
}

func (a *Agent) edgeLoadState() edgeStateFile {
	var st edgeStateFile
	if b, err := os.ReadFile(a.rootPath(edgeState)); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func (a *Agent) edgeSaveState(st edgeStateFile) {
	b, _ := json.Marshal(st)
	p := a.rootPath(edgeState)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err == nil {
		_ = writeFileAtomic(p, b, 0o600)
	}
}
