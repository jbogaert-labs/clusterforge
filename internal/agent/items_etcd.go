package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Items for etcd, the store in which Patroni keeps who the primary is. A
// database cluster stands still when etcd loses its majority, so the items
// say whether this member answers healthy, why not, and what leads up to
// trouble: a database that fills up and a leader that keeps changing.
//
//	cf.etcd[health]          1 when this member has a leader and a majority
//	cf.etcd[reason]          why it is not healthy; empty when it is
//	cf.etcd[members]         members of the cluster, as this member knows them
//	cf.etcd[peers.down]      other members this member has no connection with
//	cf.etcd[leader.changes]  leader changes this member saw since it started
//	cf.etcd[db.size]         size of the database in bytes
//	cf.etcd[db.pused]        the same as a percentage of the quota
//
// A second parameter gives another client port than 2379. Only loopback and
// without TLS, which is how ClusterForge sets etcd up. On a node without
// etcd the items do not apply.

func init() {
	nativeItems["cf.etcd"] = itemEtcd
}

const (
	etcdPort = 2379
	// etcdQuota is the quota of etcd when it does not report one: 2 GiB.
	etcdQuota = 2 << 30
)

// errEtcdDown is etcd that is installed here and does not answer.
var errEtcdDown = errors.New("etcd antwoordt niet")

func itemEtcd(ctx context.Context, r *itemReader, p []string) (string, error) {
	port := etcdPort
	if v := param(p, 1); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 65535 {
			return "", errors.New("ongeldige poort")
		}
		port = n
	}
	e := &etcdAPI{r: r, base: "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}
	switch what := param(p, 0); what {
	case "health", "reason":
		healthy, reason, err := e.health(ctx)
		if errors.Is(err, errEtcdDown) {
			healthy, reason, err = false, "etcd antwoordt niet op poort "+strconv.Itoa(port), nil
		}
		if err != nil {
			return "", err
		}
		if what == "reason" {
			return reason, nil
		}
		if healthy {
			return "1", nil
		}
		return "0", nil
	case "members":
		n, err := e.members(ctx)
		if err != nil {
			return "", err
		}
		return strconv.Itoa(n), nil
	case "peers.down":
		n, err := e.members(ctx)
		if err != nil {
			return "", err
		}
		m, err := e.metrics(ctx, "etcd_network_active_peers")
		if err != nil {
			return "", err
		}
		// A member that is in the list and never connected has no metric
		// at all, so count the ones that are connected.
		return strconv.Itoa(max(n-1-int(m["etcd_network_active_peers"]), 0)), nil
	case "leader.changes", "db.size", "db.pused":
		m, err := e.metrics(ctx, "etcd_server_leader_changes_seen_total", "etcd_mvcc_db_total_size_in_bytes", "etcd_server_quota_backend_bytes")
		if err != nil {
			return "", err
		}
		return etcdMetric(what, m)
	}
	return "", errors.New("kies health, reason, members, peers.down, leader.changes, db.size of db.pused: cf.etcd[health]")
}

// etcdMetric gives the value of an item from the metrics of etcd.
func etcdMetric(what string, m map[string]float64) (string, error) {
	need := map[string]string{"leader.changes": "etcd_server_leader_changes_seen_total", "db.size": "etcd_mvcc_db_total_size_in_bytes", "db.pused": "etcd_mvcc_db_total_size_in_bytes"}[what]
	v, ok := m[need]
	if !ok {
		return "", errors.New("etcd geeft " + need + " niet")
	}
	if what == "db.pused" {
		quota := m["etcd_server_quota_backend_bytes"]
		if quota <= 0 {
			quota = etcdQuota
		}
		return strconv.FormatFloat(v/quota*100, 'f', 2, 64), nil
	}
	return strconv.FormatFloat(v, 'f', 0, 64), nil
}

type etcdAPI struct {
	r    *itemReader
	base string
}

// get asks etcd for a page. errEtcdDown when nothing answers while etcd is
// installed; without etcd on this node the item does not apply.
func (e *etcdAPI) get(ctx context.Context, method, page, body string, limit int64) (int, []byte, error) {
	c, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(c, method, e.base+page, strings.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	cl := &http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := cl.Do(req)
	if err != nil {
		return 0, nil, e.absent(ctx)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, limit))
	if err != nil {
		return 0, nil, errEtcdDown
	}
	return res.StatusCode, b, nil
}

// absent says what no answer means: etcd is down when its service exists
// on this node, and otherwise the item does not apply here.
func (e *etcdAPI) absent(ctx context.Context) error {
	out, _ := e.r.exec(ctx, "systemctl", "show", "--property=LoadState", "etcd.service")
	if strings.TrimSpace(string(out)) == "LoadState=loaded" {
		return errEtcdDown
	}
	return itemNotApplicable("op deze node staat geen etcd")
}

// health asks /health: etcd answers true when this member has a leader, a
// read through the majority works and no alarm is raised.
func (e *etcdAPI) health(ctx context.Context) (bool, string, error) {
	_, b, err := e.get(ctx, http.MethodGet, "/health", "", 64<<10)
	if err != nil {
		return false, "", err
	}
	var h struct {
		// Old versions answer with a boolean, newer ones with a string.
		Health json.RawMessage `json:"health"`
		Reason string          `json:"reason"`
	}
	if json.Unmarshal(b, &h) != nil || len(h.Health) == 0 {
		// Something else listens on this port.
		return false, "", e.notEtcd(ctx)
	}
	if strings.Trim(string(h.Health), `"`) == "true" {
		return true, "", nil
	}
	reason := strings.TrimSpace(h.Reason)
	if reason == "" {
		reason = "etcd meldt zich niet gezond, zonder reden"
	}
	if len(reason) > 300 {
		reason = reason[:300]
	}
	return false, reason, nil
}

// notEtcd is an answer that is not from etcd.
func (e *etcdAPI) notEtcd(ctx context.Context) error {
	if err := e.absent(ctx); !errors.Is(err, errEtcdDown) {
		return err
	}
	return errors.New("op deze poort antwoordt iets anders dan etcd")
}

// members counts the members of the cluster through the JSON API of etcd.
func (e *etcdAPI) members(ctx context.Context) (int, error) {
	st, b, err := e.get(ctx, http.MethodPost, "/v3/cluster/member/list", "{}", 1<<20)
	if err != nil {
		return 0, err
	}
	if st == http.StatusNotFound {
		return 0, errors.New("de JSON-API van etcd staat uit (enable-grpc-gateway)")
	}
	var l struct {
		Members []json.RawMessage `json:"members"`
	}
	if st != http.StatusOK || json.Unmarshal(b, &l) != nil {
		return 0, errors.New("etcd gaf de leden niet (HTTP " + strconv.Itoa(st) + ")")
	}
	return len(l.Members), nil
}

// metrics reads the named metrics from /metrics. A metric without labels
// gives its value; one with labels gives how many of its series are above
// zero, such as the peers of etcd_network_active_peers with a connection.
func (e *etcdAPI) metrics(ctx context.Context, names ...string) (map[string]float64, error) {
	st, b, err := e.get(ctx, http.MethodGet, "/metrics", "", 16<<20)
	if err != nil {
		return nil, err
	}
	if st != http.StatusOK {
		return nil, errors.New("etcd gaf geen metingen (HTTP " + strconv.Itoa(st) + ")")
	}
	out := map[string]float64{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		i := strings.LastIndexByte(line, ' ')
		if i < 0 || strings.HasPrefix(line, "#") {
			continue
		}
		f, err := strconv.ParseFloat(line[i+1:], 64)
		if err != nil {
			continue
		}
		name, _, labeled := strings.Cut(line[:i], "{")
		if !slices.Contains(names, name) {
			continue
		}
		switch {
		case !labeled:
			out[name] = f
		case f > 0:
			out[name]++
		}
	}
	return out, nil
}
