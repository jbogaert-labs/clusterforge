package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Items for the health of the Docker containers on this node. A container
// can run while its own health check fails, or start again and again; the
// service and the project then still look fine.
//
//	cf.docker.health[unhealthy]        running containers whose health check fails
//	cf.docker.health[unhealthy.list]   their names
//	cf.docker.health[restarting]       containers Docker is starting again
//	cf.docker.health[restarting.list]  those, and the ones that started again
//	                                   in the last quarter, with how often
//	cf.docker.health[restarts]         automatic restarts of all containers,
//	                                   counted since they were made
//	cf.docker.answers                  1 when Docker answers, 0 when it does not
//
// On a node without Docker the items do not apply.

func init() {
	nativeItems["cf.docker.health"] = itemDockerHealth
	nativeItems["cf.docker.answers"] = itemDockerAnswers
}

const (
	// dockerRestartRecent is how long after its last start a container that
	// was started again counts as restarting.
	dockerRestartRecent = 15 * time.Minute
	// dockerListMax is how many names a list gives.
	dockerListMax = 10
)

// containerHealth is what the items read from docker inspect.
type containerHealth struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
	// Image is the id of the image the container was made from.
	Image string `json:"Image"`
	State struct {
		Status    string    `json:"Status"`
		StartedAt time.Time `json:"StartedAt"`
		ExitCode  int       `json:"ExitCode"`
		OOMKilled bool      `json:"OOMKilled"`
		Health    *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	RestartCount int `json:"RestartCount"`
	Config       struct {
		// Image is the image as it was asked for: postgres:16.
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		AutoRemove bool `json:"AutoRemove"`
	} `json:"HostConfig"`
}

// containers lists the containers of this node, once per request.
func (r *itemReader) containers(ctx context.Context) ([]containerHealth, error) {
	r.dockerOnce.Do(func() {
		ids, err := r.exec(ctx, "docker", "ps", "-a", "-q", "--no-trunc")
		if err != nil {
			if errors.Is(err, exec.ErrNotFound) || strings.Contains(err.Error(), "executable file not found") {
				r.dockerErr = itemNotApplicable("geen Docker op deze node")
			} else {
				r.dockerErr = errors.New("Docker antwoordt niet: " + failure(ids, err))
			}
			return
		}
		list := strings.Fields(string(ids))
		if len(list) == 0 {
			return
		}
		data, err := r.exec(ctx, "docker", append([]string{"inspect"}, list...)...)
		// A container that went away between the two commands makes
		// inspect fail while it still describes the others.
		i := bytes.IndexByte(data, '[')
		if i < 0 || json.NewDecoder(bytes.NewReader(data[i:])).Decode(&r.docker) != nil {
			r.docker, r.dockerErr = nil, errors.New("docker inspect: "+failure(data, err))
		}
	})
	return r.docker, r.dockerErr
}

// failure gives the first line of the output of a failed command, or the
// error when it printed nothing.
func failure(out []byte, err error) string {
	line := firstLine(string(out))
	if line == "" && err != nil {
		line = err.Error()
	}
	if len(line) > 200 {
		line = line[:200]
	}
	return line
}

// itemDockerAnswers says whether Docker on this node answers: 1 when it
// lists its containers, 0 when it is installed and does not. Every other
// item about Docker is an error then, and an error is no value a rule can
// read: nothing would say that the containers of the node are not watched.
//
// The item does not apply on a node without Docker, on one that only has
// the client (it talks to a Docker elsewhere, or the engine was removed
// and its client stayed), nor on one where Docker is switched off on
// purpose: the service is disabled or masked.
func itemDockerAnswers(ctx context.Context, r *itemReader, _ []string) (string, error) {
	_, err := r.containers(ctx)
	var na itemNotApplicable
	switch {
	case err == nil:
		return "1", nil
	case errors.As(err, &na):
		return "", err
	}
	if _, err := r.exec(ctx, "dockerd", "--version"); err != nil && notInstalled(err) {
		return "", itemNotApplicable("alleen de client van Docker staat op deze node, niet Docker zelf")
	}
	// is-enabled prints the state and fails for one that is not enabled.
	out, _ := r.exec(ctx, "systemctl", "is-enabled", "docker.service")
	if state := firstLine(string(out)); state == "disabled" || state == "masked" {
		return "", itemNotApplicable("Docker staat uit op deze node (de dienst is " + state + ")")
	}
	return "0", nil
}

func itemDockerHealth(ctx context.Context, r *itemReader, p []string) (string, error) {
	what := param(p, 0)
	if !slices.Contains([]string{"unhealthy", "unhealthy.list", "restarting", "restarting.list", "restarts"}, what) {
		return "", errors.New("kies unhealthy, unhealthy.list, restarting, restarting.list of restarts: cf.docker.health[unhealthy]")
	}
	cs, err := r.containers(ctx)
	if err != nil {
		return "", err
	}
	var names []string
	count, restarts := 0, 0
	for _, c := range cs {
		name := strings.TrimPrefix(c.Name, "/")
		restarts += c.RestartCount
		switch what {
		case "unhealthy", "unhealthy.list":
			// A stopped container keeps its last health status.
			if c.State.Status == "running" && c.State.Health != nil && c.State.Health.Status == "unhealthy" {
				count++
				names = append(names, name)
			}
		case "restarting", "restarting.list":
			loop := c.State.Status == "restarting"
			if loop {
				count++
			}
			// Between two attempts the container runs for a moment: one
			// that Docker started again a short while ago counts for the
			// list as well.
			if loop || (c.RestartCount > 0 && c.State.Status == "running" && r.now().Sub(c.State.StartedAt) < dockerRestartRecent) {
				names = append(names, name+" ("+strconv.Itoa(c.RestartCount)+"×)")
			}
		}
	}
	switch what {
	case "restarts":
		return strconv.Itoa(restarts), nil
	case "unhealthy", "restarting":
		return strconv.Itoa(count), nil
	}
	sort.Strings(names)
	if extra := len(names) - dockerListMax; extra > 0 {
		names = append(names[:dockerListMax], "+"+strconv.Itoa(extra))
	}
	return strings.Join(names, ", "), nil
}
