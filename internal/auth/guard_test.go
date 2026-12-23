package auth

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestLoginGuard(t *testing.T) {
	var g loginGuard
	now := time.Date(2026, 11, 30, 20, 0, 0, 0, time.UTC)
	ipOf := func(i int) string { return fmt.Sprintf("10.0.%d.%d", i/200, 1+i%200) }
	// Failures for one name from many addresses: no block before GuardUserMax.
	for i := range GuardUserMax - 1 {
		if b := g.fail(context.Background(), now.Add(time.Duration(i)*time.Second), "Morgan", ipOf(i)); len(b) != 0 {
			t.Fatalf("poging %d blokkeert al: %+v", i, b)
		}
	}
	if _, ok := g.blocked(context.Background(), now, "morgan", "10.9.0.1"); ok {
		t.Fatal("nog niet geblokkeerd verwacht")
	}
	// The next one blocks the name (case does not matter), not the address.
	b := g.fail(context.Background(), now.Add(time.Duration(GuardUserMax)*time.Second), "morgan", "10.0.0.250")
	if len(b) != 1 || b[0].ByIP || b[0].Key != "morgan" || b[0].Fails != GuardUserMax {
		t.Fatalf("blokkade: %+v", b)
	}
	if e, ok := g.blocked(context.Background(), now.Add(time.Minute+time.Duration(GuardUserMax)*time.Second), "MORGAN", "10.0.0.9"); !ok || e.ByIP {
		t.Fatalf("naam moet geblokkeerd zijn: %+v %v", e, ok)
	}
	if _, ok := g.blocked(context.Background(), now.Add(time.Minute), "anna", "10.0.0.1"); ok {
		t.Fatal("andere naam mag niet geblokkeerd zijn")
	}
	if _, ok := g.blocked(context.Background(), now.Add(time.Duration(GuardUserMax)*time.Second+GuardUserBlock), "morgan", ""); ok {
		t.Fatal("blokkade moet voorbij zijn")
	}
	if n := len(g.active(context.Background(), now.Add(time.Minute+time.Duration(GuardUserMax)*time.Second))); n != 1 {
		t.Fatalf("actief: %d", n)
	}

	// CF-10: GuardPairMax failures for one name from one address block only
	// that pair; the real user signs in from elsewhere.
	var pg loginGuard
	var pb []Block
	for i := range GuardPairMax {
		pb = append(pb, pg.fail(context.Background(), now.Add(time.Duration(i)*time.Second), "admin", "198.51.100.7")...)
	}
	if len(pb) != 1 || pb[0].ByIP || pb[0].Key != "admin|198.51.100.7" {
		t.Fatalf("pair block: %+v", pb)
	}
	if e, ok := pg.blocked(context.Background(), now.Add(time.Minute), "admin", "198.51.100.7"); !ok || !e.ByPair {
		t.Fatalf("pair must be blocked: %+v %v", e, ok)
	}
	if _, ok := pg.blocked(context.Background(), now.Add(time.Minute), "admin", "192.0.2.10"); ok {
		t.Fatal("the user from another address must not be blocked")
	}

	// Oude pogingen buiten het venster tellen niet.
	var h loginGuard
	for i := range GuardUserMax - 1 {
		h.fail(context.Background(), now.Add(time.Duration(i)*time.Second), "anna", "")
	}
	if b := h.fail(context.Background(), now.Add(GuardWindow+time.Minute), "anna", ""); len(b) != 0 {
		t.Fatalf("buiten venster: %+v", b)
	}
	// Een geslaagde login wist de teller van de naam.
	for i := range GuardUserMax - 1 {
		h.fail(context.Background(), now.Add(GuardWindow+time.Minute+time.Duration(i)*time.Second), "piet", "")
	}
	h.success(context.Background(), "Piet")
	if b := h.fail(context.Background(), now.Add(GuardWindow+2*time.Minute), "piet", ""); len(b) != 0 {
		t.Fatalf("na succes: %+v", b)
	}

	// Per IP: veel namen vanaf één adres.
	var k loginGuard
	var got []Block
	for i := range GuardIPMax {
		got = append(got, k.fail(context.Background(), now.Add(time.Duration(i)*time.Second), "naam"+string(rune('a'+i%26))+string(rune('a'+i/26)), "10.9.9.9")...)
	}
	if len(got) != 1 || !got[0].ByIP || got[0].Key != "10.9.9.9" {
		t.Fatalf("ip-blokkade: %+v", got)
	}
	if e, ok := k.blocked(context.Background(), now.Add(time.Minute), "iemand", "10.9.9.9"); !ok || !e.ByIP {
		t.Fatalf("ip moet geblokkeerd zijn: %+v", e)
	}
}
