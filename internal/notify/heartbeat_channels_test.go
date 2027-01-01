package notify

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// The dead man's switch goes to the chosen ntfy channels, also to one that
// gets nothing else by itself, and to every ntfy channel without a choice.
func TestHeartbeatChannels(t *testing.T) {
	pool := storetest.DB(t)
	ctx := t.Context()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	var topics []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var m struct {
			Topic string `json:"topic"`
		}
		_ = json.NewDecoder(r.Body).Decode(&m)
		topics = append(topics, m.Topic)
	}))
	defer srv.Close()
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	s.Box = box
	st, err := s.Update(ctx, events.System(), nil, DefaultRules, []ChannelInput{
		{Kind: "ntfy", Name: "own", URL: srv.URL + "/own"},
		{Kind: "ntfy", Name: "public", URL: srv.URL + "/public", MinLevel: "none"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		channels []string
		want     []string
	}{
		{nil, []string{"own", "public"}},
		{[]string{st.Channels[1].ID}, []string{"public"}},
		{[]string{"gone"}, nil},
	} {
		topics = nil
		n, err := s.Heartbeat(ctx, c.channels, "seq", time.Minute, "t", "b")
		if err != nil || n != len(c.want) || !slices.Equal(topics, c.want) {
			t.Errorf("channels %v: %d to %v, %v; want %v", c.channels, n, topics, err, c.want)
		}
	}
}
