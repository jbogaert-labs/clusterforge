package auth

import (
	"context"
	"testing"
	"time"
)

func TestLoginGuard(t *testing.T) {
	var g loginGuard
	now := time.Date(2026, 11, 30, 20, 0, 0, 0, time.UTC)
	// Negen mislukte pogingen: nog niets.
	for i := range GuardUserMax - 1 {
		if b := g.fail(context.Background(), now.Add(time.Duration(i)*time.Second), "Jonas", "10.0.0.1"); len(b) != 0 {
			t.Fatalf("poging %d blokkeert al: %+v", i, b)
		}
	}
	if _, ok := g.blocked(context.Background(), now, "jonas", "10.0.0.1"); ok {
		t.Fatal("nog niet geblokkeerd verwacht")
	}
	// De tiende blokkeert de naam (hoofdletters tellen niet), niet het IP.
	b := g.fail(context.Background(), now.Add(10*time.Second), "jonas", "10.0.0.2")
	if len(b) != 1 || b[0].ByIP || b[0].Key != "jonas" || b[0].Fails != GuardUserMax {
		t.Fatalf("blokkade: %+v", b)
	}
	if e, ok := g.blocked(context.Background(), now.Add(time.Minute), "JONAS", "10.0.0.9"); !ok || e.ByIP {
		t.Fatalf("naam moet geblokkeerd zijn: %+v %v", e, ok)
	}
	if _, ok := g.blocked(context.Background(), now.Add(time.Minute), "anna", "10.0.0.1"); ok {
		t.Fatal("andere naam mag niet geblokkeerd zijn")
	}
	if _, ok := g.blocked(context.Background(), now.Add(10*time.Second+GuardUserBlock), "jonas", ""); ok {
		t.Fatal("blokkade moet voorbij zijn")
	}
	if len(g.active(context.Background(), now.Add(time.Minute))) != 1 {
		t.Fatalf("actief: %+v", g.active(context.Background(), now.Add(time.Minute)))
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
