package httpapi

import (
	"context"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestStuckAttention: testronde 30/11, punt 11. Een Proxmox-host met
// pvestatd en iscsiadm in D-state geeft een rode regel met de oorzaak en de
// knop pvestatd herstarten.
func TestStuckAttention(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var id string
	if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('ultra7plus') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	facts := `{"proxmox": {}, "stuck": {"at": "2026-11-30T10:00:00Z", "more": 147, "processes": [
		{"pid": 1, "comm": "pvestatd", "wchan": "iscsi_sw_tcp_conn", "unit": "pvestatd.service", "since": "2026-11-23T10:00:00Z"},
		{"pid": 2, "comm": "iscsiadm", "wchan": "do_sys_poll", "since": "2026-11-23T10:00:00Z"}]}}`
	if _, err := e.pool.Exec(ctx, `INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'h', $2, now())`, id, facts); err != nil {
		t.Fatal(err)
	}
	var a struct {
		Items []struct {
			ID, Title, Detail, Tone string
			Actions                 []struct{ Kind, Label, Unit string } `json:"actions"`
		} `json:"items"`
	}
	c.do("GET", "/api/v1/attention", nil, &a)
	for _, it := range a.Items {
		if it.ID != "stuck-"+id {
			continue
		}
		if it.Tone != "red" || it.Title != "149 processen zitten vast op ultra7plus (iSCSI)" || it.Detail != "iscsiadm, pvestatd" ||
			len(it.Actions) != 2 || it.Actions[1].Unit != "pvestatd" {
			t.Fatalf("regel: %+v", it)
		}
		return
	}
	t.Fatalf("geen regel: %+v", a.Items)
}

func TestStuckCause(t *testing.T) {
	for _, c := range []struct{ comm, wchan, want string }{
		{"lidarr", "request_wait_answer", "FUSE-mount"},
		{"iscsiadm", "", "iSCSI"},
		{"df", "rpc_wait_bit_killable", "NFS"},
		{"cp", "io_schedule", "schijf"},
		{"x", "y", "onbekend"},
	} {
		if got := stuckCause(protocol.StuckProcess{Comm: c.comm, WChan: c.wchan}); got != c.want {
			t.Errorf("%s/%s: %s", c.comm, c.wchan, got)
		}
	}
}
