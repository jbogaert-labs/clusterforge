// Package metrics schrijft de metrics van de agents naar VictoriaMetrics en
// leest ze terug voor de grafieken in de webinterface.
package metrics

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

var (
	metricName = regexp.MustCompile(`^node_[a-zA-Z0-9_]{1,100}$`)
	labelName  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,63}$`)
	// anyMetricName is what Line accepts: names the server writes itself.
	anyMetricName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,100}$`)
)

// serverLabels zet de server zelf; een agent kan ze niet overschrijven.
var serverLabels = []string{"job", "instance", "node", "node_id", "cluster", "cluster_id", "env"}

const (
	flushInterval = 5 * time.Second
	flushBytes    = 1 << 20
	// maxPending is hoeveel er mag wachten als VictoriaMetrics onbereikbaar
	// is; daarboven vervalt wat wacht.
	maxPending = 16 << 20
	labelTTL   = time.Minute
)

// Ingester neemt batches van agents aan en schrijft ze naar VictoriaMetrics.
type Ingester struct {
	url    string
	client *http.Client
	q      *store.Queries
	log    *slog.Logger

	mu      sync.Mutex
	pending []byte
	labels  map[uuid.UUID]cachedLabels
	flush   chan struct{}

	// mirrors zijn andere VictoriaMetrics (de andere nodes van het eigen
	// cluster, fase 45), elk met wat er nog naartoe moet. Een spiegel die
	// faalt, houdt de hoofdschrijver niet op.
	mirrors []*mirror
}

type mirror struct {
	url     string
	pending []byte
	failing bool
	// busy: er loopt een schrijver; retryAt: vóór dit tijdstip geen nieuwe
	// poging (de spiegel faalde).
	busy    bool
	retryAt time.Time
}

// SetMirrors zet de andere VictoriaMetrics (komma-gescheiden URL's) waar
// alles ook heen gaat.
func (i *Ingester) SetMirrors(list string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.mirrors = nil
	for _, u := range strings.Split(list, ",") {
		if u = strings.TrimRight(strings.TrimSpace(u), "/"); u != "" && u != i.url {
			i.mirrors = append(i.mirrors, &mirror{url: u})
		}
	}
}

type cachedLabels struct {
	prefix  string
	fetched time.Time
}

// NewIngester schrijft naar de VictoriaMetrics op vmURL; leeg schrijft
// nergens heen, maar de statusgegevens (schijfbezetting) worden wel bijgewerkt.
func NewIngester(vmURL string, q *store.Queries, log *slog.Logger) *Ingester {
	return &Ingester{
		url: strings.TrimRight(vmURL, "/"), client: &http.Client{Timeout: 30 * time.Second},
		q: q, log: log, labels: map[uuid.UUID]cachedLabels{}, flush: make(chan struct{}, 1),
	}
}

func (i *Ingester) Enabled() bool { return i.url != "" }

// Ingest verwerkt een batch van een node, met now als tijdstip.
func (i *Ingester) Ingest(ctx context.Context, nodeID uuid.UUID, m protocol.Metrics, now time.Time) error {
	if len(m.Samples) > protocol.MaxSamples {
		return fmt.Errorf("te veel metingen: %d", len(m.Samples))
	}
	ratio, mount := diskUsage(m.Samples)
	err := i.q.SetNodeDiskUsage(ctx, store.SetNodeDiskUsageParams{NodeID: nodeID, DiskUsedRatio: ratio, DiskUsedMount: mount})
	if err != nil {
		return err
	}
	if !i.Enabled() {
		return nil
	}
	prefix, err := i.nodeLabels(ctx, nodeID)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	writeLines(&buf, prefix, m.Samples, now)
	i.queue(buf.Bytes())
	return nil
}

// Write queues lines in the Prometheus text format (name{labels} value
// timestamp_ms) for the next flush, to the main VictoriaMetrics and its
// mirrors. The monitoring plugin writes its item values through here.
func (i *Ingester) Write(lines []byte) {
	if len(lines) > 0 {
		i.queue(lines)
	}
}

// queue zet regels klaar voor de volgende flush.
func (i *Ingester) queue(lines []byte) {
	i.mu.Lock()
	if len(i.pending)+len(lines) > maxPending {
		// VictoriaMetrics is al een tijd onbereikbaar; de oude data vervalt.
		i.pending = nil
	}
	i.pending = append(i.pending, lines...)
	full := len(i.pending) >= flushBytes
	i.mu.Unlock()
	if full {
		select {
		case i.flush <- struct{}{}:
		default:
		}
	}
}

// nodeLabels geeft de opgemaakte serverlabels van een node, uit een cache.
func (i *Ingester) nodeLabels(ctx context.Context, nodeID uuid.UUID) (string, error) {
	i.mu.Lock()
	l, ok := i.labels[nodeID]
	i.mu.Unlock()
	if ok && time.Since(l.fetched) < labelTTL {
		return l.prefix, nil
	}
	row, err := i.q.GetMetricLabels(ctx, nodeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("onbekende node %s", nodeID)
	} else if err != nil {
		return "", err
	}
	clusterID := ""
	if row.ClusterID != nil {
		clusterID = row.ClusterID.String()
	}
	l = cachedLabels{prefix: labelPrefix(row.Hostname, nodeID.String(), row.Cluster, clusterID, row.Environment), fetched: time.Now()}
	i.mu.Lock()
	i.labels[nodeID] = l
	i.mu.Unlock()
	return l.prefix, nil
}

// labelPrefix maakt de labels die de server aan elke meting van een node
// hangt. Een node zonder cluster krijgt lege clusterlabels; VictoriaMetrics
// laat die weg.
func labelPrefix(hostname, nodeID, cluster, clusterID, env string) string {
	var b bytes.Buffer
	for i, kv := range [][2]string{
		{"job", "clusterforge"}, {"instance", hostname}, {"node", hostname}, {"node_id", nodeID},
		{"cluster", cluster}, {"cluster_id", clusterID}, {"env", env},
	} {
		if i > 0 {
			b.WriteByte(',')
		}
		writeLabel(&b, kv[0], kv[1])
	}
	return b.String()
}

// writeLabel schrijft naam="waarde" in Prometheus-tekstformaat.
func writeLabel(b *bytes.Buffer, name, value string) {
	if len(value) > 256 {
		value = value[:256]
	}
	b.WriteString(name)
	b.WriteString(`="`)
	for _, r := range value {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}

// writeLines schrijft de metingen in Prometheus-tekstformaat, met prefix als
// eerste labels. Ongeldige namen en waarden vallen weg, net als labels die de
// server zelf zet.
func writeLines(buf *bytes.Buffer, prefix string, samples []protocol.Sample, now time.Time) {
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	for _, s := range samples {
		if !metricName.MatchString(s.Name) || math.IsNaN(s.Value) || math.IsInf(s.Value, 0) {
			continue
		}
		buf.WriteString(s.Name)
		buf.WriteByte('{')
		buf.WriteString(prefix)
		keys := make([]string, 0, len(s.Labels))
		for k := range s.Labels {
			if labelName.MatchString(k) && !slices.Contains(serverLabels, k) && !strings.HasPrefix(k, "__") {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			buf.WriteByte(',')
			writeLabel(buf, k, s.Labels[k])
		}
		buf.WriteString("} ")
		buf.WriteString(strconv.FormatFloat(s.Value, 'g', -1, 64))
		buf.WriteByte(' ')
		buf.WriteString(ts)
		buf.WriteByte('\n')
	}
}

// diskUsage geeft het volste bestandssysteem, voor de statusregels. De
// bezetting rekent zoals df: gebruikt / (gebruikt + beschikbaar).
func diskUsage(samples []protocol.Sample) (ratio float64, mount string) {
	type fs struct{ size, free, avail float64 }
	byMount := map[string]*fs{}
	get := func(mount string) *fs {
		if byMount[mount] == nil {
			byMount[mount] = &fs{}
		}
		return byMount[mount]
	}
	for _, s := range samples {
		mount := s.Labels["mountpoint"]
		if mount == "" {
			continue
		}
		switch s.Name {
		case "node_filesystem_size_bytes":
			get(mount).size = s.Value
		case "node_filesystem_free_bytes":
			get(mount).free = s.Value
		case "node_filesystem_avail_bytes":
			get(mount).avail = s.Value
		}
	}
	for m, f := range byMount {
		used := f.size - f.free
		if f.size <= 0 || used < 0 || used+f.avail <= 0 {
			continue
		}
		r := used / (used + f.avail)
		if r > ratio || (r == ratio && m < mount) {
			ratio, mount = r, m
		}
	}
	return ratio, mount
}

// Run stuurt de verzamelde metingen regelmatig door tot ctx afloopt.
func (i *Ingester) Run(ctx context.Context) {
	if !i.Enabled() {
		return
	}
	t := time.NewTicker(flushInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			// Wat nog wacht, nog één keer proberen.
			fctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			i.Flush(fctx)
			cancel()
			return
		case <-t.C:
		case <-i.flush:
		}
		i.Flush(ctx)
	}
}

// Flush stuurt alles wat wacht naar VictoriaMetrics. Lukt dat niet, dan blijft
// het wachten voor de volgende poging. De andere VictoriaMetrics (spiegels)
// krijgen het op de achtergrond: een node die uit staat, houdt het schrijven
// naar de eigen VictoriaMetrics niet op (HA 6/12, punt 1).
func (i *Ingester) Flush(ctx context.Context) {
	i.mu.Lock()
	data := i.pending
	i.pending = nil
	i.mu.Unlock()
	if len(data) == 0 {
		return
	}
	i.flushMirrors(data)
	if err := i.send(ctx, data); err != nil {
		i.log.Warn("metrics naar VictoriaMetrics schrijven mislukt", "err", err, "bytes", len(data))
		i.mu.Lock()
		if len(data)+len(i.pending) <= maxPending {
			i.pending = append(data, i.pending...)
		}
		i.mu.Unlock()
	}
}

const (
	// mirrorTimeout is hoelang één schrijfpoging naar een spiegel mag duren.
	mirrorTimeout = 5 * time.Second
	// mirrorRetry is hoelang een spiegel die faalde met rust gelaten wordt.
	mirrorRetry = 30 * time.Second
)

// flushMirrors zet data bij elke spiegel klaar en start per spiegel een
// schrijver op de achtergrond, als die er nog niet is. Een spiegel die
// faalde, krijgt pas na mirrorRetry een nieuwe poging; tot dan wacht zijn
// data (tot maxPending).
func (i *Ingester) flushMirrors(data []byte) {
	i.mu.Lock()
	defer i.mu.Unlock()
	now := time.Now()
	for _, m := range i.mirrors {
		if len(m.pending)+len(data) <= maxPending {
			m.pending = append(m.pending, data...)
		} else {
			m.pending = slices.Clone(data)
		}
		if m.busy || now.Before(m.retryAt) {
			continue
		}
		m.busy = true
		go i.sendMirror(m)
	}
}

// sendMirror schrijft wat bij spiegel m wacht, met een korte timeout.
func (i *Ingester) sendMirror(m *mirror) {
	i.mu.Lock()
	out := m.pending
	m.pending = nil
	i.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), mirrorTimeout)
	err := i.post(ctx, m.url, out)
	cancel()
	i.mu.Lock()
	defer i.mu.Unlock()
	m.busy = false
	if err != nil {
		if !m.failing {
			i.log.Warn("metrics naar een andere VictoriaMetrics schrijven mislukt; nieuwe poging over 30 s", "url", redactURL(m.url), "err", err)
		}
		m.failing = true
		m.retryAt = time.Now().Add(mirrorRetry)
		if len(out)+len(m.pending) <= maxPending {
			m.pending = append(out, m.pending...)
		}
		return
	}
	if m.failing {
		i.log.Info("andere VictoriaMetrics weer bereikbaar", "url", redactURL(m.url))
	}
	m.failing = false
	m.retryAt = time.Time{}
}

func (i *Ingester) send(ctx context.Context, data []byte) error { return i.post(ctx, i.url, data) }

func (i *Ingester) post(ctx context.Context, base string, data []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/import/prometheus", bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/plain")
	resp, err := i.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// Line formats one sample in the Prometheus text format, for Write. The
// labels are written in the order given.
func Line(name string, labels [][2]string, v float64, at time.Time) []byte {
	if !anyMetricName.MatchString(name) || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	var b bytes.Buffer
	b.WriteString(name)
	b.WriteByte('{')
	for n, l := range labels {
		if n > 0 {
			b.WriteByte(',')
		}
		writeLabel(&b, l[0], l[1])
	}
	b.WriteString("} ")
	b.WriteString(strconv.FormatFloat(v, 'g', -1, 64))
	b.WriteByte(' ')
	b.WriteString(strconv.FormatInt(at.UnixMilli(), 10))
	b.WriteByte('\n')
	return b.Bytes()
}

// redactURL hides the password of a store URL with a login
// (http://cf:password@host:8428) before it goes into a log line.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(ongeldige URL)"
	}
	return u.Redacted()
}
