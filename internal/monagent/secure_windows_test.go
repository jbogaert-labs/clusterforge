package monagent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func icacls(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("icacls", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("icacls %v: %v: %s", args, err, out)
	}
	return string(out)
}

func needAdmin(t *testing.T) {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs administrator rights")
	}
}

func sddl(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return sd.String()
}

// TestSecureDir: a new directory and an existing one of the administrators
// get fixed rights; one of somebody else, a file of somebody else in it and
// a link are refused.
func TestSecureDir(t *testing.T) {
	needAdmin(t)
	const users, localService = "*S-1-5-32-545", "*S-1-5-19"
	check := func(path string) {
		t.Helper()
		s := sddl(t, path)
		if !strings.HasPrefix(s, "O:BA") || !strings.Contains(s, serviceSID(ServiceName)) ||
			strings.Contains(s, ";;;BU)") || strings.Contains(s, ";;;WD)") || strings.Contains(s, ";;;AU)") {
			t.Fatalf("rights of %s: %s", path, s)
		}
	}
	base := t.TempDir()
	dir := filepath.Join(base, "new")
	if err := secureDir(dir); err != nil {
		t.Fatal(err)
	}
	check(dir)
	if err := SaveConfig(dir, Config{Server: "https://cf.example", Key: "cfm_0123456789abcdef"}); err != nil {
		t.Fatal(err)
	}
	if err := secureDir(dir); err != nil {
		t.Fatalf("second time: %v", err)
	}
	if _, err := LoadConfig(dir); err != nil {
		t.Fatal(err)
	}

	old := filepath.Join(base, "old")
	file := filepath.Join(old, "monagent.log")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	icacls(t, old, "/setowner", "*S-1-5-32-544", "/T")
	icacls(t, old, "/grant", users+":(OI)(CI)F")
	if err := secureDir(old); err != nil {
		t.Fatal(err)
	}
	check(old)
	check(file)

	icacls(t, file, "/setowner", localService)
	if err := secureDir(old); err == nil || !strings.Contains(err.Error(), "belongs to") {
		t.Fatalf("file of another owner: %v", err)
	}
	icacls(t, file, "/setowner", "*S-1-5-32-544")
	icacls(t, old, "/setowner", localService)
	if err := secureDir(old); err == nil || !strings.Contains(err.Error(), "belongs to") {
		t.Fatalf("directory of another owner: %v", err)
	}

	link := filepath.Join(base, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, dir).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
	if err := secureDir(link); err == nil || !strings.Contains(err.Error(), "is a link") {
		t.Fatalf("link: %v", err)
	}
}

// TestServiceInstall installs the real service, first as SYSTEM and then
// over it with its own account, and checks that it reads what the shipped
// template asks for. Only in CI: it changes the machine.
func TestServiceInstall(t *testing.T) {
	if os.Getenv("CF_MONAGENT_SERVICE_TEST") == "" {
		t.Skip("CF_MONAGENT_SERVICE_TEST is not set")
	}
	needAdmin(t)
	keys := []string{"windows.cpu.num", "windows.os", "windows.fs.discovery", "windows.service.discovery",
		"windows.service.state[EventLog]", "windows.eventlog.count[System,error,60]",
		`windows.perf[\Processor(_Total)\% Processor Time]`, "windows.process.count[svchost]", "windows.net.listen[135]"}
	var mu sync.Mutex
	got := map[string]protocol.MonAgentValue{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1"+protocol.MonAgentConfigPath {
			c := protocol.MonAgentConfig{Host: "pc", Refresh: 60}
			for _, k := range keys {
				c.Items = append(c.Items, protocol.MonAgentItem{ID: k, Key: k, Interval: 5})
			}
			_ = json.NewEncoder(w).Encode(c)
			return
		}
		var in protocol.MonAgentValues
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		for _, v := range in.Values {
			got[v.ID] = v
		}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(protocol.MonAgentResult{Accepted: len(in.Values)})
	}))
	defer srv.Close()
	exe := filepath.Join(os.Getenv("ProgramFiles"), "cf-monagent-test.exe")
	if out, err := exec.Command("go", "build", "-o", exe, "../../cmd/cf-monagent").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	defer func() { _ = os.Remove(exe) }()
	defer func() {
		if out, err := exec.Command(exe, "uninstall").CombinedOutput(); err != nil {
			t.Errorf("uninstall: %v: %s", err, out)
		}
		if _, err := os.Stat(defaultDir()); !os.IsNotExist(err) {
			t.Errorf("configuration left behind: %v", err)
		}
	}()
	for _, account := range []string{AccountSystem, AccountService} {
		mu.Lock()
		clear(got)
		mu.Unlock()
		cmd := exec.Command(exe, "install", "-server", srv.URL, "-account", account)
		cmd.Env = append(os.Environ(), "CF_MON_KEY=cfm_0123456789abcdef")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("install as %s: %v: %s", account, err, out)
		}
		t.Logf("%s: %s", account, out)
		m, err := mgr.Connect()
		if err != nil {
			t.Fatal(err)
		}
		s, err := m.OpenService(ServiceName)
		if err != nil {
			t.Fatal(err)
		}
		conf, err := s.Config()
		_ = s.Close()
		_ = m.Disconnect()
		want := map[string]string{AccountSystem: "LocalSystem", AccountService: serviceAccount}[account]
		if err != nil || !strings.EqualFold(conf.ServiceStartName, want) {
			t.Fatalf("account %q, want %q (%v)", conf.ServiceStartName, want, err)
		}
		deadline := time.Now().Add(90 * time.Second)
		for {
			mu.Lock()
			n := len(got)
			mu.Unlock()
			if n == len(keys) {
				break
			}
			if time.Now().After(deadline) {
				log, _ := os.ReadFile(filepath.Join(defaultDir(), "monagent.log"))
				t.Fatalf("as %s: %d of %d values\n%s", account, n, len(keys), log)
			}
			time.Sleep(500 * time.Millisecond)
		}
		mu.Lock()
		for k, v := range got {
			if v.Error != "" || v.Value == "" {
				t.Errorf("as %s: %s: value %q error %q", account, k, v.Value, v.Error)
			}
		}
		mu.Unlock()
	}
}
