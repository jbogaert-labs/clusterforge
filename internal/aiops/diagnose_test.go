package aiops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/assistant"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
)

func TestLockoutCommand(t *testing.T) {
	bad := []string{
		"ufw allow 22", "iptables -F", "nft flush ruleset", "systemctl restart sshd", "systemctl stop ssh.socket",
		"sed -i 's/yes/no/' /etc/ssh/sshd_config", "echo key >> /root/.ssh/authorized_keys", "passwd root", "usermod -L morgan",
		"ip link set eth0 down", "ifdown eth0", "systemctl stop cf-agent", "reboot", "shutdown -h now", "mkfs.ext4 /dev/sdb",
		"dd if=/dev/zero of=/dev/sda bs=1M", "rm -rf /", "pct stop 151", "zfs destroy rpool/data", "keepalived -t && systemctl stop keepalived",
		"cat x > /etc/network/interfaces", "cscli decisions add -i 1.2.3.4",
	}
	for _, c := range bad {
		if LockoutCommand(c) == "" {
			t.Errorf("%q hoort geweigerd", c)
		}
	}
	good := []string{
		"systemctl restart nginx", "docker restart media-app", "apt-get clean", "journalctl --vacuum-size=500M",
		"systemctl reload postgresql", "df -h", "rm -rf /var/cache/apt/archives/*.deb", "patronictl list",
	}
	for _, c := range good {
		if why := LockoutCommand(c); why != "" {
			t.Errorf("%q geweigerd: %s", c, why)
		}
	}
}

func TestGuardStatic(t *testing.T) {
	s := testService(t, time.Now())
	st := Defaults()
	cl := uuid.New()
	cmd, _ := FindAction("commando_uitvoeren")
	whole := Action{Tool: cmd.Name, Path: "/commands/once", Body: json.RawMessage(`{"cluster_id":"` + cl.String() + `","script":"systemctl restart nginx"}`)}
	tg, err := s.targets(context.Background(), whole)
	if err != nil || !tg.Whole {
		t.Fatalf("targets: %+v %v", tg, err)
	}
	var ge GuardError
	if err := s.guardStatic(st, cmd, whole, tg); !errors.As(err, &ge) || ge.Code != "cluster_wide" {
		t.Fatalf("commando op een heel cluster: %v", err)
	}
	// Firewall in het commando.
	fw := Action{Tool: cmd.Name, Path: "/commands/once", Body: json.RawMessage(`{"node_ids":["` + uuid.NewString() + `"],"script":"ufw deny 22"}`)}
	if err := s.guardStatic(st, cmd, fw, Targets{Nodes: []uuid.UUID{uuid.New()}}); !errors.As(err, &ge) || ge.Code != "lockout" {
		t.Fatalf("ufw: %v", err)
	}
	// Firewall toepassen: nooit.
	fwa, _ := FindAction("firewall_toepassen")
	if err := s.guardStatic(st, fwa, Action{Tool: fwa.Name, Path: "/firewall/nodes/x/apply"}, Targets{}); !errors.As(err, &ge) || ge.Code != "lockout" {
		t.Fatalf("firewall: %v", err)
	}
	// Updates op een heel cluster mogen (rolling, eigen snapshot).
	upd, _ := FindAction("updates_installeren")
	if err := s.guardStatic(st, upd, Action{Tool: upd.Name}, Targets{Whole: true}); err != nil {
		t.Fatalf("updates rolling: %v", err)
	}
	// De kill-switch houdt alles tegen.
	st.KillSwitch = true
	low, _ := FindAction("schijf_meten")
	if err := s.guardStatic(st, low, Action{Tool: low.Name}, Targets{}); !errors.As(err, &ge) || ge.Code != "killed" {
		t.Fatalf("kill-switch: %v", err)
	}
	// Uit onderhoud halen is niet storend.
	mt, _ := FindAction("node_onderhoud")
	if disruptive(mt, Action{Body: json.RawMessage(`{"action":"activate"}`)}) || !disruptive(mt, Action{Body: json.RawMessage(`{"action":"maintenance"}`)}) {
		t.Fatal("onderhoud")
	}
}

func TestDiagnosePrompt(t *testing.T) {
	f := diagnoseFormat(Catalog)
	b, _ := json.Marshal(f)
	for _, want := range []string{`"info"`, `"commando"`, `"kritiek"`} {
		if !bytes.Contains(b, []byte(want)) {
			t.Fatalf("schema zonder %s", want)
		}
	}
	if !strings.Contains(diagnoseSystem(nil, "en"), "English") || !strings.Contains(diagnoseSystem(nil, "nl"), "Nederlands") {
		t.Fatal("taal")
	}
	if severityRank("info") <= severityRank("laag") || severityRank("kritiek") != 0 {
		t.Fatal("volgorde")
	}
	if got := jsonObject("Hier is het:\n```json\n{\"a\": 1}\n```"); got != `{"a": 1}` {
		t.Fatalf("jsonObject: %q", got)
	}
}

func TestCloudKeyAndKillSwitch(t *testing.T) {
	s := dbService(t, time.Now())
	ctx := context.Background()
	box, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	s.Box = box
	st := Defaults()
	st.Provider = ProviderAnthropic
	if _, err := s.SaveSettings(ctx, events.System(), nil, st); err == nil {
		t.Fatal("cloud zonder sleutel aanvaard")
	}
	key := "sk-ant-api03-geheim-geheim-geheim-WXYZ"
	st.CloudKey = key
	got, err := s.SaveSettings(ctx, events.System(), nil, st)
	if err != nil {
		t.Fatal(err)
	}
	if !got.CloudKeySet || got.CloudKeyLast4 != "WXYZ" || got.CloudKey != "" || !got.Cloud() {
		t.Fatalf("instellingen: %+v", got)
	}
	if k, err := s.cloudKey(got); err != nil || k != key {
		t.Fatalf("ontsleutelen: %q %v", k, err)
	}
	// De sleutel staat nergens leesbaar: niet in de tabel, niet in het
	// logboek.
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE payload::text LIKE '%geheim%'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("sleutel in het logboek: %d %v", n, err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM ai_settings WHERE encode(cloud_key_enc, 'escape') LIKE '%geheim%'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("sleutel onversleuteld: %d %v", n, err)
	}
	// Opnieuw bewaren zonder sleutel houdt de oude.
	st.CloudKey = ""
	if got, err = s.SaveSettings(ctx, events.System(), nil, st); err != nil || !got.CloudKeySet {
		t.Fatalf("sleutel weg: %+v %v", got, err)
	}

	// De kill-switch: geen nieuwe vragen, de wachtrij stopt.
	admin := assistant.SystemCaller()
	if _, err := s.StartDiagnose(ctx, admin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetKillSwitch(ctx, events.System(), nil, true, ""); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := s.pool.QueryRow(ctx, `SELECT status FROM ai_jobs WHERE kind = 'diagnose'`).Scan(&status); err != nil || status != "canceled" {
		t.Fatalf("diagnose na kill-switch: %s %v", status, err)
	}
	if _, err := s.StartDiagnose(ctx, admin); !errors.Is(err, ErrKilled) {
		t.Fatalf("diagnose met kill-switch: %v", err)
	}
	if g := s.Check(ctx, mustSettings(t, s)); g.OK {
		t.Fatal("poort open met kill-switch")
	}
	if _, err := s.SetKillSwitch(ctx, events.System(), nil, false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartDiagnose(ctx, admin); err != nil {
		t.Fatalf("na uitzetten: %v", err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM ai_audit WHERE kind = 'killswitch'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("auditlog kill-switch: %d %v", n, err)
	}
	t.Setenv("CF_AI_KILL_SWITCH", "1")
	if st := mustSettings(t, s); !st.Killed() || !st.KillSwitchEnv {
		t.Fatal("CF_AI_KILL_SWITCH")
	}
	if _, err := s.SetKillSwitch(ctx, events.System(), nil, false, ""); err == nil {
		t.Fatal("uitzetten terwijl de server hem vastzet")
	}
}

func mustSettings(t *testing.T, s *Service) Settings {
	t.Helper()
	st, err := s.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st
}
