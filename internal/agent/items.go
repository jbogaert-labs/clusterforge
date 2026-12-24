package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Monitoring items (monitoring plan step 16). The server asks for a batch
// of Zabbix agent keys. The agent answers the native keys it knows itself
// and runs the UserParameters configured for the Zabbix agent on this node,
// as the zabbix user, so existing templates keep working once Zabbix is
// gone. system.run is never supported, whatever the Zabbix configuration
// says. Nothing here writes to the node.

// itemOutputMax bounds a value; Zabbix itself allows more, but nothing
// ClusterForge stores needs it.
const itemOutputMax = 64 << 10

// itemWorkers is how many keys of one batch are read at the same time.
const itemWorkers = 4

// userParamFiles and userParamDirs are the Zabbix agent configurations
// read for UserParameters.
var userParamFiles = []string{
	"/etc/zabbix/zabbix_agent2.conf",
	"/etc/zabbix/zabbix_agentd.conf",
}

var userParamDirs = []string{
	"/etc/zabbix/zabbix_agent2.d",
	"/etc/zabbix/zabbix_agentd.d",
	"/etc/zabbix/zabbix_agentd.conf.d",
}

// unsafeParamChars are refused in UserParameter arguments, as the Zabbix
// agent does with UnsafeUserParameters=0.
const unsafeParamChars = "\\'\"`*?[]{}~$!&;()<>|#@\n"

func (a *Agent) onItems(m *nats.Msg) {
	go func() {
		res := a.handleItems(m.Data)
		data, err := envelope(protocol.TypeItemsResult, res)
		if err != nil {
			return
		}
		if err := m.Respond(data); err != nil {
			a.Log.Warn("antwoord op itemverzoek sturen mislukt", "err", err)
		}
	}()
}

func (a *Agent) handleItems(data []byte) protocol.ItemsResponse {
	var env protocol.Envelope
	var req protocol.ItemsRequest
	if err := json.Unmarshal(data, &env); err != nil || env.Type != protocol.TypeItemsRequest {
		return protocol.ItemsResponse{Error: "ongeldig itemverzoek"}
	}
	if err := json.Unmarshal(env.Body, &req); err != nil {
		return protocol.ItemsResponse{Error: "ongeldig itemverzoek"}
	}
	if len(req.Items) > protocol.MaxItemsPerRequest {
		return protocol.ItemsResponse{Error: "te veel items in één verzoek"}
	}
	if !req.Deadline.IsZero() && time.Now().After(req.Deadline) {
		return protocol.ItemsResponse{Error: "itemverzoek verlopen; klopt de klok van deze node?"}
	}
	timeout := protocol.ItemsRequestTimeout - 2*time.Second
	for _, q := range req.Items {
		if q.Script != nil {
			// A script may run longer than a batch of plain keys.
			timeout = time.Duration(protocol.MaxScriptTimeout+10) * time.Second
			break
		}
	}
	if !req.Deadline.IsZero() {
		if d := time.Until(req.Deadline) - time.Second; d < timeout {
			timeout = d
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	r := &itemReader{root: a.Root, version: a.Version, run: runArgvEnv, exec: a.exec, now: time.Now, seaweed: &a.seaweedTrip,
		psql: a.psql, dbUnits: a.dbUnits, patroniGet: a.patroniGet,
		execLong: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return a.execTimeout(ctx, roundTripMax, name, args...)
		}}
	return protocol.ItemsResponse{Results: r.readAll(ctx, req.Items)}
}

// itemReader answers item keys. The fields are replaced in tests.
type itemReader struct {
	// root is the filesystem root; empty is "/".
	root    string
	version string
	// run runs a UserParameter as a user (runArgvEnv).
	run func(ctx context.Context, user string, argv, env []string, out io.Writer) (int, error)
	// execLong is exec for the round trip, which may take minutes.
	execLong func(ctx context.Context, name string, args ...string) ([]byte, error)
	// exec runs a system command (systemctl show).
	exec func(ctx context.Context, name string, args ...string) ([]byte, error)
	now  func() time.Time
	// mono reads the monotonic clock of the kernel; nil is monotonicNow.
	mono func() (time.Duration, error)
	// dial checks a TCP port; nil is net.Dialer.
	dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// runIn runs a script item with its program on stdin; nil is
	// runArgvEnvIn. lookPath finds an interpreter; nil is exec.LookPath.
	runIn    func(ctx context.Context, user string, argv, env []string, stdin io.Reader, out io.Writer) (int, error)
	lookPath func(string) (string, error)
	// ensureUser makes the script user when it is missing and reports
	// whether it is there; nil is ensureScriptUser.
	ensureUser func() bool

	// seaweed keeps the last round trip through the storage between
	// requests.
	seaweed *roundTrip
	// psql runs a fixed query on the PostgreSQL of this node, dbUnits lists
	// the units of its databases and patroniGet asks the REST API of
	// Patroni. nil is a node where the items for them do not apply.
	psql       func(ctx context.Context, db, query string) ([][]string, error)
	dbUnits    func(ctx context.Context) ([]UnitInfo, error)
	patroniGet func(ctx context.Context, path string, timeout time.Duration) (int, []byte, error)

	once   sync.Once
	params []userParam
	runAs  string

	// docker holds the containers of this node for the items of one
	// request (items_docker.go).
	dockerOnce sync.Once
	docker     []containerHealth
	dockerErr  error
	// images holds when the images of those containers were built
	// (items_docker_container.go).
	imagesOnce sync.Once
	images     map[string]time.Time
	imagesErr  error

	// pools holds the storage pools of this node for the items of one
	// request, and poolLVs the logical volumes they were read from
	// (items_pool.go).
	poolOnce sync.Once
	pools    []storagePool
	poolLVs  []thinLV
	poolErr  error
	// poolSets holds the datasets per ZFS pool and poolStatus what zpool
	// status says about it, each read once per request.
	poolMu     sync.Mutex
	poolSets   map[string]*zfsRead
	poolStatus map[string]*zpoolRead

	// gpus holds the graphics cards this node sees for the items of one
	// request, gpuWhy what nvidia-smi said about the ones it does not list,
	// and gpuProcs the programs that compute on them (items_gpu.go).
	gpuOnce     sync.Once
	gpus        []gpuCard
	gpuWhy      string
	gpuProcOnce sync.Once
	gpuProcs    []gpuProcess
	gpuProcErr  error
}

// userParam is one UserParameter line.
type userParam struct {
	name     string // key without [*]
	full     string // the key as written, for a key without [*]
	flexible bool
	command  string
}

func (r *itemReader) path(p string) string {
	if r.root == "" {
		return p
	}
	return filepath.Join(r.root, p)
}

func (r *itemReader) readAll(ctx context.Context, items []protocol.ItemQuery) []protocol.ItemValue {
	out := make([]protocol.ItemValue, len(items))
	var wg sync.WaitGroup
	sem := make(chan struct{}, itemWorkers)
	for i, q := range items {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, q protocol.ItemQuery) {
			defer wg.Done()
			defer func() { <-sem }()
			v, err := r.read(ctx, q)
			out[i] = protocol.ItemValue{Key: q.Key, Value: v}
			if err != nil {
				out[i].Error = err.Error()
				var na itemNotApplicable
				out[i].NotApplicable = errors.As(err, &na)
			}
		}(i, q)
	}
	wg.Wait()
	return out
}

var errItemUnsupported = errors.New("item wordt niet ondersteund")

func (r *itemReader) read(ctx context.Context, q protocol.ItemQuery) (string, error) {
	if ctx.Err() != nil {
		return "", errors.New("geen tijd meer voor dit item")
	}
	name, p := protocol.ParseItemKey(q.Key)
	if name == "system.run" {
		return "", errors.New("system.run is uitgeschakeld in ClusterForge")
	}
	if name == protocol.ScriptItemKey {
		return r.runScript(ctx, q.Script)
	}
	if f, ok := nativeItems[name]; ok {
		return f(ctx, r, p)
	}
	if up, ok := r.userParam(q.Key, name); ok {
		return r.runUserParam(ctx, up, p, q.Timeout)
	}
	return "", errItemUnsupported
}

// --- UserParameters ---------------------------------------------------------------

func (r *itemReader) loadParams() {
	r.once.Do(func() {
		files := []string{}
		for _, f := range userParamFiles {
			files = append(files, r.path(f))
		}
		for _, d := range userParamDirs {
			m, _ := filepath.Glob(filepath.Join(r.path(d), "*.conf"))
			sort.Strings(m)
			files = append(files, m...)
		}
		for _, f := range files {
			r.params = append(r.params, parseUserParams(f)...)
		}
		// As the Zabbix agent would: the zabbix user, else nobody.
		r.runAs = "nobody"
		if _, err := r.lookupUID("zabbix"); err == nil {
			r.runAs = "zabbix"
		}
	})
}

// parseUserParams reads the UserParameter lines of one configuration file.
func parseUserParams(file string) []userParam {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var out []userParam
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		rest, ok := strings.CutPrefix(line, "UserParameter=")
		if !ok {
			continue
		}
		key, cmd, ok := strings.Cut(rest, ",")
		key = strings.TrimSpace(key)
		if !ok || key == "" || strings.TrimSpace(cmd) == "" {
			continue
		}
		up := userParam{full: key, command: cmd}
		if n, found := strings.CutSuffix(key, "[*]"); found {
			up.name, up.flexible = n, true
		} else {
			up.name, _ = protocol.ParseItemKey(key)
		}
		out = append(out, up)
	}
	return out
}

// userParam finds the UserParameter for a key: an exact key first, then a
// flexible one with [*]. The first definition wins, as in Zabbix (which
// refuses duplicates).
func (r *itemReader) userParam(key, name string) (userParam, bool) {
	r.loadParams()
	for _, up := range r.params {
		if !up.flexible && up.full == key {
			return up, true
		}
	}
	for _, up := range r.params {
		if up.flexible && up.name == name {
			return up, true
		}
	}
	return userParam{}, false
}

// expandUserParam fills $1..$9 in a flexible UserParameter; $0 is the
// command itself, $$ a dollar sign.
func expandUserParam(up userParam, p []string) (string, error) {
	if !up.flexible {
		return up.command, nil
	}
	for _, v := range p {
		if strings.ContainsAny(v, unsafeParamChars) {
			return "", errors.New("parameter bevat tekens die niet mogen (UnsafeUserParameters)")
		}
	}
	var b strings.Builder
	cmd := up.command
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if c != '$' || i+1 >= len(cmd) {
			b.WriteByte(c)
			continue
		}
		n := cmd[i+1]
		switch {
		case n == '$':
			b.WriteByte('$')
			i++
		case n == '0':
			b.WriteString(up.command)
			i++
		case n >= '1' && n <= '9':
			if k := int(n - '1'); k < len(p) {
				b.WriteString(p[k])
			}
			i++
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}

func (r *itemReader) runUserParam(ctx context.Context, up userParam, p []string, timeout int) (string, error) {
	cmd, err := expandUserParam(up, p)
	if err != nil {
		return "", err
	}
	if timeout <= 0 {
		timeout = 3
	}
	timeout = min(timeout, 30)
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	var out limitedBuffer
	out.max = itemOutputMax
	code, err := r.run(ctx, r.runAs, []string{"/bin/sh", "-c", cmd}, nil, &out)
	if ctx.Err() != nil {
		return "", fmt.Errorf("geen antwoord binnen %d s", timeout)
	}
	if err != nil {
		return "", err
	}
	v := strings.TrimRight(out.String(), " \t\r\n")
	if code != 0 && v == "" {
		return "", fmt.Errorf("commando stopte met code %d", code)
	}
	return v, nil
}

// limitedBuffer keeps the first max bytes written to it.
type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if room := l.max - l.buf.Len(); room > 0 {
		l.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// --- native keys ------------------------------------------------------------------------

type nativeItem func(ctx context.Context, r *itemReader, p []string) (string, error)

var nativeItems map[string]nativeItem

func init() {
	nativeItems = map[string]nativeItem{
		"agent.ping":     func(context.Context, *itemReader, []string) (string, error) { return "1", nil },
		"agent.version":  func(_ context.Context, r *itemReader, _ []string) (string, error) { return r.version, nil },
		"agent.hostname": itemHostname,
		"system.hostname": func(ctx context.Context, r *itemReader, p []string) (string, error) {
			return itemHostname(ctx, r, p)
		},
		"system.uname":      itemUname,
		"system.uptime":     itemUptime,
		"system.boottime":   itemBoottime,
		"system.localtime":  itemLocaltime,
		"system.sw.os":      itemOS,
		"system.sw.arch":    func(context.Context, *itemReader, []string) (string, error) { return runtime.GOARCH, nil },
		"kernel.maxfiles":   procFile("/proc/sys/fs/file-max"),
		"kernel.maxproc":    procFile("/proc/sys/kernel/pid_max"),
		"kernel.openfiles":  itemOpenFiles,
		"proc.num":          itemProcNum,
		"net.tcp.listen":    itemListen("tcp", "0A"),
		"net.udp.listen":    itemListen("udp", "07"),
		"net.tcp.port":      itemTCPPort,
		"vfs.file.exists":   itemFileExists,
		"vfs.file.size":     itemFileSize,
		"vfs.file.time":     itemFileTime,
		"vfs.file.contents": itemFileContents,
		"vfs.file.regexp":   itemFileRegexp,
		"systemd.unit.info": itemUnitInfo,
	}
}

func itemHostname(_ context.Context, r *itemReader, _ []string) (string, error) {
	if b, err := os.ReadFile(r.path("/etc/hostname")); err == nil && strings.TrimSpace(string(b)) != "" {
		return strings.TrimSpace(string(b)), nil
	}
	return os.Hostname()
}

func (r *itemReader) readTrim(p string) (string, error) {
	b, err := os.ReadFile(r.path(p))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func procFile(p string) nativeItem {
	return func(_ context.Context, r *itemReader, _ []string) (string, error) {
		return r.readTrim(p)
	}
}

func itemUname(ctx context.Context, r *itemReader, _ []string) (string, error) {
	host, _ := itemHostname(ctx, r, nil)
	rel, _ := r.readTrim("/proc/sys/kernel/osrelease")
	ver, _ := r.readTrim("/proc/sys/kernel/version")
	return strings.Join([]string{"Linux", host, rel, ver, runtime.GOARCH}, " "), nil
}

func (r *itemReader) uptime() (float64, error) {
	s, err := r.readTrim("/proc/uptime")
	if err != nil {
		return 0, err
	}
	f, _, _ := strings.Cut(s, " ")
	return strconv.ParseFloat(f, 64)
}

func itemUptime(_ context.Context, r *itemReader, _ []string) (string, error) {
	u, err := r.uptime()
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(int64(u), 10), nil
}

func itemBoottime(_ context.Context, r *itemReader, _ []string) (string, error) {
	u, err := r.uptime()
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(r.now().Unix()-int64(u), 10), nil
}

func itemLocaltime(_ context.Context, r *itemReader, p []string) (string, error) {
	if len(p) > 0 && p[0] == "local" {
		return r.now().Format("2006-01-02,15:04:05.000,-07:00"), nil
	}
	return strconv.FormatInt(r.now().Unix(), 10), nil
}

func itemOS(_ context.Context, r *itemReader, _ []string) (string, error) {
	b, err := os.ReadFile(r.path("/etc/os-release"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`), nil
		}
	}
	return "", errItemUnsupported
}

func itemOpenFiles(_ context.Context, r *itemReader, _ []string) (string, error) {
	s, err := r.readTrim("/proc/sys/fs/file-nr")
	if err != nil {
		return "", err
	}
	f := strings.Fields(s)
	if len(f) == 0 {
		return "", errItemUnsupported
	}
	return f[0], nil
}

// itemProcNum counts processes: proc.num[name,user,state,cmdline].
func itemProcNum(_ context.Context, r *itemReader, p []string) (string, error) {
	name, usr, state, cmdline := param(p, 0), param(p, 1), param(p, 2), param(p, 3)
	var uid = -1
	if usr != "" {
		u, err := r.lookupUID(usr)
		if err != nil {
			return "", err
		}
		uid = u
	}
	var cmdRe *regexp.Regexp
	if cmdline != "" {
		re, err := regexp.Compile(cmdline)
		if err != nil {
			return "", errors.New("ongeldige reguliere expressie voor cmdline")
		}
		cmdRe = re
	}
	dirs, err := os.ReadDir(r.path("/proc"))
	if err != nil {
		return "", err
	}
	n := 0
	for _, d := range dirs {
		if _, err := strconv.Atoi(d.Name()); err != nil {
			continue
		}
		base := filepath.Join(r.path("/proc"), d.Name())
		st, err := os.ReadFile(filepath.Join(base, "status"))
		if err != nil {
			continue
		}
		pn, pstate, puid := procStatus(string(st))
		if name != "" && pn != name {
			if cl, err := os.ReadFile(filepath.Join(base, "cmdline")); err != nil || filepath.Base(strings.SplitN(string(cl), "\x00", 2)[0]) != name {
				continue
			}
		}
		if uid >= 0 && puid != uid {
			continue
		}
		if !procStateMatches(state, pstate) {
			continue
		}
		if cmdRe != nil {
			cl, err := os.ReadFile(filepath.Join(base, "cmdline"))
			if err != nil || !cmdRe.MatchString(strings.TrimSpace(strings.ReplaceAll(string(cl), "\x00", " "))) {
				continue
			}
		}
		n++
	}
	return strconv.Itoa(n), nil
}

func param(p []string, i int) string {
	if i < len(p) {
		return p[i]
	}
	return ""
}

// procStatus reads the name, state letter and real uid of /proc/<pid>/status.
func procStatus(s string) (name, state string, uid int) {
	uid = -1
	for _, line := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "Name":
			name = v
		case "State":
			state, _, _ = strings.Cut(v, " ")
		case "Uid":
			if f := strings.Fields(v); len(f) > 0 {
				uid, _ = strconv.Atoi(f[0])
			}
		}
	}
	return name, state, uid
}

// procStateMatches maps the Zabbix states to the letters in /proc.
func procStateMatches(want, have string) bool {
	switch want {
	case "", "all":
		return true
	case "run":
		return have == "R"
	case "sleep":
		return have == "S"
	case "zomb":
		return have == "Z"
	case "disk":
		return have == "D"
	case "trace":
		return have == "t" || have == "T"
	}
	return false
}

func (r *itemReader) lookupUID(name string) (int, error) {
	b, err := os.ReadFile(r.path("/etc/passwd"))
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(line, ":")
		if len(f) > 2 && f[0] == name {
			return strconv.Atoi(f[2])
		}
	}
	return 0, fmt.Errorf("gebruiker %s bestaat niet", name)
}

// itemListen says whether a port is listening: 1 or 0.
func itemListen(proto, state string) nativeItem {
	return func(_ context.Context, r *itemReader, p []string) (string, error) {
		port, err := strconv.Atoi(param(p, 0))
		if err != nil || port < 1 || port > 65535 {
			return "", errors.New("ongeldige poort")
		}
		want := fmt.Sprintf(":%04X", port)
		for _, f := range []string{"/proc/net/" + proto, "/proc/net/" + proto + "6"} {
			b, err := os.ReadFile(r.path(f))
			if err != nil {
				continue
			}
			for _, line := range strings.Split(string(b), "\n")[1:] {
				fs := strings.Fields(line)
				if len(fs) > 3 && strings.HasSuffix(fs[1], want) && fs[3] == state {
					return "1", nil
				}
			}
		}
		return "0", nil
	}
}

// itemTCPPort says whether a TCP port accepts a connection: 1 or 0.
func itemTCPPort(ctx context.Context, r *itemReader, p []string) (string, error) {
	host, port := param(p, 0), param(p, 1)
	if host == "" {
		host = "127.0.0.1"
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", errors.New("ongeldige poort")
	}
	dial := r.dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	conn, err := dial(c, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return "0", nil
	}
	_ = conn.Close()
	return "1", nil
}

// filePath checks the path parameter of a vfs.file key.
func (r *itemReader) filePath(p []string) (string, error) {
	f := param(p, 0)
	if !filepath.IsAbs(f) || filepath.Clean(f) != f {
		return "", errors.New("pad moet absoluut en zonder .. zijn")
	}
	return r.path(f), nil
}

func itemFileExists(_ context.Context, r *itemReader, p []string) (string, error) {
	f, err := r.filePath(p)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(f)
	if err != nil {
		return "0", nil
	}
	switch param(p, 1) {
	case "", "file":
		return boolItem(fi.Mode().IsRegular()), nil
	case "dir":
		return boolItem(fi.IsDir()), nil
	}
	return "1", nil
}

func boolItem(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func itemFileSize(_ context.Context, r *itemReader, p []string) (string, error) {
	f, err := r.filePath(p)
	if err != nil {
		return "", err
	}
	if param(p, 1) == "lines" {
		fh, err := os.Open(f)
		if err != nil {
			return "", err
		}
		defer func() { _ = fh.Close() }()
		n, err := countLines(fh)
		return strconv.Itoa(n), err
	}
	fi, err := os.Stat(f)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(fi.Size(), 10), nil
}

func countLines(rd io.Reader) (int, error) {
	buf := make([]byte, 32<<10)
	n := 0
	for {
		c, err := rd.Read(buf)
		n += bytes.Count(buf[:c], []byte{'\n'})
		if errors.Is(err, io.EOF) {
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}

func itemFileTime(_ context.Context, r *itemReader, p []string) (string, error) {
	f, err := r.filePath(p)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(f)
	if err != nil {
		return "", err
	}
	// Go only gives the modification time portably; access and change
	// time fall back to it.
	return strconv.FormatInt(fi.ModTime().Unix(), 10), nil
}

func itemFileContents(_ context.Context, r *itemReader, p []string) (string, error) {
	f, err := r.filePath(p)
	if err != nil {
		return "", err
	}
	b, err := readCapped(f, itemOutputMax)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

// itemFileRegexp gives the first line that matches:
// vfs.file.regexp[file,regexp,,start,end,output].
func itemFileRegexp(_ context.Context, r *itemReader, p []string) (string, error) {
	f, err := r.filePath(p)
	if err != nil {
		return "", err
	}
	re, err := regexp.Compile(param(p, 1))
	if err != nil {
		return "", errors.New("ongeldige reguliere expressie")
	}
	b, err := readCapped(f, 16<<20)
	if err != nil {
		return "", err
	}
	start, _ := strconv.Atoi(param(p, 3))
	end, _ := strconv.Atoi(param(p, 4))
	for i, line := range strings.Split(string(b), "\n") {
		n := i + 1
		if (start > 0 && n < start) || (end > 0 && n > end) {
			continue
		}
		m := re.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		out := param(p, 5)
		if out == "" {
			return line, nil
		}
		return expandGroups(out, m), nil
	}
	return "", nil
}

// expandGroups fills \0..\9 with the groups of a match.
func expandGroups(tpl string, m []string) string {
	var b strings.Builder
	for i := 0; i < len(tpl); i++ {
		if tpl[i] == '\\' && i+1 < len(tpl) && tpl[i+1] >= '0' && tpl[i+1] <= '9' {
			if k := int(tpl[i+1] - '0'); k < len(m) {
				b.WriteString(m[k])
			}
			i++
			continue
		}
		b.WriteByte(tpl[i])
	}
	return b.String()
}

func readCapped(f string, max int64) ([]byte, error) {
	fh, err := os.Open(f)
	if err != nil {
		return nil, err
	}
	defer func() { _ = fh.Close() }()
	return io.ReadAll(io.LimitReader(fh, max))
}

var unitNameRe = regexp.MustCompile(`^[A-Za-z0-9@._:\\-]+$`)
var unitPropRe = regexp.MustCompile(`^[A-Za-z]+$`)

// unitKeyName says whether s can be the name of a systemd unit in a key. A
// name that starts with a dash would be read by systemctl as an option.
func unitKeyName(s string) bool {
	return unitNameRe.MatchString(s) && !strings.HasPrefix(s, "-")
}

// itemUnitInfo reads a property of a systemd unit, ActiveState by default:
// systemd.unit.info[nginx.service,SubState].
func itemUnitInfo(ctx context.Context, r *itemReader, p []string) (string, error) {
	unit, prop := param(p, 0), param(p, 1)
	if prop == "" {
		prop = "ActiveState"
	}
	if !unitKeyName(unit) || !unitPropRe.MatchString(prop) {
		return "", errors.New("ongeldige unit of eigenschap")
	}
	out, err := r.exec(ctx, "systemctl", "show", unit, "-p", prop, "--value")
	if err != nil {
		return "", fmt.Errorf("systemctl show: %s", strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}
