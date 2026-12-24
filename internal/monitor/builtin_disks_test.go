package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// The disks of a node as items, from the reading ClusterForge keeps of
// them: what the discovery makes of it, what the items give, and the two
// rules that show what ClusterForge already alerts about itself.
func TestShippedDisks(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	node := func(name string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ($1, 'node') RETURNING id`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, id)
		facts, _ := json.Marshal(protocol.Facts{Hostname: name, Mounts: &protocol.MountFacts{Other: []string{}}})
		exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, id, facts)
		return id
	}
	hw, other, bare := node("hw1"), node("hw2"), node("ct1")
	now := time.Now()
	// disk writes what ClusterForge read of a disk; used below zero is a
	// disk that does not say how much of its life is used.
	disk := func(n uuid.UUID, key, path, model, serial, kind, health string, used int) {
		t.Helper()
		var u any
		if used >= 0 {
			u = used
		}
		exec(`INSERT INTO disk_wear (node_id, disk_key, devpath, model, serial, disk_type, health, used_pct, read_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (node_id, disk_key) DO UPDATE SET devpath = EXCLUDED.devpath, health = EXCLUDED.health, used_pct = EXCLUDED.used_pct, read_at = EXCLUDED.read_at`,
			n, key, path, model, serial, kind, health, u, now)
	}
	const ssd, hdd, nvme, plain, stick = "S5Y1NX0R123456", "WD-WCC7K1234567", "2310E6A1B2C3", "/dev/sdc", "/dev/sdd"
	const ssdName, hddName, nvmeName, stickName = "Samsung SSD 870 EVO 1TB " + ssd, "WDC WD40EFRX-68N32N0 " + hdd, "CT1000P3SSD8 " + nvme, "Flash Disk " + stick
	read := func() {
		t.Helper()
		disk(hw, ssd, "/dev/sda", "Samsung SSD 870 EVO 1TB", ssd, "ssd", "PASSED", 12)
		disk(hw, hdd, "/dev/sdb", "WDC WD40EFRX-68N32N0", hdd, "hdd", "passed", -1)
		// A disk with a model and without a serial number: its path is
		// what tells it from another of the same model.
		disk(hw, stick, stick, "Flash Disk", "", "usb", "PASSED", -1)
		// A disk without a serial number and without a word from SMART.
		disk(hw, plain, plain, "", "", "", "", -1)
		disk(hw, nvme, "/dev/nvme0n1", "CT1000P3SSD8", nvme, "nvme", "OK", 71)
		// The disk of another node, that fails and is worn out.
		disk(other, "ELSEWHERE1", "/dev/sda", "Elsewhere", "ELSEWHERE1", "ssd", "FAILED", 99)
	}
	read()

	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"node_id":%q},"value":[0,"1"]}]}}`, hw.String())
	}))
	defer vm.Close()
	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetMetrics(metrics.NewClient(vm.URL))
	s.SetAgentItems(func(_ context.Context, _ uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		res := protocol.ItemsResponse{}
		for _, q := range req.Items {
			res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Error: "niet ondersteund in deze test"})
		}
		return res, nil
	})
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	const ln = "ClusterForge Linux-node"
	templates, err := s.ListTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil || len(hosts) != 3 {
		t.Fatalf("hosts: %v %v", hosts, err)
	}
	host := map[string]uuid.UUID{}
	for _, h := range hosts {
		host[h.Name] = h.ID
		for _, tpl := range templates {
			if tpl.Name == ln {
				id := h.ID
				if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &id}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}

	s.eng.started = now.Add(-2 * time.Hour)
	// problems gives the open problems about the disks of a host, by name.
	problems := func(hostname string) map[string]Problem {
		t.Helper()
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Problem{}
		for _, p := range list {
			if p.HostName == hostname && strings.HasPrefix(p.Name, "Schijf ") {
				out[p.Name] = p
			}
		}
		return out
	}
	// step lets the engine run, a round every pace, and gives the open
	// problems about the disks of hw1.
	step := func(rounds int, pace time.Duration) map[string]Problem {
		t.Helper()
		for range rounds {
			now = now.Add(pace)
			if err := s.Tick(ctx, now); err != nil {
				t.Fatal(err)
			}
		}
		return problems("hw1")
	}
	names := func(m map[string]Problem) []string {
		var out []string
		for n := range m {
			out = append(out, n)
		}
		sort.Strings(out)
		return out
	}
	// value gives what an item of hw1 holds: its value, why it does not
	// apply, and its error.
	value := func(key string) (v, na, itemErr string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT value, not_applicable, error FROM mon_item_values WHERE host_id = $1 AND key = $2`, host["hw1"], key).Scan(&v, &na, &itemErr); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return v, na, itemErr
	}
	list := func(table string, h uuid.UUID) string {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT name FROM `+table+` WHERE host_id = $1 AND discovered_by IS NOT NULL AND name LIKE 'Schijf %' ORDER BY name`, h)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatal(err)
			}
			out = append(out, n)
		}
		return "\n" + strings.Join(out, "\n") + "\n"
	}

	// The NVMe disk has used 71 % of its life: the one problem. It only
	// shows: ClusterForge alerts about it itself.
	const worn, smart = ": levensduur grotendeels verbruikt", ": SMART meldt een fout"
	got := step(20, time.Minute)
	if v, ok := got["Schijf "+nvmeName+worn]; !ok || v.Severity != 1 || v.Suppressed != "" || v.LastValue != "71 %; /dev/nvme0n1" || len(got) != 1 {
		t.Fatalf("a worn disk: %v %+v", names(got), v)
	}
	// The disk of the other node is a problem of that node, not of this
	// one.
	if there := problems("hw2"); len(there) != 2 || there["Schijf Elsewhere ELSEWHERE1"+smart].LastValue != "FAILED; /dev/sda" {
		t.Errorf("the disk of the other node: %v", names(there))
	}
	// What the discovery finds: the disks in the order of their paths,
	// each with its key, its name, its kind and whether it says how worn
	// it is.
	found, err := s.newBuiltinRun(ctx, now).value(&engHost{nodeID: &hw}, "cf.disk.discovery")
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]string
	if err := json.Unmarshal([]byte(found), &rows); err != nil {
		t.Fatalf("%s: %v", found, err)
	}
	var lines []string
	for _, r := range rows {
		lines = append(lines, r["{#DISK}"]+" | "+r["{#DISKNAME}"]+" | "+r["{#DISKTYPE}"]+" | "+r["{#DISKWEAR}"])
	}
	if got, want := strings.Join(lines, "\n"), nvme+" | "+nvmeName+" | nvme | 1\n"+ssd+" | "+ssdName+" | ssd | 1\n"+hdd+" | "+hddName+" | hdd | 0\n"+
		plain+" | "+plain+" |  | 0\n"+stick+" | "+stickName+" | usb | 0"; got != want {
		t.Errorf("the discovery found:\n%s\nwant:\n%s", got, want)
	}
	// What the discovery made. A disk is called after its model and
	// serial number, or after its model and its path; one that does not
	// say how worn it is has no item and no rule for it.
	wantItems := `
Schijf /dev/sdc: SMART-uitslag
Schijf /dev/sdc: pad
Schijf ` + nvmeName + `: SMART-uitslag
Schijf ` + nvmeName + `: pad
Schijf ` + nvmeName + `: verbruikte levensduur
Schijf ` + stickName + `: SMART-uitslag
Schijf ` + stickName + `: pad
Schijf ` + ssdName + `: SMART-uitslag
Schijf ` + ssdName + `: pad
Schijf ` + ssdName + `: verbruikte levensduur
Schijf ` + hddName + `: SMART-uitslag
Schijf ` + hddName + `: pad
`
	if got := list("mon_items", host["hw1"]); got != wantItems {
		t.Errorf("items of the disks:%s", got)
	}
	wantTriggers := `
Schijf /dev/sdc: SMART meldt een fout
Schijf ` + nvmeName + `: SMART meldt een fout
Schijf ` + nvmeName + `: levensduur grotendeels verbruikt
Schijf ` + stickName + `: SMART meldt een fout
Schijf ` + ssdName + `: SMART meldt een fout
Schijf ` + ssdName + `: levensduur grotendeels verbruikt
Schijf ` + hddName + `: SMART meldt een fout
`
	if got := list("mon_triggers", host["hw1"]); got != wantTriggers {
		t.Errorf("triggers of the disks:%s", got)
	}
	// A node ClusterForge reads no disks of has none: a container, a VM,
	// a machine without smartmontools.
	if got := list("mon_items", host["ct1"]); got != "\n\n" {
		t.Errorf("a node without disks got:%s", got)
	}
	// What SMART says, in capitals whatever the source wrote, and
	// UNKNOWN for a disk SMART says nothing about.
	for key, want := range map[string]string{
		"cf.disk[" + ssd + ",health]": "PASSED", "cf.disk[" + ssd + ",used]": "12", "cf.disk[" + ssd + ",path]": "/dev/sda",
		"cf.disk[" + hdd + ",health]": "PASSED", "cf.disk[" + hdd + ",path]": "/dev/sdb",
		"cf.disk[" + nvme + ",health]": "OK", "cf.disk[" + nvme + ",used]": "71",
		"cf.disk[" + plain + ",health]": "UNKNOWN", "cf.disk[" + plain + ",path]": plain,
	} {
		if v, na, itemErr := value(key); v != want || na != "" || itemErr != "" {
			t.Errorf("%s = %q (does not apply %q, error %q), want %q", key, v, na, itemErr, want)
		}
	}
	if t.Failed() {
		t.FailNow()
	}

	// The threshold is a macro, per disk with its serial number. A disk
	// that used exactly as much as its threshold counts.
	mark := func(percent string) {
		t.Helper()
		if _, err := s.UpdateHost(ctx, admin, host["hw1"], HostInput{Name: "hw1", Mode: "cf",
			Macros: []Macro{{Macro: `{$DISK.USED.MAX:"` + nvme + `"}`, Value: percent}}}); err != nil {
			t.Fatal(err)
		}
	}
	mark("80")
	if got = step(2, time.Minute); len(got) != 0 {
		t.Fatalf("a threshold of 80 %% for the worn disk: %v", names(got))
	}
	mark("71")
	if got = step(2, time.Minute); len(got) != 1 || got["Schijf "+nvmeName+worn].LastValue != "71 %; /dev/nvme0n1" {
		t.Fatalf("a threshold of 71 %% for a disk at 71 %%: %v", names(got))
	}
	mark("80")
	if got = step(2, time.Minute); len(got) != 0 {
		t.Fatalf("the threshold back at 80 %%: %v", names(got))
	}

	// SMART fails on the hard disk. The problem shows what SMART says and
	// where the disk is.
	disk(hw, hdd, "/dev/sdb", "", "", "", "FAILED!", -1)
	got = step(16, time.Minute)
	failing, ok := got["Schijf "+hddName+smart]
	if !ok || failing.Severity != 1 || failing.Suppressed != "" || failing.LastValue != "FAILED!; /dev/sdb" || len(got) != 1 {
		t.Fatalf("SMART fails: %v %+v", names(got), failing)
	}
	// After a reboot the kernel hands out the paths in another order. The
	// disk keeps its items and its problem, which now names the new path.
	disk(hw, hdd, "/dev/sda", "", "", "", "FAILED!", -1)
	disk(hw, ssd, "/dev/sdb", "", "", "", "PASSED", 12)
	got = step(61, time.Minute)
	if v, ok := got["Schijf "+hddName+smart]; !ok || v.ID != failing.ID || v.LastValue != "FAILED!; /dev/sda" || len(got) != 1 {
		t.Fatalf("after the paths changed: %v %+v", names(got), v)
	}
	if got := list("mon_items", host["hw1"]); got != wantItems {
		t.Errorf("items after the paths changed:%s", got)
	}
	if got := list("mon_triggers", host["hw1"]); got != wantTriggers {
		t.Errorf("triggers after the paths changed:%s", got)
	}

	// The readings stop: after a day the items say so instead of giving
	// an old answer as if it were new. That is no error: a node that was
	// off for days comes back with an old reading. The open problem stays.
	got = step(50, 30*time.Minute)
	for _, key := range []string{"cf.disk[" + ssd + ",health]", "cf.disk[" + ssd + ",used]", "cf.disk[" + ssd + ",path]", "cf.disk[" + hdd + ",health]"} {
		if v, na, itemErr := value(key); v != "" || !strings.Contains(na, "niet meer gelezen") || !strings.Contains(na, "1d") || itemErr != "" {
			t.Errorf("%s after a day without a reading: value %q, does not apply %q, error %q", key, v, na, itemErr)
		}
	}
	if _, ok := got["Schijf "+hddName+smart]; !ok || len(got) != 1 {
		t.Fatalf("a day without a reading: %v", names(got))
	}

	// The disk is replaced: the next reading no longer has it and finds a
	// new one. Its items no longer apply, and after the day a discovered
	// thing is kept its rule and its problem are gone.
	exec(`DELETE FROM disk_wear WHERE node_id = $1 AND disk_key = $2`, hw, hdd)
	const fresh = "WD-WX12D3456789"
	read2 := func() {
		t.Helper()
		disk(hw, ssd, "/dev/sdb", "", "", "", "PASSED", 12)
		disk(hw, stick, stick, "", "", "", "PASSED", -1)
		disk(hw, plain, plain, "", "", "", "", -1)
		disk(hw, nvme, "/dev/nvme0n1", "", "", "", "OK", 71)
		disk(hw, fresh, "/dev/sda", "WDC WD40EFZX-68AWUN0", fresh, "hdd", "PASSED", -1)
	}
	read2()
	got = step(4, 30*time.Minute)
	if _, na, itemErr := value("cf.disk[" + hdd + ",health]"); na == "" || itemErr != "" {
		t.Errorf("a disk that left the node: does not apply %q, error %q", na, itemErr)
	}
	if v, na, itemErr := value("cf.disk[" + fresh + ",health]"); v != "PASSED" || na != "" || itemErr != "" {
		t.Errorf("the new disk: %q, does not apply %q, error %q", v, na, itemErr)
	}
	if _, ok := got["Schijf "+hddName+smart]; !ok || len(got) != 1 {
		t.Fatalf("right after the disk was replaced: %v", names(got))
	}
	for range 5 {
		read2()
		got = step(12, 30*time.Minute)
	}
	if len(got) != 0 {
		t.Fatalf("more than a day after the disk was replaced: %v", names(got))
	}
	if got := list("mon_triggers", host["hw1"]); strings.Contains(got, hdd) || !strings.Contains(got, fresh) {
		t.Errorf("triggers after the disk was replaced:%s", got)
	}

	// The rule for SMART fails exactly when ClusterForge alerts about the
	// disk itself.
	rule := shippedRule(t, ln, "cf.disk.discovery")
	var smartRule *TriggerInput
	for i, tr := range rule.TriggerPrototypes {
		if strings.HasSuffix(tr.Name, smart) {
			smartRule = &rule.TriggerPrototypes[i]
		}
	}
	if smartRule == nil || *smartRule.Severity != 1 {
		t.Fatalf("the rule for SMART: %+v", smartRule)
	}
	e, err := ParseExpression(strings.ReplaceAll(smartRule.Expression, "{#DISK}", "x"))
	if err != nil {
		t.Fatal(err)
	}
	for i, word := range []string{"PASSED", "passed", "OK", "ok", "UNKNOWN", "unknown", "", "  ", " PASSED ", "FAILED", "FAILED!", "failed", "Failing", "NOT OK", "PASSED?"} {
		key := fmt.Sprintf("WORD%d", i)
		disk(hw, key, "/dev/sdx", "", "", "", word, -1)
		r := s.newBuiltinRun(ctx, now)
		v, err := r.value(&engHost{nodeID: &hw}, "cf.disk["+key+",health]")
		if err != nil {
			t.Fatalf("%q: %v", word, err)
		}
		hist := func(k string) ([]Sample, bool) {
			if strings.HasSuffix(k, ",health]") {
				return []Sample{{At: now.Add(-time.Minute), Value: v}}, true
			}
			return nil, false
		}
		fails, _, known := e.Eval(now, now.Add(-time.Hour), hist, func(string, string) (string, bool) { return "", false })
		if !known || fails == pvehost.DiskHealthy(word) {
			t.Errorf("SMART says %q (the item gives %q): the rule fails %v (known %v), ClusterForge itself says healthy %v", word, v, fails, known, pvehost.DiskHealthy(word))
		}
	}
	// The items wait at most a day for a reading, which is made every six
	// hours.
	if diskReadMax < 3*pvehost.DiskWearEvery {
		t.Errorf("a reading counts as old after %s, with one every %s", diskReadMax, pvehost.DiskWearEvery)
	}

	// A key that asks for nothing ClusterForge has says how to write it,
	// and a host without a node of ClusterForge has no disks.
	r := s.newBuiltinRun(ctx, now)
	for _, key := range []string{"cf.disk", "cf.disk[" + ssd + "]", "cf.disk[" + ssd + ",size]", "cf.disk[,health]"} {
		if _, err := r.value(&engHost{nodeID: &hw}, key); err == nil || naReason(err) != "" || !strings.Contains(err.Error(), "cf.disk[") {
			t.Errorf("%s: %v, want how to write the key", key, err)
		}
	}
	for _, key := range []string{"cf.disk[" + ssd + ",health]", "cf.disk.discovery"} {
		if _, err := r.value(&engHost{}, key); err == nil || naReason(err) != "" {
			t.Errorf("%s on a host without a node: %v", key, err)
		}
	}
	if v, err := r.value(&engHost{nodeID: &bare}, "cf.disk.discovery"); v != "[]" || err != nil {
		t.Errorf("the discovery on a node without disks: %q %v", v, err)
	}
	if _, err := r.value(&engHost{nodeID: &bare}, "cf.disk[nope,health]"); naReason(err) == "" {
		t.Errorf("a disk that is not there: %v, want it not to apply", err)
	}
	if _, err := r.value(&engHost{nodeID: &hw}, "cf.disk["+fresh+",used]"); naReason(err) == "" {
		t.Errorf("the wear of a hard disk: %v, want it not to apply", err)
	}
}
