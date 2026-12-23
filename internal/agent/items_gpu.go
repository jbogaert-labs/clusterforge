package agent

import (
	"context"
	"errors"
	"math"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Items for the graphics cards of this node, as nvidia-smi reports them. A
// card is often shared: the host owns it and lends it to containers, so one
// place has to say who uses it, and every place whether it is still there.
//
//	cf.gpu.discovery            the cards: {#GPUID} (the UUID), {#GPU} (the
//	                            index), {#GPUNAME}, and {#GPUWHERE}: machine,
//	                            or container when this node borrows the card
//	cf.gpu[<gpu>,visible]       1 while this node sees the card, else 0
//	cf.gpu[<gpu>,state]         ok, or what nvidia-smi says is wrong
//	cf.gpu[<gpu>,temperature]   degrees Celsius
//	cf.gpu[<gpu>,util]          load in percent
//	cf.gpu[<gpu>,memory.used]   memory in use in bytes
//	cf.gpu[<gpu>,memory.total]  memory of the card in bytes
//	cf.gpu[<gpu>,memory.pused]  memory in use in percent
//	cf.gpu[<gpu>,power]         power the card draws in watt
//	cf.gpu[<gpu>,fan]           fan speed in percent
//	cf.gpu[<gpu>,processes]     programs that compute on the card
//	cf.gpu[<gpu>,users]         whose they are, with the memory they hold
//
// <gpu> is the UUID of the card (GPU-...), which never changes, or its index
// (0), which can change when a card is added or lost. Only NVIDIA cards: the
// other makes have no tool that answers all of this.
//
// A card this node does not see answers visible 0, and its numbers do not
// apply. The server keeps asking for a card it discovered before: that is
// how a card that went away is noticed.

func init() {
	nativeItems["cf.gpu.discovery"] = itemGPUDiscovery
	nativeItems["cf.gpu"] = itemGPU
}

// gpuWait is how long nvidia-smi gets. A card that fell off the bus can
// leave it waiting in the driver.
var gpuWait = 8 * time.Second

const (
	// gpuUsersMax is how many users the list names.
	gpuUsersMax = 5
	// gpuNameMax is how long the name of a program in the list may be.
	gpuNameMax = 40
)

// What a card that is not there says in its state, when nvidia-smi gives no
// reason of its own. Values, not messages: they read the same in every
// language, as the lines of nvidia-smi do.
const (
	gpuOK        = "ok"
	gpuNoTool    = "nvidia-smi not found"
	gpuNoAnswer  = "nvidia-smi does not answer"
	gpuNotListed = "not listed by nvidia-smi"
)

// The fields one run of nvidia-smi gives per card and per program. The
// name comes last: it is the only field that can hold a comma.
var (
	gpuCardQuery = []string{"--query-gpu=index,uuid,temperature.gpu,utilization.gpu,memory.used,memory.total,power.draw,fan.speed,name", "--format=csv,noheader,nounits"}
	gpuAppQuery  = []string{"--query-compute-apps=gpu_uuid,pid,used_memory,process_name", "--format=csv,noheader,nounits"}
)

var gpuWhats = []string{"visible", "state", "temperature", "util", "memory.used", "memory.total", "memory.pused", "power", "fan", "processes", "users"}

// gpuCard is one card as nvidia-smi lists it. A number the card does not
// report is NaN; memory is in MiB.
type gpuCard struct {
	index, uuid, name                                string
	temperature, util, memUsed, memTotal, power, fan float64
}

// id is what the server asks the card by: its UUID, or its index when the
// driver gives none.
func (c gpuCard) id() string {
	if c.uuid != "" {
		return c.uuid
	}
	return c.index
}

// gpuProcess is one program that computes on a card.
type gpuProcess struct {
	// card is the UUID of the card.
	card string
	pid  int
	name string
	// memory is what it holds on the card in bytes; 0 when the driver does
	// not say.
	memory uint64
}

// gpuNumber reads a field of nvidia-smi. A field the card does not report
// ([N/A], [Not Supported]) is NaN.
func gpuNumber(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(f, 0) || f < 0 {
		return math.NaN()
	}
	return f
}

// gpuFields splits a line of nvidia-smi in n fields; ok is false for a line
// that is not one, such as a message.
func gpuFields(line string, n int) ([]string, bool) {
	f := strings.SplitN(line, ",", n)
	if len(f) != n {
		return nil, false
	}
	for i := range f {
		f[i] = strings.TrimSpace(f[i])
	}
	return f, true
}

func parseGPUCard(line string) (gpuCard, bool) {
	f, ok := gpuFields(line, 9)
	if !ok {
		return gpuCard{}, false
	}
	if _, err := strconv.Atoi(f[0]); err != nil {
		return gpuCard{}, false
	}
	c := gpuCard{index: f[0], uuid: f[1], name: f[8],
		temperature: gpuNumber(f[2]), util: gpuNumber(f[3]), memUsed: gpuNumber(f[4]),
		memTotal: gpuNumber(f[5]), power: gpuNumber(f[6]), fan: gpuNumber(f[7])}
	// A driver that knows no UUID writes [N/A].
	if strings.HasPrefix(c.uuid, "[") || c.uuid == "N/A" {
		c.uuid = ""
	}
	return c, true
}

func parseGPUProcess(line string) (gpuProcess, bool) {
	f, ok := gpuFields(line, 4)
	if !ok {
		return gpuProcess{}, false
	}
	pid, err := strconv.Atoi(f[1])
	if err != nil || pid <= 0 {
		return gpuProcess{}, false
	}
	p := gpuProcess{card: f[0], pid: pid, name: f[3]}
	if mib := gpuNumber(f[2]); !math.IsNaN(mib) {
		p.memory = uint64(mib) << 20
	}
	return p, true
}

// gpuRun runs nvidia-smi and gives its lines, with why it failed: one of
// the values above, or "" when it only said so in its output.
func (r *itemReader) gpuRun(ctx context.Context, args []string) (lines []string, why string) {
	out, err := r.poolExec(ctx, gpuWait, "nvidia-smi", args...)
	var silent commandSilent
	switch {
	case missing(err):
		return nil, gpuNoTool
	case errors.As(err, &silent):
		return nil, gpuNoAnswer
	}
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if err != nil && len(lines) == 0 {
		why = failure(nil, err)
	}
	return lines, why
}

// gpuCards lists the cards this node sees, once per request, and what
// nvidia-smi said about the ones it does not list: "" when it said nothing.
func (r *itemReader) gpuCards(ctx context.Context) ([]gpuCard, string) {
	r.gpuOnce.Do(func() {
		lines, why := r.gpuRun(ctx, gpuCardQuery)
		for _, line := range lines {
			if c, ok := parseGPUCard(line); ok {
				r.gpus = append(r.gpus, c)
			} else if why == "" {
				// The first line that is not a card is the reason.
				why = failure([]byte(line), nil)
			}
		}
		r.gpuWhy = why
	})
	return r.gpus, r.gpuWhy
}

// gpuProcesses lists the programs that compute on the cards, once per
// request. Only the machine that owns a card knows them: a container sees
// the card, not what the others run on it.
func (r *itemReader) gpuProcesses(ctx context.Context) ([]gpuProcess, error) {
	r.gpuProcOnce.Do(func() {
		if r.inContainer() {
			r.gpuProcErr = itemNotApplicable("in een container is niet te zien wie de kaart gebruikt: dat weet de host")
			return
		}
		lines, why := r.gpuRun(ctx, gpuAppQuery)
		for _, line := range lines {
			if p, ok := parseGPUProcess(line); ok {
				r.gpuProcs = append(r.gpuProcs, p)
			} else if why == "" {
				why = failure([]byte(line), nil)
			}
		}
		if why != "" && len(r.gpuProcs) == 0 {
			r.gpuProcErr = errors.New("nvidia-smi: " + why)
		}
	})
	return r.gpuProcs, r.gpuProcErr
}

func itemGPUDiscovery(ctx context.Context, r *itemReader, _ []string) (string, error) {
	// Nothing visible is an empty list, not an error: the server then keeps
	// the cards it knew for a while, and keeps asking for them.
	cards, _ := r.gpuCards(ctx)
	where := "machine"
	if len(cards) > 0 && r.inContainer() {
		where = "container"
	}
	rows := []map[string]string{}
	for _, c := range cards {
		rows = append(rows, map[string]string{"{#GPUID}": c.id(), "{#GPU}": c.index, "{#GPUNAME}": c.name, "{#GPUWHERE}": where})
	}
	return lldJSON(rows)
}

func itemGPU(ctx context.Context, r *itemReader, p []string) (string, error) {
	id, what := param(p, 0), param(p, 1)
	if id == "" || !slices.Contains(gpuWhats, what) {
		return "", errors.New("geef een kaart en kies visible, state, temperature, util, memory.used, memory.total, memory.pused, power, fan, processes of users: cf.gpu[0,temperature]")
	}
	cards, why := r.gpuCards(ctx)
	i := slices.IndexFunc(cards, func(c gpuCard) bool { return c.uuid == id || c.index == id })
	switch what {
	case "visible":
		if i < 0 {
			return "0", nil
		}
		return "1", nil
	case "state":
		switch {
		case i >= 0:
			return gpuOK, nil
		case why != "":
			return why, nil
		}
		return gpuNotListed, nil
	}
	if i < 0 {
		return "", itemNotApplicable("de node ziet deze kaart nu niet")
	}
	c := cards[i]
	num := func(f float64, decimals int) (string, error) {
		if math.IsNaN(f) {
			return "", itemNotApplicable("de kaart meldt dit niet")
		}
		return strconv.FormatFloat(f, 'f', decimals, 64), nil
	}
	size := func(mib float64) (string, error) {
		if math.IsNaN(mib) {
			return num(mib, 0)
		}
		return strconv.FormatUint(uint64(mib)<<20, 10), nil
	}
	switch what {
	case "temperature":
		return num(c.temperature, 0)
	case "util":
		return num(c.util, 0)
	case "memory.used":
		return size(c.memUsed)
	case "memory.total":
		return size(c.memTotal)
	case "memory.pused":
		if c.memTotal == 0 {
			return num(math.NaN(), 0)
		}
		return num(100*c.memUsed/c.memTotal, 2)
	case "power":
		return num(c.power, 2)
	case "fan":
		return num(c.fan, 0)
	}
	all, err := r.gpuProcesses(ctx)
	if err != nil {
		return "", err
	}
	// The programs name their card by its UUID.
	if c.uuid == "" {
		return num(math.NaN(), 0)
	}
	var procs []gpuProcess
	for _, x := range all {
		if x.card == c.uuid {
			procs = append(procs, x)
		}
	}
	if what == "processes" {
		return strconv.Itoa(len(procs)), nil
	}
	return r.gpuUsers(ctx, procs), nil
}

// gpuUsers names who computes on a card: per owner and program the memory
// they hold together, the largest first.
//
//	CT 210 llm: ollama 5.2 GiB, docker upscaler: python3 1.4 GiB
func (r *itemReader) gpuUsers(ctx context.Context, procs []gpuProcess) string {
	type user struct {
		name   string
		memory uint64
	}
	var users []user
	at := map[string]int{}
	for _, p := range procs {
		name := r.gpuProgram(p)
		// A service is often named after its program: once is enough.
		if owner := r.gpuOwner(ctx, p.pid); owner != "" && owner != name {
			name = owner + ": " + name
		}
		i, ok := at[name]
		if !ok {
			i = len(users)
			at[name] = i
			users = append(users, user{name: name})
		}
		users[i].memory += p.memory
	}
	sort.SliceStable(users, func(a, b int) bool {
		if users[a].memory != users[b].memory {
			return users[a].memory > users[b].memory
		}
		return users[a].name < users[b].name
	})
	var out []string
	for i, u := range users {
		if i == gpuUsersMax {
			out = append(out, "+"+strconv.Itoa(len(users)-i))
			break
		}
		if u.memory > 0 {
			u.name += " " + poolBytes(u.memory)
		}
		out = append(out, u.name)
	}
	return strings.Join(out, ", ")
}

// gpuProgram is the short name of a program: the last part of its path.
// The driver does not always know the name; the kernel then does.
func (r *itemReader) gpuProgram(p gpuProcess) string {
	name := p.name
	if name == "" || strings.HasPrefix(name, "[") {
		b, _ := os.ReadFile(r.path("/proc/" + strconv.Itoa(p.pid) + "/comm"))
		name = strings.TrimSpace(string(b))
	}
	if name == "" {
		return "pid " + strconv.Itoa(p.pid)
	}
	name = path.Base(name)
	if len(name) > gpuNameMax {
		name = strings.ToValidUTF8(name[:gpuNameMax], "")
	}
	return name
}

// Whose a process is, as its control group says. On a Proxmox host the
// group of a guest is lxc/<id>; Docker names its groups after the container
// and systemd after the service.
var (
	gpuGuestRe  = regexp.MustCompile(`(?m)(?:^|/)lxc/(\d+)(?:/|$)`)
	gpuDockerRe = regexp.MustCompile(`docker[-/]([0-9a-f]{64})`)
	gpuUnitRe   = regexp.MustCompile(`(?m)([^/\n]+)\.service(?:/|$)`)
)

// gpuOwner names whose a process is: the guest it runs in, its Docker
// container or its service. "" is a loose process, which has only its own
// name.
func (r *itemReader) gpuOwner(ctx context.Context, pid int) string {
	b, err := os.ReadFile(r.path("/proc/" + strconv.Itoa(pid) + "/cgroup"))
	if err != nil {
		return ""
	}
	// Every line is hierarchy:controllers:path; cgroup v2 has one line.
	var groups []string
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.SplitN(line, ":", 3); len(f) == 3 {
			groups = append(groups, f[2])
		}
	}
	all := strings.Join(groups, "\n")
	// The guest first: what runs inside it is its own business.
	if m := gpuGuestRe.FindStringSubmatch(all); m != nil {
		return strings.TrimSpace("CT " + m[1] + " " + r.guestName(m[1]))
	}
	if m := gpuDockerRe.FindStringSubmatch(all); m != nil {
		cs, _ := r.containers(ctx)
		for _, c := range cs {
			if c.ID == m[1] {
				return "docker " + strings.TrimPrefix(c.Name, "/")
			}
		}
		return "docker " + m[1][:12]
	}
	if m := gpuUnitRe.FindAllStringSubmatch(all, -1); len(m) > 0 {
		// The last one is the service itself; the ones before hold it.
		return m[len(m)-1][1]
	}
	return ""
}

// guestName reads the name of a container from its configuration on a
// Proxmox host. The sections after the first are its snapshots.
func (r *itemReader) guestName(id string) string {
	b, err := os.ReadFile(r.path("/etc/pve/lxc/" + id + ".conf"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "[") {
			break
		}
		if v, ok := strings.CutPrefix(line, "hostname:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
