package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Items for one Docker container. cf.docker.health counts what is wrong on
// the node; these say it per container, each with a history of its own:
//
//	cf.docker.container.discovery          the containers: {#CONTAINER}, {#IMAGE}, {#PROJECT}, {#HEALTHCHECK}
//	cf.docker.container[<name>,state]      running (healthy), exited (137), restarting, ...
//	cf.docker.container[<name>,image]      the image it runs and the short id of it: nginx:1.27 (0f5c1a9d3b7e)
//	cf.docker.container[<name>,unhealthy]  1 while it runs and its health check fails
//	cf.docker.container[<name>,restarts]   how often Docker started it again, since it was made
//	cf.docker.container[<name>,oom]        1 when Docker says the kernel stopped a process of it for lack of memory
//	cf.docker.container[<name>,image.age]  seconds since its image was built
//
// A container has the name Docker gives it. One that is made anew under
// the same name, as docker compose does after an update, keeps its items;
// its count of restarts starts again at 0.
//
// What Docker means by the memory flag depends on its version. Up to 23.0
// it says that the container stopped for lack of memory the last time it
// stopped, and it stays while the container runs again. From 24.0 on it is
// set when the kernel stops any process in the container and cleared when
// the container starts. Either way it is 1 for a container that ran out
// of memory and did not start again since.

// containerItems are the values of cf.docker.container.
var containerItems = []string{"state", "image", "unhealthy", "restarts", "oom", "image.age"}

// labelSwarmTask is on a container that runs a task of a Swarm service.
const labelSwarmTask = "com.docker.swarm.task.id"

// imageDateMin is the oldest date an image can have been built on. A build
// that leaves the date out writes the first day of a calendar instead.
var imageDateMin = time.Date(2013, 1, 1, 0, 0, 0, 0, time.UTC)

func init() {
	nativeItems["cf.docker.container.discovery"] = itemContainerDiscovery
	nativeItems["cf.docker.container"] = itemContainer
}

// name is the name of the container as docker ps shows it.
func (c containerHealth) name() string { return strings.TrimPrefix(c.Name, "/") }

// temporary says whether the container comes and goes under a name of its
// own each time, so there is nothing to follow: docker run --rm, docker
// compose run, and a task of a Swarm service, which gets a new container
// with a new name every time it starts again.
func (c containerHealth) temporary() bool {
	return c.HostConfig.AutoRemove || strings.EqualFold(c.Config.Labels[labelOneOff], "true") || c.Config.Labels[labelSwarmTask] != ""
}

// checked says whether the container has a health check. Docker leaves the
// result out for a container without one, or calls it none.
func (c containerHealth) checked() bool {
	return c.State.Health != nil && c.State.Health.Status != "" && c.State.Health.Status != "none"
}

// image names the image the container runs: as it was asked for, and the
// short id docker images shows, so the history tells when a tag such as
// latest moved on.
func (c containerHealth) image() string {
	id := strings.TrimPrefix(c.Image, "sha256:")
	if len(id) > 12 {
		id = id[:12]
	}
	switch {
	case c.Config.Image == "":
		return id
	case id == "":
		return c.Config.Image
	}
	return c.Config.Image + " (" + id + ")"
}

func itemContainerDiscovery(ctx context.Context, r *itemReader, _ []string) (string, error) {
	cs, err := r.containers(ctx)
	var na itemNotApplicable
	// A node without Docker has no containers: an empty list, not an
	// error. A Docker that does not answer is one, so the server keeps
	// the containers it knew.
	if err != nil && !errors.As(err, &na) {
		return "", err
	}
	rows := []map[string]string{}
	for _, c := range cs {
		if c.temporary() || c.name() == "" {
			continue
		}
		rows = append(rows, map[string]string{"{#CONTAINER}": c.name(), "{#IMAGE}": c.Config.Image,
			"{#PROJECT}": c.Config.Labels[labelProject], "{#HEALTHCHECK}": boolItem(c.checked())})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i]["{#CONTAINER}"] < rows[j]["{#CONTAINER}"] })
	return lldJSON(rows)
}

func itemContainer(ctx context.Context, r *itemReader, p []string) (string, error) {
	name, what := param(p, 0), param(p, 1)
	if name == "" || !slices.Contains(containerItems, what) {
		return "", errors.New("geef een container en kies state, image, unhealthy, restarts, oom of image.age: cf.docker.container[web,state]")
	}
	cs, err := r.containers(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(cs, func(c containerHealth) bool { return c.name() == name })
	if i < 0 {
		return "", itemNotApplicable("deze container is er niet meer op deze node")
	}
	c := cs[i]
	switch what {
	case "state":
		switch {
		case c.State.Status == "running" && c.checked():
			return "running (" + c.State.Health.Status + ")", nil
		case c.State.Status == "exited":
			return "exited (" + strconv.Itoa(c.State.ExitCode) + ")", nil
		}
		return c.State.Status, nil
	case "image":
		return c.image(), nil
	case "unhealthy":
		if !c.checked() {
			return "", itemNotApplicable("deze container heeft geen gezondheidscontrole")
		}
		// A stopped container keeps its last health status.
		return boolItem(c.State.Status == "running" && c.State.Health.Status == "unhealthy"), nil
	case "restarts":
		return strconv.Itoa(c.RestartCount), nil
	case "oom":
		return boolItem(c.State.OOMKilled), nil
	}
	// image.age
	built, err := r.imageDates(ctx)
	if err != nil {
		return "", err
	}
	at, ok := built[c.Image]
	switch {
	case !ok:
		return "", itemNotApplicable("het image van deze container staat niet meer op de node")
	case at.Before(imageDateMin):
		return "", itemNotApplicable("het image van deze container zegt niet wanneer het gebouwd is")
	}
	age := r.now().Sub(at)
	if age < 0 {
		age = 0
	}
	return strconv.FormatInt(int64(age/time.Second), 10), nil
}

// imageDates gives when each image a container of this node was made from
// was built, by the id of the image, once per request. An image that was
// removed while its container still exists is not in it.
func (r *itemReader) imageDates(ctx context.Context) (map[string]time.Time, error) {
	r.imagesOnce.Do(func() {
		// The item that asks has read the containers already.
		cs, _ := r.containers(ctx)
		var ids []string
		for _, c := range cs {
			if c.Image != "" && !slices.Contains(ids, c.Image) {
				ids = append(ids, c.Image)
			}
		}
		r.images = map[string]time.Time{}
		if len(ids) == 0 {
			return
		}
		data, err := r.exec(ctx, "docker", append([]string{"image", "inspect"}, ids...)...)
		var list []struct {
			ID      string `json:"Id"`
			Created string `json:"Created"`
		}
		// An image that is gone makes inspect fail while it still
		// describes the others.
		i := bytes.IndexByte(data, '[')
		if i < 0 || json.NewDecoder(bytes.NewReader(data[i:])).Decode(&list) != nil {
			r.images, r.imagesErr = nil, errors.New("docker image inspect: "+failure(data, err))
			return
		}
		for i, img := range list {
			// An image without a date keeps the zero time.
			at, _ := time.Parse(time.RFC3339Nano, img.Created)
			r.images[img.ID] = at
			// Docker answers in the order asked. With nothing missing,
			// the answer in the place of an id is the one for that id,
			// also when the image store names the image otherwise.
			if len(list) == len(ids) {
				r.images[ids[i]] = at
			}
		}
	})
	return r.images, r.imagesErr
}
