package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Backlog 13: na te veel mislukte pogingen is inloggen met wachtwoord een
// tijd geblokkeerd, ook met het juiste wachtwoord; dat staat in het
// logboek en in Wat moet ik doen.
func TestLoginBlocked(t *testing.T) {
	e := newTestEnv(t)
	// De snelheidslimiet per IP mag deze test niet in de weg zitten.
	e.api.loginLimiter = newIPLimiter(time.Millisecond, 1000)
	e.api.ssoLimiter = newIPLimiter(time.Millisecond, 1000)
	e.createUser("morgan", "een-lang-wachtwoord", store.UserRoleAdmin)
	e.createUser("anna", "een-lang-wachtwoord", store.UserRoleAdmin)
	c := e.client()
	// CF-10: GuardPairMax failures from one address block this name from
	// this address.
	for i := range auth.GuardPairMax {
		if s, _, er := c.login("morgan", "fout-wachtwoord", ""); s != 401 {
			t.Fatalf("poging %d: %d %+v", i, s, er)
		}
	}
	s, _, er := c.login("morgan", "een-lang-wachtwoord", "")
	if s != 429 || er.Code != "login_blocked" {
		t.Fatalf("geblokkeerd verwacht: %d %+v", s, er)
	}
	// Een andere gebruiker vanaf hetzelfde adres komt nog binnen.
	a := e.client()
	if s, _, er := a.login("anna", "een-lang-wachtwoord", ""); s != 200 {
		t.Fatalf("anna: %d %+v", s, er)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE action = 'auth.login_blocked' AND payload->>'key' LIKE 'morgan|%'`).Scan(&n)
	if n != 1 {
		t.Fatalf("één event verwacht, %d", n)
	}
	var att struct {
		Items []struct {
			ID     string `json:"id"`
			Detail string `json:"detail"`
		} `json:"items"`
	}
	a.do("GET", "/api/v1/attention", nil, &att)
	found := false
	for _, it := range att.Items {
		found = found || it.ID == "login-blocked"
	}
	if !found {
		t.Fatalf("login-blocked ontbreekt: %+v", att.Items)
	}
	var logs struct {
		Items []struct {
			Action  string `json:"action"`
			Summary string `json:"summary"`
		} `json:"items"`
	}
	a.do("GET", "/api/v1/audit", nil, &logs)
	summary := ""
	for _, it := range logs.Items {
		if it.Action == "auth.login_blocked" {
			summary = it.Summary
		}
	}
	if summary != "Inloggen met wachtwoord voor morgan|127.0.0.1 15 minuten geblokkeerd na 10 mislukte pogingen vanaf 127.0.0.1" {
		t.Fatalf("logboek: %q", summary)
	}

	// Backlog 25: de blokkade staat in de database; een tweede server (of
	// dezelfde na een herstart) kent ze.
	q := store.New(e.pool)
	other, err := auth.NewService(q, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	blocks := other.LoginBlocks(context.Background())
	if len(blocks) != 1 || blocks[0].Key != "morgan|127.0.0.1" || blocks[0].ByIP {
		t.Fatalf("tweede server ziet de blokkade niet: %+v", blocks)
	}
	if _, err := other.Login(context.Background(), auth.LoginInput{Username: "morgan", Password: "een-lang-wachtwoord", IP: "127.0.0.1"}); err == nil {
		t.Fatal("tweede server laat morgan binnen")
	} else if _, ok := auth.IsLoginBlocked(err); !ok {
		t.Fatalf("blokkade verwacht: %v", err)
	}

	// Backlog 29: een beheerder heft de blokkade met de hand op; daarna
	// komt morgan meteen binnen, en het staat in het logboek.
	var lb struct {
		Blocks []struct {
			Key  string `json:"key"`
			ByIP bool   `json:"by_ip"`
		} `json:"blocks"`
	}
	if st := a.do("GET", "/api/v1/auth/login-blocks", nil, &lb); st != 200 || len(lb.Blocks) != 1 || lb.Blocks[0].Key != "morgan|127.0.0.1" {
		t.Fatalf("blokkades: %d %+v", st, lb)
	}
	if st := a.do("POST", "/api/v1/auth/login-blocks/unblock", map[string]any{"key": "morgan|127.0.0.1"}, &lb); st != 200 || len(lb.Blocks) != 0 {
		t.Fatalf("opheffen: %d %+v", st, lb)
	}
	if st, _, er := e.client().login("morgan", "een-lang-wachtwoord", ""); st != 200 {
		t.Fatalf("na opheffen: %d %+v", st, er)
	}
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE action = 'auth.login_unblocked' AND payload->>'key' = 'morgan|127.0.0.1'`).Scan(&n)
	if n != 1 {
		t.Fatalf("logboek opheffen: %d", n)
	}
}
