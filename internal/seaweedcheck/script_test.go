package seaweedcheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFsckScriptNeverDeletes(t *testing.T) {
	s, err := FsckScript("10.0.0.1:9333", "abc123", 60)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"reallyDelete", "forcePurging", "applyPurging", "purge", "fs.rm", "volume.delete", "fix.replication"} {
		if strings.Contains(strings.ToLower(s), strings.ToLower(bad)) {
			t.Errorf("script bevat %q", bad)
		}
	}
	for _, want := range []string{"-findMissingChunksInFiler", "lock", "unlock", "-master=\"$M\"", "CFFSCK rc="} {
		if !strings.Contains(s, want) {
			t.Errorf("script mist %q", want)
		}
	}
	if _, err := FsckScript("x -reallyDeleteFromVolume", "", 60); err == nil {
		t.Error("een master met reallyDelete moet geweigerd worden")
	}
	if out, err := exec.Command("sh", "-n", "-c", s).CombinedOutput(); err != nil {
		t.Fatalf("sh -n: %v %s", err, out)
	}
	if out, err := exec.Command("sh", "-n", "-c", MountScript("cf-platform-mount.service", 15)).CombinedOutput(); err != nil {
		t.Fatalf("sh -n mount: %v %s", err, out)
	}
}

// Uitvoer zoals volume.fsck -v -findMissingChunksInFiler ze geeft: per
// volume server en volume een kopregel, daarna de paden die er ontbreken.
var fsckOut = []string{
	"lock",
	"find missing file chunks in dataNodeId 192.168.25.11:8081 volume 7 ...",
	"/blobs/tv/The Bear/S03E01.mkv",
	"/blobs/tv/The Bear/S03E02.mkv",
	"find missing file chunks in dataNodeId 192.168.25.12:8081 volume 7 ...",
	"/blobs/tv/The Bear/S03E01.mkv",
	"/blobs/tv/The Bear/S03E02.mkv",
	"find missing file chunks in dataNodeId 192.168.25.13:8081 volume 7 ...",
	"/blobs/tv/The Bear/S03E01.mkv",
	"find missing file chunks in dataNodeId 192.168.25.11:8081 volume 9 ...",
	"find missing file chunks in dataNodeId 192.168.25.12:8081 volume 9 ...",
	"3,0a1b2c3d4e5f6071 /blobs-r1/arr/prowlarr/logs/prowlarr.txt volume not found",
	"12 chunks written in the last 5h0m0s were not checked; a shorter -cutoffTimeAgo checks them too",
	"unlock",
	"CFFSCK rc=0",
}

func TestParseFsck(t *testing.T) {
	r := ParseFsck(fsckOut)
	if r.Failed() != "" {
		t.Fatalf("niet mislukt verwacht: %s (fouten %v)", r.Failed(), r.Errors)
	}
	if r.Checked != 5 || r.RC != 0 {
		t.Fatalf("checked %d rc %d", r.Checked, r.RC)
	}
	if len(r.Files) != 3 || r.Lost() != 2 || r.Partial() != 1 {
		t.Fatalf("files %+v", r.Files)
	}
	byPath := map[string]File{}
	for _, f := range r.Files {
		byPath[f.Path] = f
	}
	if f := byPath["/blobs/tv/The Bear/S03E01.mkv"]; !f.AllCopies || len(f.Nodes) != 3 || f.Volumes[0] != 7 {
		t.Errorf("E01 %+v", f)
	}
	if f := byPath["/blobs/tv/The Bear/S03E02.mkv"]; f.AllCopies || len(f.Nodes) != 2 {
		t.Errorf("E02 ontbreekt op 2 van 3 kopieën: %+v", f)
	}
	if f := byPath["/blobs-r1/arr/prowlarr/logs/prowlarr.txt"]; !f.AllCopies || !f.VolumeGone || f.Volumes[0] != 3 {
		t.Errorf("prowlarr %+v", f)
	}
	if !r.Files[0].AllCopies || r.Files[len(r.Files)-1].AllCopies {
		t.Errorf("wat echt weg is eerst: %+v", r.Files)
	}
	if len(r.Notes) != 1 {
		t.Errorf("notes %v", r.Notes)
	}
}

func TestParseFsckFailures(t *testing.T) {
	cases := map[string][]string{
		"code":       {"cannot connect to master 127.0.0.1:9333 within 30s", "CFFSCK rc=1"},
		"geen einde": {"find missing file chunks in dataNodeId a:8081 volume 1 ..."},
		"timeout":    {"CFFSCK rc=124"},
		"foutregel":  {"find missing file chunks in dataNodeId a:8081 volume 1 ...", "error: need to run \"lock\" first to continue", "CFFSCK rc=0"},
		"niets":      {"CFFSCK rc=0"},
	}
	for name, lines := range cases {
		if ParseFsck(lines).Failed() == "" {
			t.Errorf("%s: mislukt verwacht", name)
		}
	}
	// Een pad met "failed" erin is geen fout.
	r := ParseFsck([]string{"find missing file chunks in dataNodeId a:8081 volume 1 ...", "/x/failed download.mkv", "CFFSCK rc=0"})
	if r.Failed() != "" || len(r.Files) != 1 {
		t.Errorf("pad met failed: %q %+v", r.Failed(), r.Files)
	}
}

func TestParseMount(t *testing.T) {
	m, ok := ParseMount([]string{
		"CFSW lines 240",
		"CFSW fids 3",
		"CFSW fid 200 7,01637037d6",
		"CFSW fid 40 9,0a1b2c3d4e",
		"CFSW sample E1208 reader_at.go:1] http://192.168.25.11:8081/7,01637037d6: 404 Not Found: not found",
		"CFSW show NRestarts=2",
		"CFSW show Result=oom-kill",
		"CFSW show ExecMainStartTimestamp=Mon 2026-12-08 09:00:00 CET",
		"CFSW show ActiveState=active",
	})
	if !ok || m.Lines != 240 || m.Fids != 3 || len(m.Top) != 2 || m.Top[0].Count != 200 || m.Restarts != 2 || m.Result != "oom-kill" || len(m.Samples) != 1 {
		t.Fatalf("%+v", m)
	}
	if !Unclean(m.Result) || Unclean("success") {
		t.Error("Unclean")
	}
	if _, ok := ParseMount([]string{"iets anders"}); ok {
		t.Error("zonder lines geen meting")
	}
}

// Het mount-script echt draaien met een nep-journalctl en -systemctl.
func TestMountScriptRuns(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("journalctl", `cat <<'X'
I1208 mount started
E1208 reader_at.go:1] http://10.0.0.1:8081/7,01637037d6: 404 Not Found: not found
E1208 reader_at.go:1] http://10.0.0.2:8081/7,01637037d6: 404 Not Found: not found
E1208 reader_at.go:1] read 9,0a1b2c3d4e: not found
X
`)
	write("systemctl", `printf 'NRestarts=1\nResult=success\nExecMainStartTimestamp=x\nActiveState=active\n'`)
	cmd := exec.Command("sh", "-c", MountScript("cf-platform-mount.service", 15))
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	m, ok := ParseMount(strings.Split(string(out), "\n"))
	if !ok || m.Lines != 3 || m.Fids != 2 || m.Top[0].Fid != "7,01637037d6" || m.Top[0].Count != 2 || m.Restarts != 1 {
		t.Fatalf("%+v\n%s", m, out)
	}
}

// Het fsck-script echt draaien met een nep-weed die de uitvoer hierboven
// geeft (en "checking directory"-regels die eruit moeten).
func TestFsckScriptRuns(t *testing.T) {
	dir := t.TempDir()
	body := "#!/bin/sh\ncat >/dev/null\necho 'checking directory /blobs'\n" +
		"printf '%s\\n' " + func() string {
		var q []string
		for _, l := range fsckOut[:len(fsckOut)-1] {
			q = append(q, "'"+strings.ReplaceAll(l, "'", `'\''`)+"'")
		}
		return strings.Join(q, " ")
	}() + "\n"
	if err := os.WriteFile(filepath.Join(dir, "weed"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	s, _ := FsckScript("127.0.0.1:9333", "", 60)
	// Geen /usr/local/bin/weed in de test: weed uit het PATH, en een eigen tijdelijke map.
	s = strings.ReplaceAll(s, "/usr/local/bin/weed", filepath.Join(dir, "nietbestaand"))
	s = strings.ReplaceAll(s, FsckTempDir, filepath.Join(dir, "tmp"))
	cmd := exec.Command("sh", "-c", s)
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if strings.Contains(string(out), "checking directory") {
		t.Error("checking directory had weg moeten zijn")
	}
	r := ParseFsck(strings.Split(string(out), "\n"))
	if r.Failed() != "" || r.Lost() != 2 || r.Partial() != 1 {
		t.Fatalf("%q %+v\n%s", r.Failed(), r.Files, out)
	}
}

func TestSchedule(t *testing.T) {
	loc := time.UTC
	// Woensdag 9/12/2026 12:00: laatste slot zondag 6/12 10:00.
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, loc)
	if got := LastSlot(now, loc); !got.Equal(time.Date(2026, 12, 6, 10, 0, 0, 0, loc)) {
		t.Errorf("LastSlot %v", got)
	}
	// Zondag 9:00: nog de week ervoor.
	sun := time.Date(2026, 12, 13, 9, 0, 0, 0, loc)
	if got := LastSlot(sun, loc); !got.Equal(time.Date(2026, 12, 6, 10, 0, 0, 0, loc)) {
		t.Errorf("LastSlot zondag vroeg %v", got)
	}
	if _, due := Due(now, loc, time.Date(2026, 12, 6, 10, 5, 0, 0, loc), time.Time{}); due {
		t.Error("al gedaan deze week")
	}
	if tr, due := Due(now, loc, time.Time{}, time.Time{}); !due || tr != "schedule" {
		t.Error("nooit gedaan: meteen")
	}
	last := time.Date(2026, 12, 7, 10, 0, 0, 0, loc)
	if tr, due := Due(now, loc, last, now.Add(-2*time.Hour)); !due || tr != "mount_restart" {
		t.Errorf("extra na harde herstart: %v %s", due, tr)
	}
	if _, due := Due(now, loc, last, now.Add(-30*time.Minute)); due {
		t.Error("pas een uur na de herstart")
	}
	if _, due := Due(now, loc, now.Add(-3*time.Hour), now.Add(-2*time.Hour)); due {
		t.Error("hoogstens één per dag")
	}
}
