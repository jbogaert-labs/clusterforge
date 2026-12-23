package agent

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	gpuA = "GPU-5f6c1d4e-0000-4000-8000-000000000001"
	gpuB = "GPU-5f6c1d4e-0000-4000-8000-000000000002"
	// upscaler is the id of a Docker container.
	upscaler = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

// gpuNode is a machine with one card, as nvidia-smi lists it.
func gpuNode(t *testing.T) *poolNode {
	n := newPoolNode(t)
	n.out["nvidia-smi --query-gpu"] = "0, " + gpuA + ", 54, 37, 4321, 8192, 123.45, 45, NVIDIA GeForce RTX 4060\n"
	n.out["nvidia-smi --query-compute-apps"] = ""
	return n
}

// The card with its numbers and who uses it, on the machine that owns it:
// a guest of a Proxmox host by its number and name, a Docker container by
// its name, and a loose program by its own.
func TestItemGPU(t *testing.T) {
	n := gpuNode(t)
	n.out["nvidia-smi --query-compute-apps"] = gpuA + ", 4200, 1400, python3\n" +
		gpuA + ", 4100, 5300, /usr/local/bin/ollama\n" +
		gpuA + ", 4201, 600, python3\n" +
		gpuA + ", 4300, [N/A], [Not Found]\n" +
		gpuB + ", 4400, 100, other\n"
	writeFile(t, n.root, "proc/4100/cgroup", "0::/lxc/210/ns/system.slice/ollama.service\n")
	writeFile(t, n.root, "etc/pve/lxc/210.conf", "arch: amd64\nhostname: llm\n\n[before-update]\nhostname: old\n")
	writeFile(t, n.root, "proc/4200/cgroup", "0::/system.slice/docker-"+upscaler+".scope\n")
	writeFile(t, n.root, "proc/4201/cgroup", "0::/system.slice/docker-"+upscaler+".scope\n")
	writeFile(t, n.root, "proc/4300/cgroup", "0::/user.slice/user-0.slice/session-3.scope\n")
	writeFile(t, n.root, "proc/4300/comm", "hashcat\n")
	n.out["docker ps -a -q --no-trunc"] = upscaler + "\n"
	n.out["docker inspect"] = `[{"Id":"` + upscaler + `","Name":"/upscaler","State":{"Status":"running","StartedAt":"2026-03-01T10:00:00Z"},"RestartCount":0}]`

	r := n.reader()
	if v := readItem(r, "cf.gpu.discovery"); v.Value != `[{"{#GPUID}":"`+gpuA+`","{#GPUNAME}":"NVIDIA GeForce RTX 4060","{#GPUWHERE}":"machine","{#GPU}":"0"}]` || v.Error != "" {
		t.Errorf("discovery: %+v", v)
	}
	for what, want := range map[string]string{
		"visible": "1", "state": "ok", "temperature": "54", "util": "37",
		"memory.used": "4530896896", "memory.total": "8589934592", "memory.pused": "52.75",
		"power": "123.45", "fan": "45", "processes": "4",
		"users": "CT 210 llm: ollama 5.2 GiB, docker upscaler: python3 2 GiB, hashcat",
	} {
		// By its UUID and by its index.
		for _, id := range []string{gpuA, "0"} {
			if v := readItem(r, "cf.gpu["+id+","+what+"]"); v.Value != want || v.Error != "" {
				t.Errorf("%s of %s: %+v, want %q", what, id, v, want)
			}
		}
	}
	// One request asks nvidia-smi once for the cards and once for the
	// programs, whatever the number of items.
	for _, prefix := range []string{"nvidia-smi --query-gpu", "nvidia-smi --query-compute-apps", "docker inspect"} {
		count := 0
		for _, c := range n.calls {
			if strings.HasPrefix(c, prefix) {
				count++
			}
		}
		if count != 1 {
			t.Errorf("%s ran %d times in one request", prefix, count)
		}
	}

	if v := readItem(n.reader(), "cf.gpu[0]"); !strings.Contains(v.Error, "geef een kaart") {
		t.Errorf("without what: %+v", v)
	}
	if v := readItem(n.reader(), "cf.gpu[,visible]"); !strings.Contains(v.Error, "geef een kaart") {
		t.Errorf("without a card: %+v", v)
	}
}

// Whose a process is, from its control group.
func TestGPUOwner(t *testing.T) {
	n := newPoolNode(t)
	n.out["docker ps -a -q --no-trunc"] = ""
	writeFile(t, n.root, "etc/pve/lxc/210.conf", "hostname: llm\n")
	for i, c := range []struct{ cgroup, want string }{
		// A guest of a Proxmox host, also when Docker runs inside it.
		{"0::/lxc/210/ns/system.slice/ollama.service\n", "CT 210 llm"},
		{"0::/lxc/210/ns/system.slice/docker-" + upscaler + ".scope\n", "CT 210 llm"},
		// A guest without a readable configuration has its number.
		{"0::/lxc/120/ns/init.scope\n", "CT 120"},
		// cgroup v1 has a line per controller.
		{"12:devices:/lxc/120/ns\n1:name=systemd:/lxc/120/ns/system.slice/x.service\n", "CT 120"},
		// The monitor of a guest is not the guest.
		{"0::/lxc.monitor/210\n", ""},
		// A Docker container that is gone by now has its short id.
		{"0::/system.slice/docker-" + upscaler + ".scope\n", "docker 0123456789ab"},
		{"0::/docker/" + upscaler + "\n", "docker 0123456789ab"},
		// A service, also one of a user: the innermost.
		{"0::/system.slice/ollama.service\n", "ollama"},
		{"0::/user.slice/user-1000.slice/user@1000.service/app.slice/render.service\n", "render"},
		// A session or nothing at all.
		{"0::/user.slice/user-0.slice/session-3.scope\n", ""},
		{"", ""},
	} {
		pid := 5000 + i
		if c.cgroup != "" {
			writeFile(t, n.root, "proc/"+strconv.Itoa(pid)+"/cgroup", c.cgroup)
		}
		if got := n.reader().gpuOwner(context.Background(), pid); got != c.want {
			t.Errorf("%q: %q, want %q", c.cgroup, got, c.want)
		}
	}
}

// The list names the largest users and counts the rest; a service named
// after its program is named once.
func TestGPUUsersList(t *testing.T) {
	n := gpuNode(t)
	apps := gpuA + ", 6000, 900, /usr/bin/ollama\n"
	writeFile(t, n.root, "proc/6000/cgroup", "0::/system.slice/ollama.service\n")
	for i, name := range []string{"a", "b", "c", "d", "e", "f"} {
		apps += gpuA + ", " + strconv.Itoa(6001+i) + ", " + strconv.Itoa(100*(i+1)) + ", " + name + "\n"
	}
	n.out["nvidia-smi --query-compute-apps"] = apps
	want := "ollama 900 MiB, f 600 MiB, e 500 MiB, d 400 MiB, c 300 MiB, +2"
	if v := readItem(n.reader(), "cf.gpu[0,users]"); v.Value != want || v.Error != "" {
		t.Errorf("users: %+v, want %q", v, want)
	}
	// Nobody on the card is an empty list, not an error.
	n.out["nvidia-smi --query-compute-apps"] = ""
	r := n.reader()
	if v := readItem(r, "cf.gpu[0,users]"); v.Value != "" || v.Error != "" {
		t.Errorf("no users: %+v", v)
	}
	if v := readItem(r, "cf.gpu[0,processes]"); v.Value != "0" || v.Error != "" {
		t.Errorf("no processes: %+v", v)
	}
}

// A number the card does not report does not apply; it is not an error and
// not a zero.
func TestItemGPUWithoutANumber(t *testing.T) {
	n := gpuNode(t)
	n.out["nvidia-smi --query-gpu"] = "0, " + gpuA + ", 41, [N/A], 100, 16384, [Not Supported], [N/A], Tesla T4\n"
	r := n.reader()
	for _, what := range []string{"util", "power", "fan"} {
		if v := readItem(r, "cf.gpu[0,"+what+"]"); !v.NotApplicable || v.Value != "" {
			t.Errorf("%s: %+v", what, v)
		}
	}
	if v := readItem(r, "cf.gpu[0,temperature]"); v.Value != "41" || v.Error != "" {
		t.Errorf("temperature: %+v", v)
	}
	// A driver without a UUID: the card goes by its index.
	n.out["nvidia-smi --query-gpu"] = "0, [N/A], 41, 5, 100, 16384, 30.00, 20, Old card, with a comma\n"
	r = n.reader()
	if v := readItem(r, "cf.gpu.discovery"); v.Value != `[{"{#GPUID}":"0","{#GPUNAME}":"Old card, with a comma","{#GPUWHERE}":"machine","{#GPU}":"0"}]` {
		t.Errorf("discovery without a UUID: %+v", v)
	}
	if v := readItem(r, "cf.gpu[0,visible]"); v.Value != "1" {
		t.Errorf("visible without a UUID: %+v", v)
	}
	if v := readItem(r, "cf.gpu[0,users]"); !v.NotApplicable {
		t.Errorf("users without a UUID: %+v", v)
	}
}

// A card that went away: not visible, with the reason nvidia-smi gives, and
// without numbers. The discovery is then empty, not an error, so the server
// keeps the card it knew and keeps asking.
func TestItemGPULost(t *testing.T) {
	for name, c := range map[string]struct {
		out   string
		err   error
		state string
	}{
		"the driver of the host and the software of the container differ": {
			"Failed to initialize NVML: Driver/library version mismatch\nNVML library version: 550.90\n", errors.New("exit status 18"),
			"Failed to initialize NVML: Driver/library version mismatch"},
		"no card":            {"No devices were found\n", errors.New("exit status 6"), "No devices were found"},
		"nvidia-smi is gone": {"", &exec.Error{Name: "nvidia-smi", Err: exec.ErrNotFound}, gpuNoTool},
		"nothing said":       {"", errors.New("exit status 255"), "exit status 255"},
		"an empty list":      {"", nil, gpuNotListed},
	} {
		n := newPoolNode(t)
		n.out["nvidia-smi --query-gpu"] = c.out
		if c.err != nil {
			n.err["nvidia-smi --query-gpu"] = c.err
		}
		r := n.reader()
		if v := readItem(r, "cf.gpu.discovery"); v.Value != "[]" || v.Error != "" {
			t.Errorf("%s: discovery %+v", name, v)
		}
		if v := readItem(r, "cf.gpu["+gpuA+",visible]"); v.Value != "0" || v.Error != "" {
			t.Errorf("%s: visible %+v", name, v)
		}
		if v := readItem(r, "cf.gpu["+gpuA+",state]"); v.Value != c.state || v.Error != "" {
			t.Errorf("%s: state %+v, want %q", name, v, c.state)
		}
		for _, what := range []string{"temperature", "memory.used", "users"} {
			if v := readItem(r, "cf.gpu["+gpuA+","+what+"]"); !v.NotApplicable || v.Value != "" {
				t.Errorf("%s: %s %+v", name, what, v)
			}
		}
		if len(n.calls) != 1 {
			t.Errorf("%s: ran %v", name, n.calls)
		}
	}
}

// One of two cards went away: the other keeps its numbers, and the lost
// one says what nvidia-smi said about it.
func TestItemGPUOneOfTwoLost(t *testing.T) {
	n := gpuNode(t)
	n.out["nvidia-smi --query-gpu"] = "Unable to determine the device handle for GPU0000:01:00.0: Unknown Error\n" +
		"0, " + gpuB + ", 60, 99, 8000, 8192, 180.00, 70, NVIDIA GeForce RTX 4060\n"
	n.err["nvidia-smi --query-gpu"] = errors.New("exit status 15")
	r := n.reader()
	if v := readItem(r, "cf.gpu.discovery"); !strings.Contains(v.Value, gpuB) || strings.Contains(v.Value, gpuA) || v.Error != "" {
		t.Errorf("discovery: %+v", v)
	}
	if v := readItem(r, "cf.gpu["+gpuA+",visible]"); v.Value != "0" {
		t.Errorf("the lost card: %+v", v)
	}
	if v := readItem(r, "cf.gpu["+gpuA+",state]"); v.Value != "Unable to determine the device handle for GPU0000:01:00.0: Unknown Error" {
		t.Errorf("state of the lost card: %+v", v)
	}
	if v := readItem(r, "cf.gpu["+gpuB+",visible]"); v.Value != "1" {
		t.Errorf("the other card: %+v", v)
	}
	if v := readItem(r, "cf.gpu["+gpuB+",state]"); v.Value != "ok" {
		t.Errorf("state of the other card: %+v", v)
	}
	if v := readItem(r, "cf.gpu["+gpuB+",temperature]"); v.Value != "60" || v.Error != "" {
		t.Errorf("temperature of the other card: %+v", v)
	}
}

// A container that borrows the card sees it and says so; who else uses it
// is for the host to tell.
func TestItemGPUInContainer(t *testing.T) {
	n := gpuNode(t)
	writeFile(t, n.root, "run/systemd/container", "lxc\n")
	r := n.reader()
	if v := readItem(r, "cf.gpu.discovery"); !strings.Contains(v.Value, `"{#GPUWHERE}":"container"`) || v.Error != "" {
		t.Errorf("discovery: %+v", v)
	}
	if v := readItem(r, "cf.gpu[0,visible]"); v.Value != "1" {
		t.Errorf("visible: %+v", v)
	}
	if v := readItem(r, "cf.gpu[0,temperature]"); v.Value != "54" {
		t.Errorf("temperature: %+v", v)
	}
	for _, what := range []string{"users", "processes"} {
		if v := readItem(r, "cf.gpu[0,"+what+"]"); !v.NotApplicable {
			t.Errorf("%s in a container: %+v", what, v)
		}
	}
	if len(n.calls) != 1 {
		t.Errorf("a container ran %v", n.calls)
	}
}

// An nvidia-smi that hangs in the driver does not hold up the request and
// is not started again while it waits: the card then counts as not visible.
func TestItemGPUHangs(t *testing.T) {
	old := gpuWait
	gpuWait = 50 * time.Millisecond
	defer func() { gpuWait = old }()
	n := newPoolNode(t)
	release := make(chan struct{})
	started := 0
	var mu sync.Mutex
	read := func(key string) string {
		r := n.reader()
		r.exec = func(context.Context, string, ...string) ([]byte, error) {
			mu.Lock()
			started++
			mu.Unlock()
			<-release
			return nil, errors.New("killed")
		}
		begin := time.Now()
		v := readItem(r, key)
		if d := time.Since(begin); d > 2*time.Second {
			t.Errorf("%s took %v", key, d)
		}
		if v.Error != "" {
			t.Errorf("%s: %+v", key, v)
		}
		return v.Value
	}
	if v := read("cf.gpu[0,state]"); v != gpuNoAnswer {
		t.Errorf("first request: %q", v)
	}
	if v := read("cf.gpu[0,visible]"); v != "0" {
		t.Errorf("second request: %q", v)
	}
	if v := read("cf.gpu.discovery"); v != "[]" {
		t.Errorf("discovery: %q", v)
	}
	mu.Lock()
	if started != 1 {
		t.Errorf("nvidia-smi was started %d times", started)
	}
	mu.Unlock()
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		poolCalls.Lock()
		busy := len(poolCalls.run)
		poolCalls.Unlock()
		if busy == 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
}
