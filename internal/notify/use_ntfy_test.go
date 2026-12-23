package notify

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// UseNtfy: de meldingen naar de ntfy van de Postfix-relay.
func TestUseNtfy(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
	}))
	defer srv.Close()
	s := NewService(pool, ev, log)
	s.Box, s.HTTP = box, srv.Client()

	// Zonder ntfy-kanaal komt er een bij; de webhook blijft.
	if _, err := s.Update(ctx, events.System(), nil, DefaultRules, []ChannelInput{{Kind: "webhook", Name: "hook", URL: "https://hook.example.org/x", Token: "geheim"}}, nil); err != nil {
		t.Fatal(err)
	}
	ids, err := s.UseNtfy(ctx, events.System(), nil, "ntfy (Mail)", srv.URL, "tk_abc", "clusterforge", true)
	if err != nil || len(ids) != 1 {
		t.Fatalf("%v %v", ids, err)
	}
	st, _ := s.Settings(ctx)
	if len(st.Channels) != 2 || st.Channels[1].Kind != "ntfy" || st.Channels[1].Name != "ntfy (Mail)" {
		t.Fatalf("%+v", st.Channels)
	}
	sec, _ := s.secrets(st)
	if sec[st.Channels[0].ID].Token != "geheim" || sec[ids[0]].URL != srv.URL+"/clusterforge" || sec[ids[0]].Token != "tk_abc" {
		t.Fatalf("geheimen: %+v", sec)
	}
	res, err := s.Test(ctx, ids[0])
	if err != nil || res["ntfy (Mail)"] != "" {
		t.Fatalf("test: %v %v", res, err)
	}
	if len(got) != 1 || got[0] != "/ Bearer tk_abc" {
		t.Fatalf("ntfy kreeg %v", got)
	}

	// Een tweede ntfy-kanaal elders; replace zet beide hierheen, zonder
	// replace komt er geen derde bij.
	chans := []ChannelInput{}
	for _, c := range st.Channels {
		chans = append(chans, ChannelInput{ID: c.ID, Kind: c.Kind, Name: c.Name})
	}
	chans = append(chans, ChannelInput{Kind: "ntfy", Name: "ntfy.sh", URL: "https://ntfy.sh/morgan-alerts"})
	if _, err := s.Update(ctx, events.System(), nil, DefaultRules, chans, nil); err != nil {
		t.Fatal(err)
	}
	ids, err = s.UseNtfy(ctx, events.System(), nil, "ntfy (Mail)", srv.URL, "tk_def", "clusterforge", false)
	if err != nil || len(ids) != 1 {
		t.Fatalf("zonder replace: %v %v", ids, err)
	}
	ids, err = s.UseNtfy(ctx, events.System(), nil, "ntfy (Mail)", srv.URL+"/", "tk_def", "clusterforge", true)
	if err != nil || len(ids) != 2 {
		t.Fatalf("replace: %v %v", ids, err)
	}
	st, _ = s.Settings(ctx)
	sec, _ = s.secrets(st)
	if len(st.Channels) != 3 {
		t.Fatalf("%+v", st.Channels)
	}
	for _, id := range ids {
		if sec[id].URL != srv.URL+"/clusterforge" || sec[id].Token != "tk_def" {
			t.Errorf("%s: %+v", id, sec[id])
		}
	}
	if !strings.HasPrefix(st.Channels[2].Target, strings.TrimPrefix(srv.URL, "http://")) {
		t.Errorf("target: %s", st.Channels[2].Target)
	}
}
