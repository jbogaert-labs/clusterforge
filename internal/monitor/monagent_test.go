package monitor

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestMonAgent adds a Windows machine with the monitoring agent, then plays
// the agent: it fetches its keys with the key of the host, sends values and
// a discovery value, and loses access when the key is revoked.
func TestMonAgent(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	if _, err := s.AddDevice(ctx, admin, DeviceInput{Windows: true}); err == nil {
		t.Fatal("accepted a Windows machine without a name")
	}
	dev, err := s.AddDevice(ctx, admin, DeviceInput{Name: "pc-01", Windows: true})
	if err != nil {
		t.Fatal(err)
	}
	if dev.AgentKey == nil || !strings.HasPrefix(dev.AgentKey.Key, protocol.MonAgentKeyPrefix) || !slices.Equal(dev.Templates, []string{TemplateWindows}) {
		t.Fatalf("device: %+v", dev)
	}
	key := dev.AgentKey.Key
	host, err := s.AgentKeyHost(ctx, key)
	if err != nil || host != dev.Host.ID {
		t.Fatalf("key host: %v %v", host, err)
	}
	for _, bad := range []string{"", "cfm_nope", "cfa_" + key[4:], key + "x"} {
		if _, err := s.AgentKeyHost(ctx, bad); !errors.Is(err, ErrBadAgentKey) {
			t.Errorf("key %q: %v", bad, err)
		}
	}

	// A script item on the host itself, with an approved PowerShell script.
	sc, err := s.SaveScript(ctx, admin, nil, ScriptInput{Name: "backup-age", Interpreter: "powershell", Content: "param($p) (Get-Item $p).LastWriteTime"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApproveScript(ctx, admin, sc.ID, seenScript(sc)); err != nil {
		t.Fatal(err)
	}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Back-up pc"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: `cf.script[backup-age,"D:\Backup"]`, Name: "Back-up", Type: "agent", ValueType: "char", Delay: "5m"}); err != nil {
		t.Fatal(err)
	}
	// An item that asks the VIP of a cluster: this machine is in none.
	const throughVIP = "cf.http.vip[" + ClusterVIPMacro + ",80,/]"
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: throughVIP, Name: "Via de VIP", Type: "agent", ValueType: "unsigned", Delay: "1m"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &dev.Host.ID}); err != nil {
		t.Fatal(err)
	}

	cfg, err := s.MonAgentConfig(ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]protocol.MonAgentItem{}
	for _, it := range cfg.Items {
		byID[it.ID] = it
	}
	if _, ok := byID[throughVIP]; ok {
		t.Fatal("an item without a VIP to ask went to the agent")
	}
	var na, itemErr string
	if err := pool.QueryRow(ctx, `SELECT not_applicable, error FROM mon_item_values WHERE host_id = $1 AND key = $2`, host, throughVIP).Scan(&na, &itemErr); err != nil || na != noClusterVIP || itemErr != "" {
		t.Fatalf("item without a VIP: not applicable %q, error %q, %v", na, itemErr, err)
	}
	if cfg.Host != "pc-01" || cfg.Refresh != monAgentRefresh {
		t.Fatalf("config: %+v", cfg)
	}
	if it := byID["windows.cpu.util"]; it.Interval != 60 || it.Key != "windows.cpu.util" {
		t.Fatalf("cpu item: %+v", it)
	}
	if _, ok := byID["cf.monagent.age"]; ok {
		t.Fatal("a built-in key went to the agent")
	}
	it := byID[`cf.script[backup-age,"D:\Backup"]`]
	if it.Script == nil || it.Script.Interpreter != "powershell" || it.Script.SHA256 != sc.SHA256 || it.Interval != 300 {
		t.Fatalf("script item: %+v", it)
	}
	var fsRule string
	for id, it := range byID {
		if it.Key == "windows.fs.discovery" && strings.HasPrefix(id, "lld:") {
			fsRule = id
		}
	}
	if fsRule == "" {
		t.Fatalf("no discovery rule in %v", byID)
	}

	res, err := s.MonAgentValues(ctx, host, "192.0.2.50", protocol.MonAgentValues{Version: "1.0", OS: "Windows 11 Pro", Hostname: "PC-01",
		Values: []protocol.MonAgentValue{
			{ID: "windows.cpu.util", Value: "12.5", Clock: time.Now().Unix()},
			{ID: "windows.memory[pused]", Error: "access denied"},
			{ID: fsRule, Value: `[{"{#FSNAME}":"C:","{#FSLABEL}":"","{#FSTYPE}":"NTFS"}]`},
			{ID: "cf.monagent.age", Value: "0"},
			{ID: "nope", Value: "1"},
			{ID: "lld:" + uuid.NewString(), Value: "[]"},
			{ID: "windows.uptime", Value: "1", Clock: time.Now().Add(time.Hour).Unix()},
		}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 3 || res.Rejected != 4 {
		t.Fatalf("result: %+v", res)
	}
	s.eng.mu.Lock()
	hist := s.eng.history[host]["windows.cpu.util"]
	s.eng.mu.Unlock()
	if len(hist) == 0 || hist[0].Value != "12.5" {
		t.Fatalf("history: %+v", hist)
	}
	k, err := s.AgentKeyOf(ctx, host)
	if err != nil || k == nil || k.LastSeen == nil || k.OS != "Windows 11 Pro" || k.AgentVersion != "1.0" || k.LastAddress != "192.0.2.50" {
		t.Fatalf("key info: %+v %v", k, err)
	}

	// The discovery value makes the disk items, once.
	ecfg, err := s.loadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.collectDiscovery(ctx, ecfg, time.Now())
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_items WHERE host_id = $1 AND key = 'windows.fs.size[C:,pused]'`, host).Scan(&n); err != nil || n != 1 {
		t.Fatalf("discovered disk items: %d %v", n, err)
	}
	if _, err := s.sentDiscovery(host, uuid.MustParse(strings.TrimPrefix(fsRule, "lld:"))); !errors.Is(err, errNoNewValue) {
		t.Fatalf("discovery value used twice: %v", err)
	}

	// The age of the agent.
	r := s.newBuiltinRun(ctx, time.Now())
	if v, err := r.value(&engHost{id: host}, "cf.monagent.age"); err != nil || v != "0" {
		t.Fatalf("age: %q %v", v, err)
	}

	// A node host cannot have a key; revoking stops the agent.
	if err := s.DeleteAgentKey(ctx, admin, host); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AgentKeyHost(ctx, key); !errors.Is(err, ErrBadAgentKey) {
		t.Fatalf("revoked key: %v", err)
	}
	if err := s.DeleteAgentKey(ctx, admin, host); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	if _, err := s.MonAgentConfig(ctx, host); !errors.Is(err, ErrBadAgentKey) {
		t.Fatalf("config without key: %v", err)
	}
}
