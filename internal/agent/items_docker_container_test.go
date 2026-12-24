package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// dockerNode is a node with Docker for the items of one container: what
// docker ps, docker inspect and docker image inspect answer.
type dockerNode struct {
	t          *testing.T
	now        time.Time
	containers []map[string]any
	// images are the images that are on the node: id to the date they
	// were built on, as Docker writes it.
	images map[string]string
	// psErr and imageOut make docker ps and docker image inspect fail.
	psErr    error
	psOut    string
	imageOut string
	imageErr error
	calls    []string
}

// container describes one container as docker inspect does.
func container(name, image, imageID, status string, more map[string]any) map[string]any {
	state := map[string]any{"Status": status, "StartedAt": "2026-02-27T12:00:00Z"}
	c := map[string]any{"Id": "id-" + name, "Name": "/" + name, "Image": imageID, "State": state,
		"Config": map[string]any{"Image": image, "Labels": map[string]string{}}, "HostConfig": map[string]any{}}
	for k, v := range more {
		switch k {
		case "Health":
			state["Health"] = map[string]any{"Status": v}
		case "ExitCode", "OOMKilled":
			state[k] = v
		case "Labels":
			c["Config"].(map[string]any)["Labels"] = v
		case "AutoRemove":
			c["HostConfig"] = map[string]any{"AutoRemove": v}
		default:
			c[k] = v
		}
	}
	return c
}

func (n *dockerNode) reader() *itemReader {
	return &itemReader{now: func() time.Time { return n.now }, exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
		n.calls = append(n.calls, name+" "+strings.Join(args, " "))
		if name != "docker" {
			n.t.Errorf("unexpected command %s", name)
		}
		switch {
		case args[0] == "ps":
			if n.psErr != nil || n.psOut != "" {
				return []byte(n.psOut), n.psErr
			}
			var ids []string
			for _, c := range n.containers {
				ids = append(ids, c["Id"].(string))
			}
			return []byte(strings.Join(ids, "\n") + "\n"), nil
		case args[0] == "inspect":
			b, _ := json.Marshal(n.containers)
			return b, nil
		case args[0] == "image" && args[1] == "inspect":
			if n.imageErr != nil || n.imageOut != "" {
				return []byte(n.imageOut), n.imageErr
			}
			// Docker describes the images it has and names the ones it
			// does not have, with an error for the whole command.
			var found []map[string]string
			var missing []string
			for _, id := range args[2:] {
				if built, ok := n.images[id]; ok {
					found = append(found, map[string]string{"Id": id, "Created": built})
				} else {
					missing = append(missing, "Error response from daemon: No such image: "+id)
				}
			}
			if found == nil {
				found = []map[string]string{}
			}
			b, _ := json.Marshal(found)
			if len(missing) > 0 {
				return []byte(strings.Join(missing, "\n") + "\n" + string(b) + "\n"), errors.New("exit status 1")
			}
			return b, nil
		}
		n.t.Errorf("unexpected command docker %v", args)
		return nil, errors.New("unexpected")
	}}
}

func newDockerNode(t *testing.T) *dockerNode {
	compose := func(project string) map[string]string { return map[string]string{labelProject: project} }
	return &dockerNode{t: t, now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC),
		containers: []map[string]any{
			container("web", "nginx:1.27", "sha256:web", "running", map[string]any{"Health": "healthy", "Labels": compose("site")}),
			container("db", "postgres:16", "sha256:db", "running", map[string]any{"Health": "unhealthy", "RestartCount": 2, "Labels": compose("site")}),
			container("cache", "redis:7", "sha256:cache", "running", nil),
			container("mailer", "example.com/mailer:3", "sha256:mailer", "running", map[string]any{"Health": "starting", "OOMKilled": true, "RestartCount": 4}),
			container("worker", "example.com/worker:3", "sha256:mailer", "restarting", map[string]any{"ExitCode": 1, "RestartCount": 12}),
			container("old", "nginx:1.19", "sha256:gone", "exited", map[string]any{"Health": "unhealthy", "ExitCode": 137, "OOMKilled": true}),
			container("stopped", "nginx:1.27", "sha256:web", "exited", nil),
			container("frozen", "ko.local/tool", "sha256:nodate", "paused", nil),
			container("made", "example.com/epoch", "sha256:epoch", "created", nil),
			container("ahead", "example.com/ahead", "sha256:ahead", "running", nil),
			// Under a name of its own each time: docker run --rm, docker
			// compose run and a task of a Swarm service.
			container("eager_morse", "alpine", "sha256:alpine", "running", map[string]any{"AutoRemove": true}),
			container("site-web-run-4f1b2c", "nginx:1.27", "sha256:web", "running", map[string]any{"Labels": map[string]string{labelProject: "site", labelOneOff: "True"}}),
			container("shop_api.1.k3x9q2", "example.com/api:2", "sha256:web", "running", map[string]any{"Labels": map[string]string{labelSwarmTask: "k3x9q2"}}),
			// Docker calls the result of a health check that is not there
			// none.
			container("plain", "example.com/plain", "sha256:web", "running", map[string]any{"Health": "none"}),
			container("blank", "example.com/blank", "sha256:web", "running", map[string]any{"Health": ""}),
			// One whose image Docker does not name.
			container("noid", "example.com/noid", "", "running", nil),
			// One that was made from an image without a name.
			container("bare", "", "sha256:0123456789abcdef0123", "running", map[string]any{"Labels": map[string]string{labelOneOff: "False"}}),
		},
		images: map[string]string{
			"sha256:web":    "2026-02-19T12:00:00.123456789Z", // ten days
			"sha256:db":     "2025-03-01T12:00:00Z",           // a year
			"sha256:cache":  "2026-03-01T11:59:30Z",           // half a minute
			"sha256:mailer": "2024-03-01T12:00:00+01:00",
			"sha256:nodate": "0001-01-01T00:00:00Z",
			"sha256:epoch":  "1970-01-01T00:00:00Z",
			"sha256:ahead":  "2026-03-01T12:05:00Z", // the clock of the build ran ahead
			"sha256:alpine": "2026-01-01T00:00:00Z",
		}}
}

func TestItemContainerDiscovery(t *testing.T) {
	n := newDockerNode(t)
	v := readItem(n.reader(), "cf.docker.container.discovery")
	if v.Error != "" {
		t.Fatal(v.Error)
	}
	var rows []map[string]string
	if err := json.Unmarshal([]byte(v.Value), &rows); err != nil {
		t.Fatalf("%s: %v", v.Value, err)
	}
	var got []string
	for _, r := range rows {
		got = append(got, r["{#CONTAINER}"]+" | "+r["{#IMAGE}"]+" | "+r["{#PROJECT}"]+" | "+r["{#HEALTHCHECK}"])
		if len(r) != 4 {
			t.Errorf("a row has %d fields: %v", len(r), r)
		}
	}
	// By name, the stopped ones too, without the ones made for one run.
	want := []string{
		"ahead | example.com/ahead |  | 0",
		"bare |  |  | 0",
		"blank | example.com/blank |  | 0",
		"cache | redis:7 |  | 0",
		"db | postgres:16 | site | 1",
		"frozen | ko.local/tool |  | 0",
		"made | example.com/epoch |  | 0",
		"mailer | example.com/mailer:3 |  | 1",
		"noid | example.com/noid |  | 0",
		"old | nginx:1.19 |  | 1",
		"plain | example.com/plain |  | 0",
		"stopped | nginx:1.27 |  | 0",
		"web | nginx:1.27 | site | 1",
		"worker | example.com/worker:3 |  | 0",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("discovery:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The discovery does not need the images.
	if len(n.calls) != 2 {
		t.Errorf("commands: %v", n.calls)
	}

	// No containers: an empty list.
	n = newDockerNode(t)
	n.containers = nil
	if v := readItem(n.reader(), "cf.docker.container.discovery"); v.Value != "[]" || v.Error != "" {
		t.Errorf("no containers: %+v", v)
	}
	// No Docker: nothing to discover, and no error on the rule.
	n = newDockerNode(t)
	n.psErr = exec.ErrNotFound
	if v := readItem(n.reader(), "cf.docker.container.discovery"); v.Value != "[]" || v.Error != "" || v.NotApplicable {
		t.Errorf("no Docker: %+v", v)
	}
	// Docker does not answer: an error, not an empty list that would make
	// the server forget the containers.
	n = newDockerNode(t)
	n.psOut, n.psErr = "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\n", errors.New("exit status 1")
	if v := readItem(n.reader(), "cf.docker.container.discovery"); v.Error == "" || v.NotApplicable || !strings.Contains(v.Error, "Cannot connect") {
		t.Errorf("Docker does not answer: %+v", v)
	}
}

func TestItemContainer(t *testing.T) {
	n := newDockerNode(t)
	r := n.reader()
	const day = 24 * 3600
	for key, want := range map[string]string{
		"cf.docker.container[web,state]":     "running (healthy)",
		"cf.docker.container[db,state]":      "running (unhealthy)",
		"cf.docker.container[mailer,state]":  "running (starting)",
		"cf.docker.container[cache,state]":   "running",
		"cf.docker.container[plain,state]":   "running",
		"cf.docker.container[blank,state]":   "running",
		"cf.docker.container[worker,state]":  "restarting",
		"cf.docker.container[old,state]":     "exited (137)",
		"cf.docker.container[stopped,state]": "exited (0)",
		"cf.docker.container[frozen,state]":  "paused",
		"cf.docker.container[made,state]":    "created",

		// The image as it was asked for, and the short id of it.
		"cf.docker.container[web,image]":    "nginx:1.27 (web)",
		"cf.docker.container[worker,image]": "example.com/worker:3 (mailer)",
		"cf.docker.container[bare,image]":   "0123456789ab",
		"cf.docker.container[noid,image]":   "example.com/noid",

		"cf.docker.container[web,unhealthy]":    "0",
		"cf.docker.container[db,unhealthy]":     "1",
		"cf.docker.container[mailer,unhealthy]": "0",
		// A stopped container keeps the last word of its health check.
		"cf.docker.container[old,unhealthy]": "0",

		"cf.docker.container[web,restarts]":    "0",
		"cf.docker.container[db,restarts]":     "2",
		"cf.docker.container[worker,restarts]": "12",

		"cf.docker.container[web,oom]":    "0",
		"cf.docker.container[mailer,oom]": "1",
		"cf.docker.container[old,oom]":    "1",

		"cf.docker.container[web,image.age]":     "863999", // the fraction of a second is dropped
		"cf.docker.container[stopped,image.age]": "863999",
		"cf.docker.container[db,image.age]":      "31536000",
		"cf.docker.container[cache,image.age]":   "30",
		// A date in another time zone: two years and the hour between
		// the zones.
		"cf.docker.container[mailer,image.age]": "63075600",
		"cf.docker.container[worker,image.age]": "63075600",
		// An image from the future is new, not older than nothing.
		"cf.docker.container[ahead,image.age]": "0",
	} {
		if v := readItem(r, key); v.Value != want || v.Error != "" {
			t.Errorf("%s: %+v, want %q", key, v, want)
		}
	}
	if 365*day != 31536000 || 730*day+3600 != 63075600 || 10*day-1 != 863999 {
		t.Fatal("the test counts wrong")
	}
	// What a container cannot say does not apply; it is no error.
	for key, why := range map[string]string{
		"cf.docker.container[cache,unhealthy]":   "geen gezondheidscontrole",
		"cf.docker.container[worker,unhealthy]":  "geen gezondheidscontrole",
		"cf.docker.container[plain,unhealthy]":   "geen gezondheidscontrole",
		"cf.docker.container[blank,unhealthy]":   "geen gezondheidscontrole",
		"cf.docker.container[noid,image.age]":    "staat niet meer op de node",
		"cf.docker.container[old,image.age]":     "staat niet meer op de node",
		"cf.docker.container[frozen,image.age]":  "zegt niet wanneer",
		"cf.docker.container[made,image.age]":    "zegt niet wanneer",
		"cf.docker.container[bare,image.age]":    "staat niet meer op de node",
		"cf.docker.container[gone,state]":        "is er niet meer",
		"cf.docker.container[gone,image]":        "is er niet meer",
		"cf.docker.container[gone,image.age]":    "is er niet meer",
		"cf.docker.container[/web,state]":        "is er niet meer",
		"cf.docker.container[id-web,restarts]":   "is er niet meer",
		"cf.docker.container[WEB,oom]":           "is er niet meer",
		"cf.docker.container[eager_morse,state]": "",
	} {
		v := readItem(r, key)
		if why == "" {
			// One made for a single run is not discovered, but it answers.
			if v.Value != "running" || v.Error != "" {
				t.Errorf("%s: %+v", key, v)
			}
			continue
		}
		if !v.NotApplicable || !strings.Contains(v.Error, why) || v.Value != "" {
			t.Errorf("%s: %+v, want it not to apply with %q", key, v, why)
		}
	}
	// One request: Docker lists and describes the containers once, and
	// describes each image once however many containers use it.
	want := []string{"docker ps -a -q --no-trunc", "docker inspect id-web id-db id-cache id-mailer id-worker id-old id-stopped id-frozen id-made id-ahead id-eager_morse id-site-web-run-4f1b2c id-shop_api.1.k3x9q2 id-plain id-blank id-noid id-bare",
		"docker image inspect sha256:web sha256:db sha256:cache sha256:mailer sha256:gone sha256:nodate sha256:epoch sha256:ahead sha256:alpine sha256:0123456789abcdef0123"}
	if strings.Join(n.calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("commands:\n%s", strings.Join(n.calls, "\n"))
	}
	// Without a question about an image, the images are not asked for.
	n = newDockerNode(t)
	r = n.reader()
	for _, key := range []string{"cf.docker.container[web,state]", "cf.docker.container[web,image]", "cf.docker.container[web,unhealthy]", "cf.docker.container[web,restarts]", "cf.docker.container[web,oom]"} {
		if v := readItem(r, key); v.Error != "" {
			t.Errorf("%s: %+v", key, v)
		}
	}
	if len(n.calls) != 2 {
		t.Errorf("commands without a question about an image: %v", n.calls)
	}

	// A key that does not say what to read says how to write it.
	for _, bad := range []string{"cf.docker.container", "cf.docker.container[]", "cf.docker.container[web]", "cf.docker.container[web,]", "cf.docker.container[,state]",
		"cf.docker.container[web,health]", "cf.docker.container[web,image.id]", "cf.docker.container[web,State]"} {
		n = newDockerNode(t)
		if v := readItem(n.reader(), bad); v.Error == "" || v.NotApplicable || !strings.Contains(v.Error, "cf.docker.container[web,state]") {
			t.Errorf("%s: %+v, want how to write the key", bad, v)
		}
		if len(n.calls) != 0 {
			t.Errorf("%s asked Docker: %v", bad, n.calls)
		}
	}
}

func TestItemContainerFailures(t *testing.T) {
	// No Docker on the node: the items do not apply.
	n := newDockerNode(t)
	n.psErr = exec.ErrNotFound
	for _, key := range []string{"cf.docker.container[web,state]", "cf.docker.container[web,image.age]"} {
		if v := readItem(n.reader(), key); !v.NotApplicable || !strings.Contains(v.Error, "geen Docker") {
			t.Errorf("no Docker, %s: %+v", key, v)
		}
	}
	// Docker does not answer: an error.
	n = newDockerNode(t)
	n.psOut, n.psErr = "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\n", errors.New("exit status 1")
	for _, key := range []string{"cf.docker.container[web,state]", "cf.docker.container[web,image.age]"} {
		if v := readItem(n.reader(), key); v.Error == "" || v.NotApplicable || !strings.Contains(v.Error, "Cannot connect") {
			t.Errorf("Docker does not answer, %s: %+v", key, v)
		}
	}
	// Docker cannot describe the images: the age is an error, the rest of
	// the container still answers.
	for _, out := range []string{"Error response from daemon: something went wrong\n", "", "[{\"Id\": \"sha256:web\", \"Created\""} {
		n = newDockerNode(t)
		n.imageOut, n.imageErr = out, errors.New("exit status 1")
		r := n.reader()
		if v := readItem(r, "cf.docker.container[web,image.age]"); v.Error == "" || v.NotApplicable || !strings.HasPrefix(v.Error, "docker image inspect: ") {
			t.Errorf("images after %q: %+v", out, v)
		}
		if v := readItem(r, "cf.docker.container[web,state]"); v.Value != "running (healthy)" || v.Error != "" {
			t.Errorf("state after %q: %+v", out, v)
		}
	}
	// An image store that names an image otherwise than the container
	// does: with every image there, the answers are in the order asked.
	n = newDockerNode(t)
	n.containers = n.containers[:2] // web and db
	n.imageOut = `[{"Id":"sha256:aaaa","Created":"2026-02-27T12:00:00Z"},{"Id":"sha256:bbbb","Created":"2026-02-28T12:00:00Z"}]`
	r := n.reader()
	for key, want := range map[string]string{"cf.docker.container[web,image.age]": "172800", "cf.docker.container[db,image.age]": "86400"} {
		if v := readItem(r, key); v.Value != want || v.Error != "" {
			t.Errorf("another name for the image, %s: %+v, want %s", key, v, want)
		}
	}
	// With one image gone the places say nothing: only the id counts.
	n = newDockerNode(t)
	n.containers = n.containers[:2]
	n.imageOut, n.imageErr = `Error response from daemon: No such image: sha256:web
[{"Id":"sha256:bbbb","Created":"2026-02-28T12:00:00Z"}]`, errors.New("exit status 1")
	r = n.reader()
	for _, key := range []string{"cf.docker.container[web,image.age]", "cf.docker.container[db,image.age]"} {
		if v := readItem(r, key); !v.NotApplicable || !strings.Contains(v.Error, "staat niet meer op de node") {
			t.Errorf("one image gone under another name, %s: %+v", key, v)
		}
	}
	// A date Docker writes in a way the agent cannot read counts as no
	// date.
	n = newDockerNode(t)
	n.images["sha256:web"] = "yesterday"
	if v := readItem(n.reader(), "cf.docker.container[web,image.age]"); !v.NotApplicable || !strings.Contains(v.Error, "zegt niet wanneer") {
		t.Errorf("an unreadable date: %+v", v)
	}
	// No container names its image: Docker is not asked about images.
	n = newDockerNode(t)
	n.containers = []map[string]any{container("noid", "example.com/noid", "", "running", nil)}
	if v := readItem(n.reader(), "cf.docker.container[noid,image.age]"); !v.NotApplicable || !strings.Contains(v.Error, "staat niet meer op de node") {
		t.Errorf("no image named: %+v", v)
	}
	if len(n.calls) != 2 {
		t.Errorf("commands without an image to ask for: %v", n.calls)
	}
	// No containers at all: nothing is asked about images.
	n = newDockerNode(t)
	n.containers = nil
	if v := readItem(n.reader(), "cf.docker.container[web,image.age]"); !v.NotApplicable {
		t.Errorf("no containers: %+v", v)
	}
	if len(n.calls) != 1 {
		t.Errorf("commands without containers: %v", n.calls)
	}
}
