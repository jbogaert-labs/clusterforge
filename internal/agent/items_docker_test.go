package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestItemDockerHealth(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	type state struct {
		Status    string
		StartedAt time.Time
		Health    map[string]string `json:",omitempty"`
	}
	type container struct {
		Name         string
		State        state
		RestartCount int
	}
	long, short := now.Add(-48*time.Hour), now.Add(-2*time.Minute)
	containers := []container{
		{"/web", state{"running", long, map[string]string{"Status": "healthy"}}, 0},
		{"/db", state{"running", long, map[string]string{"Status": "unhealthy"}}, 1}, // one restart, long ago
		{"/cache", state{"running", long, nil}, 0},                                   // no health check
		{"/worker", state{"restarting", short, nil}, 12},
		{"/mailer", state{"running", short, map[string]string{"Status": "starting"}}, 4}, // between two attempts
		{"/old", state{"exited", long, map[string]string{"Status": "unhealthy"}}, 3},
	}
	var calls []string
	var psErr error
	psOut := "id1\nid2\nid3\nid4\nid5\nid6\n"
	newReader := func() *itemReader {
		return &itemReader{now: func() time.Time { return now }, exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			if name != "docker" {
				t.Errorf("unexpected command %s", name)
			}
			if args[0] == "ps" {
				return []byte(psOut), psErr
			}
			b, _ := json.Marshal(containers)
			return b, nil
		}}
	}
	// One request asks for all items: Docker is asked once.
	r := newReader()
	for key, want := range map[string]string{
		"cf.docker.health[unhealthy]":       "1", // the stopped one does not count
		"cf.docker.health[unhealthy.list]":  "db",
		"cf.docker.health[restarting]":      "1",
		"cf.docker.health[restarting.list]": "mailer (4×), worker (12×)",
		"cf.docker.health[restarts]":        "20",
	} {
		if v := readItem(r, key); v.Value != want || v.Error != "" {
			t.Errorf("%s: %+v, want %q", key, v, want)
		}
	}
	if len(calls) != 2 || !strings.HasPrefix(calls[1], "docker inspect id1 id2") {
		t.Errorf("commands: %v", calls)
	}
	for _, bad := range []string{"cf.docker.health[]", "cf.docker.health[healthy]"} {
		if v := readItem(r, bad); v.Error == "" || v.NotApplicable {
			t.Errorf("%s: %+v", bad, v)
		}
	}

	// A long list is cut off.
	containers = nil
	for i := range 13 {
		containers = append(containers, container{"/c" + string(rune('a'+i)), state{"restarting", short, nil}, 1})
	}
	if v := readItem(newReader(), "cf.docker.health[restarting.list]"); !strings.HasSuffix(v.Value, ", cj (1×), +3") {
		t.Errorf("long list: %+v", v)
	}

	// No containers at all.
	psOut = ""
	for key, want := range map[string]string{"cf.docker.health[unhealthy]": "0", "cf.docker.health[unhealthy.list]": "", "cf.docker.health[restarts]": "0"} {
		if v := readItem(newReader(), key); v.Value != want || v.Error != "" {
			t.Errorf("no containers, %s: %+v", key, v)
		}
	}
	// The daemon does not answer: an error, not a value.
	psOut, psErr = "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\n", errors.New("exit status 1")
	if v := readItem(newReader(), "cf.docker.health[unhealthy]"); v.NotApplicable || !strings.Contains(v.Error, "Cannot connect") {
		t.Errorf("daemon down: %+v", v)
	}
	// No Docker on this node: the items do not apply.
	psOut, psErr = "", &exec.Error{Name: "docker", Err: exec.ErrNotFound}
	if v := readItem(newReader(), "cf.docker.health[unhealthy]"); !v.NotApplicable {
		t.Errorf("no docker: %+v", v)
	}
	if !slices.Contains(calls, "docker ps -a -q --no-trunc") {
		t.Errorf("commands: %v", calls)
	}
}

// Docker that answers, Docker that does not, and a node where it is not
// installed or switched off on purpose.
func TestItemDockerAnswers(t *testing.T) {
	down := errors.New("exit status 1")
	const refused = "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\n"
	for _, c := range []struct {
		name    string
		ps      string
		psErr   error
		client  bool // only the client is installed
		enabled string
		want    string
		na      bool
	}{
		{"answers, no containers", "", nil, false, "", "1", false},
		{"answers", "id1\n", nil, false, "", "1", false},
		{"does not answer", refused, down, false, "enabled\n", "0", false},
		{"does not answer, systemd says nothing", refused, down, false, "", "0", false},
		{"switched off", refused, down, false, "disabled\n", "", true},
		{"masked", refused, down, false, "masked\n", "", true},
		{"only the client", refused, down, true, "", "", true},
		{"not installed", "", &exec.Error{Name: "docker", Err: exec.ErrNotFound}, false, "", "", true},
	} {
		var calls []string
		r := &itemReader{now: time.Now, exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			switch {
			case name == "dockerd" && c.client:
				return nil, &exec.Error{Name: "dockerd", Err: exec.ErrNotFound}
			case name == "dockerd":
				return []byte("Docker version 27.5.1, build 9f9e405\n"), nil
			case name == "systemctl":
				// is-enabled fails for a unit that is not enabled.
				return []byte(c.enabled), down
			case args[0] == "ps":
				return []byte(c.ps), c.psErr
			}
			return []byte(`[{"Name":"/web","State":{"Status":"running"}}]`), nil
		}}
		v := readItem(r, "cf.docker.answers")
		if v.Value != c.want || v.NotApplicable != c.na || (v.Error != "") != c.na {
			t.Errorf("%s: %+v, want %q (not applicable %v)", c.name, v, c.want, c.na)
		}
		// The node is only asked more when Docker is there and silent, and
		// systemd only when the engine itself is installed.
		silent := c.psErr == down
		if asked := slices.Contains(calls, "dockerd --version"); asked != silent {
			t.Errorf("%s: commands %v", c.name, calls)
		}
		if asked := slices.Contains(calls, "systemctl is-enabled docker.service"); asked != (silent && !c.client) {
			t.Errorf("%s: commands %v", c.name, calls)
		}
	}
}
