package notify

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// During a storm one round brings more events than one page: every group
// alert still arrives, also when many newer events need no alert.
func TestStormKeepsGroupAlerts(t *testing.T) {
	m := newMonBench(t, DefaultRules, ChannelInput{})
	ctx := context.Background()
	for i, name := range []string{"Agent gone", "Site down", "No ping"} {
		if err := m.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "mon_group", SubjectID: fmt.Sprint(i), Action: "monitor.problem_grouped",
			Payload: map[string]any{"group": fmt.Sprintf("t:%d", i), "name": name, "severity": 4, "count": 60, "hosts": []string{"n1"}, "notify": true}}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 700; i++ {
		if err := m.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "mon_problem", SubjectID: uuid.NewString(), Action: "monitor.problem_opened",
			Payload: map[string]any{"problem_id": uuid.NewString(), "name": "down", "host": fmt.Sprintf("n%d", i), "severity": 4, "notify": false}}); err != nil {
			t.Fatal(err)
		}
	}
	m.clock = m.clock.Add(time.Minute)
	if err := m.s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, g := range m.a.take() {
		got = append(got, g["title"].(string))
	}
	if s := strings.Join(got, " | "); s != "Agent gone op 60 hosts | Site down op 60 hosts | No ping op 60 hosts" {
		t.Fatalf("got %q", s)
	}
}
