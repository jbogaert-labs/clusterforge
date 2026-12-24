package configbackup

// Configbestanden beheren (plugin configbestanden), bovenop de
// config-back-up: per cluster en node de bestanden uit de laatste versie,
// welke tussen de nodes verschillen, een bestand live lezen, zijn
// geschiedenis over de versies, vergelijken (versies, live, tussen nodes)
// en bewerken of een oude inhoud terugzetten als taak: kopie vooraf,
// schrijven, controle (nginx -t, keepalived -t, ...), herladen, en bij een
// fout de vorige inhoud terug. De inhoud staat versleuteld in de taak en
// komt nooit in een log.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/textdiff"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// KindWrite is de taak die een configbestand schrijft.
const KindWrite = "configfile.write"

// UseJobs koppelt de taken.
func (s *Service) UseJobs(r *jobs.Runner) {
	s.jobs = r
	r.Register(KindWrite, s.runWrite)
}

// --- overzicht ----------------------------------------------------------

// FilesCluster is een cluster (of "Zonder cluster") met zijn nodes en de
// bestanden uit hun laatste versie.
type FilesCluster struct {
	Name  string      `json:"name"`
	Nodes []FilesNode `json:"nodes"`
	Paths []FilesPath `json:"paths"`
}

type FilesNode struct {
	ID       uuid.UUID  `json:"id"`
	Hostname string     `json:"hostname"`
	Kind     string     `json:"kind"`
	Online   bool       `json:"online"`
	Editable bool       `json:"editable"`
	LastAt   *time.Time `json:"last_at,omitempty"`
	Why      string     `json:"why,omitempty"`
}

// FilesPath is één pad met per node een korte vingerafdruk ("" = staat
// er niet). Differs: niet op elke node gelijk.
type FilesPath struct {
	Path      string            `json:"path"`
	Secret    bool              `json:"secret,omitempty"`
	Validator string            `json:"validator,omitempty"`
	PerNode   map[string]string `json:"per_node"`
	Differs   bool              `json:"differs"`
}

func (s *Service) FilesOverview(ctx context.Context) ([]FilesCluster, error) {
	nodes, err := s.Nodes(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ON (node_id) node_id, manifest FROM configbackup_versions
		WHERE node_id IS NOT NULL ORDER BY node_id, taken_at DESC`)
	if err != nil {
		return nil, err
	}
	manifests := map[uuid.UUID]Manifest{}
	for rows.Next() {
		var id uuid.UUID
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		var m Manifest
		_ = json.Unmarshal(raw, &m)
		manifests[id] = m
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []FilesCluster{}
	idx := map[string]int{}
	for _, n := range nodes {
		if n.Kind == "opnsense" || n.Kind == "truenas" {
			continue
		}
		name := n.Cluster
		if name == "" {
			name = "Zonder cluster"
		}
		i, ok := idx[name]
		if !ok {
			i = len(out)
			idx[name] = i
			out = append(out, FilesCluster{Name: name, Nodes: []FilesNode{}, Paths: []FilesPath{}})
		}
		fn := FilesNode{ID: n.ID, Hostname: n.Hostname, Kind: n.Kind, Online: n.Online, LastAt: n.LastAt, Why: n.Why,
			Editable: n.Protocol >= protocol.ConfigEditSince && n.Online}
		if n.Why == "" && n.Protocol < protocol.ConfigEditSince {
			fn.Why = fmt.Sprintf("bewerken vraagt agentprotocol %d: Nodes → Agents bijwerken", protocol.ConfigEditSince)
		}
		out[i].Nodes = append(out[i].Nodes, fn)
	}
	for ci := range out {
		c := &out[ci]
		byPath := map[string]*FilesPath{}
		for _, n := range c.Nodes {
			for _, f := range manifests[n.ID].Files {
				p := byPath[f.Path]
				if p == nil {
					p = &FilesPath{Path: f.Path, Validator: protocol.ConfigValidatorFor(f.Path), PerNode: map[string]string{}}
					byPath[f.Path] = p
				}
				p.Secret = p.Secret || f.Secret
				p.PerNode[n.ID.String()] = f.HMAC[:min(8, len(f.HMAC))]
			}
		}
		with := 0
		for _, n := range c.Nodes {
			if _, ok := manifests[n.ID]; ok {
				with++
			}
		}
		for _, p := range byPath {
			seen := map[string]bool{}
			for _, h := range p.PerNode {
				seen[h] = true
			}
			// Op een node zonder back-up weten we het niet; die telt niet.
			p.Differs = len(seen) > 1 || (len(p.PerNode) < with && with > 1)
			c.Paths = append(c.Paths, *p)
		}
		slices.SortFunc(c.Paths, func(a, b FilesPath) int { return strings.Compare(a.Path, b.Path) })
	}
	return out, nil
}

// --- één bestand --------------------------------------------------------

// FileHistory is een versie waarin het bestand anders was dan in de
// versie ervoor.
type FileHistory struct {
	VersionID uuid.UUID `json:"version_id"`
	TakenAt   time.Time `json:"taken_at"`
	Reason    string    `json:"reason"`
	Size      int       `json:"size"`
	Gone      bool      `json:"gone,omitempty"`
}

// FileDetail is een bestand zoals het nu staat, met zijn geschiedenis.
type FileDetail struct {
	NodeID    uuid.UUID `json:"node_id"`
	Hostname  string    `json:"hostname"`
	Path      string    `json:"path"`
	Validator string    `json:"validator,omitempty"`
	Reload    string    `json:"reload,omitempty"`
	Secret    bool      `json:"secret"`
	Editable  bool      `json:"editable"`
	Why       string    `json:"why,omitempty"`
	// Live: gelezen van de node; LiveError als dat niet lukte.
	Live      bool   `json:"live"`
	LiveError string `json:"live_error,omitempty"`
	Exists    bool   `json:"exists"`
	Mode      uint32 `json:"mode,omitempty"`
	UID       int    `json:"uid"`
	GID       int    `json:"gid"`
	Link      string `json:"link,omitempty"`
	// Content is de inhoud zoals ze is (alleen voor een beheerder en
	// nooit van een geheim bestand); SHA256 gaat mee bij het bewaren, ook
	// alleen voor een beheerder: bij een bestand met enkel een wachtwoord
	// is de hash genoeg om het te raden.
	Content string `json:"content,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
	// Changed: de inhoud nu verschilt van de laatste versie.
	Changed bool          `json:"changed"`
	History []FileHistory `json:"history"`
}

func (s *Service) readLive(ctx context.Context, n Node, p string) (protocol.ConfigFileState, error) {
	if n.Protocol < protocol.ConfigEditSince {
		return protocol.ConfigFileState{}, &FieldError{fmt.Sprintf("%s: agent te oud (protocol %d, %d nodig); Nodes → Agents bijwerken", n.Hostname, n.Protocol, protocol.ConfigEditSince)}
	}
	cctx, cancel := context.WithTimeout(ctx, protocol.ConfigBackupTimeout)
	defer cancel()
	res, err := s.bus.ConfigBackup(cctx, n.ID, protocol.ConfigBackupRequest{Op: protocol.ConfigOpRead, Paths: []string{p}})
	if err != nil {
		return protocol.ConfigFileState{}, err
	}
	if res.Error != "" {
		return protocol.ConfigFileState{}, errors.New(res.Error)
	}
	if res.File == nil {
		return protocol.ConfigFileState{}, errors.New("geen antwoord van de agent")
	}
	return *res.File, nil
}

// history zoekt de versies waarin p veranderde, nieuwste eerst.
func (s *Service) history(ctx context.Context, node uuid.UUID, p string) ([]FileHistory, string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, taken_at, reason, manifest FROM configbackup_versions WHERE node_id = $1 ORDER BY taken_at ASC`, node)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []FileHistory
	prev, last := "-", ""
	for rows.Next() {
		var h FileHistory
		var raw []byte
		if err := rows.Scan(&h.VersionID, &h.TakenAt, &h.Reason, &raw); err != nil {
			return nil, "", err
		}
		var m Manifest
		_ = json.Unmarshal(raw, &m)
		cur := ""
		for _, f := range m.Files {
			if f.Path == p {
				cur, h.Size = f.HMAC, f.Size
				break
			}
		}
		if cur != prev && (prev != "-" || cur != "") {
			h.Gone = cur == ""
			out = append(out, h)
		}
		prev, last = cur, cur
	}
	slices.Reverse(out)
	if out == nil {
		out = []FileHistory{}
	}
	return out, last, rows.Err()
}

func (s *Service) FileDetail(ctx context.Context, node uuid.UUID, p string, admin bool) (FileDetail, error) {
	if msg := protocol.ValidConfigPath(p); msg != "" {
		return FileDetail{}, &FieldError{msg}
	}
	n, err := s.node(ctx, node)
	if err != nil {
		return FileDetail{}, err
	}
	d := FileDetail{NodeID: n.ID, Hostname: n.Hostname, Path: p, Validator: protocol.ConfigValidatorFor(p), Secret: secretFile(p, nil)}
	if protocol.ConfigReloads[d.Validator] != nil {
		d.Reload = d.Validator
	}
	hist, lastMAC, err := s.history(ctx, node, p)
	if err != nil {
		return d, err
	}
	d.History = hist
	st, err := s.readLive(ctx, n, p)
	if err != nil {
		d.LiveError = err.Error()
	} else {
		d.Live, d.Exists, d.Mode, d.UID, d.GID, d.Link = true, st.Exists, st.Mode, st.UID, st.GID, st.Link
		if admin {
			d.SHA256 = st.SHA256
		}
		d.Secret = d.Secret || secretFile(p, st.Data)
		if st.Exists && st.Link == "" {
			d.Changed = s.box != nil && mac(s.key(), st.Data) != lastMAC
			if admin && !d.Secret && !binary(st.Data) {
				d.Content = string(st.Data)
			}
		} else {
			d.Changed = lastMAC != ""
		}
	}
	switch {
	case d.Secret:
		d.Why = "sleutels en wachtwoordbestanden bewerk je niet via de webinterface"
	case d.Link != "":
		d.Why = "een koppeling bewerk je niet"
	case !d.Live:
		d.Why = "niet live te lezen: " + d.LiveError
	}
	d.Editable = d.Why == "" && admin
	return d, nil
}

// content geeft de inhoud van p in een versie, of live ("live").
func (s *Service) content(ctx context.Context, n Node, p, ref string) ([]byte, string, error) {
	if ref == "" || ref == "live" {
		st, err := s.readLive(ctx, n, p)
		if err != nil {
			return nil, "", err
		}
		if !st.Exists {
			return nil, n.Hostname + " (nu, bestaat niet)", nil
		}
		if secretFile(p, st.Data) {
			return nil, "", &FieldError{"geheim bestand: inhoud niet getoond"}
		}
		return st.Data, n.Hostname + " (nu)", nil
	}
	id, err := uuid.Parse(ref)
	if err != nil {
		return nil, "", &FieldError{"versie of live"}
	}
	v, fs, err := s.files(ctx, id)
	if err != nil {
		return nil, "", err
	}
	if v.NodeID == nil || *v.NodeID != n.ID {
		return nil, "", &FieldError{"die versie hoort niet bij deze node"}
	}
	label := n.Hostname + " (" + v.TakenAt.Local().Format("2006-01-02 15:04") + ")"
	for _, f := range fs {
		if f.Path == p {
			if f.Secret {
				return nil, "", &FieldError{"geheim bestand: inhoud niet getoond"}
			}
			return f.Data, label, nil
		}
	}
	return nil, label + ", bestaat niet", nil
}

// PathDiff is het verschil van één bestand.
type PathDiff struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Diff    string `json:"diff"`
	Changed int    `json:"changed"`
	Note    string `json:"note,omitempty"`
}

func textDiff(a, b []byte, from, to string) PathDiff {
	d := PathDiff{From: from, To: to}
	if binary(a) || binary(b) {
		d.Note = "binair bestand"
		return d
	}
	d.Diff, d.Changed = textdiff.Diff(Mask(string(a)), Mask(string(b)), from, to)
	if d.Changed < 0 {
		d.Note = "te groot om te vergelijken"
	} else if d.Changed == 0 {
		d.Note = "gelijk"
	}
	return d
}

// FileDiff vergelijkt p op node tussen from en to (versie-id of live).
func (s *Service) FileDiff(ctx context.Context, node uuid.UUID, p, from, to string) (PathDiff, error) {
	if msg := protocol.ValidConfigPath(p); msg != "" {
		return PathDiff{}, &FieldError{msg}
	}
	n, err := s.node(ctx, node)
	if err != nil {
		return PathDiff{}, err
	}
	a, la, err := s.content(ctx, n, p, from)
	if err != nil {
		return PathDiff{}, err
	}
	b, lb, err := s.content(ctx, n, p, to)
	if err != nil {
		return PathDiff{}, err
	}
	return textDiff(a, b, la, lb), nil
}

// CompareNodes vergelijkt p live tussen twee nodes.
func (s *Service) CompareNodes(ctx context.Context, p string, a, b uuid.UUID) (PathDiff, error) {
	if msg := protocol.ValidConfigPath(p); msg != "" {
		return PathDiff{}, &FieldError{msg}
	}
	na, err := s.node(ctx, a)
	if err != nil {
		return PathDiff{}, err
	}
	nb, err := s.node(ctx, b)
	if err != nil {
		return PathDiff{}, err
	}
	ca, la, err := s.content(ctx, na, p, "live")
	if err != nil {
		return PathDiff{}, err
	}
	cb, lb, err := s.content(ctx, nb, p, "live")
	if err != nil {
		return PathDiff{}, err
	}
	return textDiff(ca, cb, la, lb), nil
}

// --- schrijven als taak --------------------------------------------------

// WriteInput is een bewerking: Content, of de inhoud uit VersionID.
type WriteInput struct {
	Path      string     `json:"path"`
	Content   *string    `json:"content,omitempty"`
	VersionID *uuid.UUID `json:"version_id,omitempty"`
	// Expect is de SHA256 zoals het bestand gelezen werd ("none" = nieuw).
	Expect string `json:"expect_sha256"`
	// Reload: na een geslaagde controle de dienst herladen.
	Reload bool `json:"reload"`
}

type writeParams struct {
	Node     uuid.UUID `json:"node"`
	Hostname string    `json:"hostname"`
	Path     string    `json:"path"`
	Expect   string    `json:"expect"`
	Validate string    `json:"validate,omitempty"`
	Reload   string    `json:"reload,omitempty"`
	Source   string    `json:"source"`
	// Sealed is de inhoud, versleuteld met de masterkey: de parameters van
	// een taak staan leesbaar in de database.
	KeyID  string `json:"key_id"`
	Sealed []byte `json:"sealed"`
	// Diff is het gemaskeerde verschil, voor het logboek van de taak.
	Changed int `json:"changed"`
}

func writeAAD(node uuid.UUID, p string) []byte {
	return []byte("configfile-write:" + node.String() + ":" + p)
}

// StartWrite maakt de taak die een bestand schrijft.
func (s *Service) StartWrite(ctx context.Context, actor events.Actor, node uuid.UUID, in WriteInput) (store.Job, error) {
	if s.box == nil {
		return store.Job{}, ErrNoKey
	}
	if s.jobs == nil {
		return store.Job{}, errors.New("taken niet beschikbaar")
	}
	if msg := protocol.ValidConfigPath(in.Path); msg != "" {
		return store.Job{}, &FieldError{msg}
	}
	if in.Expect == "" {
		return store.Job{}, &FieldError{"lees het bestand eerst (expect_sha256 ontbreekt)"}
	}
	n, err := s.node(ctx, node)
	if err != nil {
		return store.Job{}, err
	}
	if n.Protocol < protocol.ConfigEditSince {
		return store.Job{}, &FieldError{fmt.Sprintf("%s: agent te oud (protocol %d, %d nodig); Nodes → Agents bijwerken", n.Hostname, n.Protocol, protocol.ConfigEditSince)}
	}
	var data []byte
	source := "bewerkt"
	switch {
	case in.Content != nil && in.VersionID == nil:
		data = []byte(*in.Content)
	case in.VersionID != nil && in.Content == nil:
		v, fs, err := s.files(ctx, *in.VersionID)
		if err != nil {
			return store.Job{}, err
		}
		if v.NodeID == nil || *v.NodeID != node {
			return store.Job{}, &FieldError{"die versie hoort niet bij deze node"}
		}
		i := slices.IndexFunc(fs, func(f file) bool { return f.Path == in.Path })
		if i < 0 || fs[i].Link != "" {
			return store.Job{}, &FieldError{in.Path + " staat niet als gewoon bestand in die versie"}
		}
		data = fs[i].Data
		source = "versie van " + v.TakenAt.Local().Format("2006-01-02 15:04")
	default:
		return store.Job{}, &FieldError{"geef de nieuwe inhoud of een versie"}
	}
	if len(data) > protocol.MaxConfigFile {
		return store.Job{}, &FieldError{"hoogstens 1 MiB"}
	}
	if secretFile(in.Path, data) {
		return store.Job{}, &FieldError{"sleutels en wachtwoordbestanden bewerk je niet via de webinterface"}
	}
	// Het verschil met wat er nu staat, en meteen of het intussen
	// veranderde.
	cur, err := s.readLive(ctx, n, in.Path)
	if err != nil {
		return store.Job{}, err
	}
	now := cur.SHA256
	if !cur.Exists {
		now = "none"
	}
	if now != in.Expect {
		return store.Job{}, &FieldError{in.Path + " is intussen veranderd op " + n.Hostname + "; lees het opnieuw"}
	}
	if cur.Exists && string(cur.Data) == string(data) {
		return store.Job{}, &FieldError{"niets veranderd"}
	}
	_, changed := textdiff.Diff(string(cur.Data), string(data), "a", "b")
	p := writeParams{Node: node, Hostname: n.Hostname, Path: in.Path, Expect: in.Expect, Validate: protocol.ConfigValidatorFor(in.Path),
		Source: source, KeyID: s.box.KeyID, Sealed: s.box.Seal(data, writeAAD(node, in.Path)), Changed: changed}
	if in.Reload && protocol.ConfigReloads[p.Validate] != nil {
		p.Reload = p.Validate
	}
	var cluster *uuid.UUID
	_ = s.pool.QueryRow(ctx, `SELECT cluster_id FROM nodes WHERE id = $1`, node).Scan(&cluster)
	spec := jobs.Spec{Kind: KindWrite, Title: fmt.Sprintf("%s op %s schrijven", in.Path, n.Hostname), Actor: actor, NodeID: &node, ClusterID: cluster, Params: p}
	if cluster != nil {
		return s.jobs.EnqueueForCluster(ctx, spec)
	}
	return s.jobs.Enqueue(ctx, spec)
}

func (s *Service) runWrite(ctx context.Context, j *jobs.Job) error {
	var p writeParams
	if err := j.Decode(&p); err != nil {
		return err
	}
	data, err := s.box.Open(p.Sealed, writeAAD(p.Node, p.Path), p.KeyID)
	if err != nil {
		return fmt.Errorf("inhoud ontsleutelen: %w", err)
	}
	actor := events.System()
	if j.RequestedBy != nil {
		actor = events.User(*j.RequestedBy)
	}
	if err := j.Step(ctx, "Kopie vooraf", func(ctx context.Context, st *jobs.Step) error {
		v, _, err := s.BackupNode(ctx, actor, p.Node, "vóór bewerking")
		if err != nil {
			return fmt.Errorf("eerst een back-up nemen lukte niet, dus niets geschreven: %w", err)
		}
		_, _ = s.pool.Exec(ctx, `UPDATE configbackup_versions SET pinned = true, note = CASE WHEN note = '' THEN $2 ELSE note END WHERE id = $1`,
			v.ID, "vóór bewerking van "+p.Path)
		st.Logf("Versie %s vastgezet", v.TakenAt.Local().Format("2006-01-02 15:04:05"))
		return nil
	}); err != nil {
		return err
	}
	var res protocol.ConfigBackupResponse
	werr := j.Step(ctx, "Schrijven, controleren en herladen", func(ctx context.Context, st *jobs.Step) error {
		sum := sha256.Sum256(data)
		st.Logf("%s op %s: %s, %d regels anders (inhoud %s)", p.Path, p.Hostname, p.Source, p.Changed, hex.EncodeToString(sum[:])[:12])
		if p.Validate != "" {
			st.Logf("Controle: %s", strings.Join(protocol.ConfigValidatorArgs(p.Validate, p.Path), " "))
		} else {
			st.Logf("Geen controle voor dit bestand")
		}
		cctx, cancel := context.WithTimeout(ctx, protocol.ConfigBackupTimeout)
		defer cancel()
		var err error
		res, err = s.bus.ConfigBackup(cctx, p.Node, protocol.ConfigBackupRequest{Op: protocol.ConfigOpWrite, Expect: p.Expect,
			Validate: p.Validate, Reload: p.Reload, Files: []protocol.ConfigFile{{Path: p.Path, Data: data}}})
		if err != nil {
			return err
		}
		if res.Output != "" {
			for _, l := range strings.Split(res.Output, "\n") {
				st.Logf("%s", l)
			}
		}
		if len(res.Restored) == 1 && res.Restored[0].Saved != "" {
			st.Logf("Vorige inhoud op de node: %s", res.Restored[0].Saved)
		}
		if res.Error != "" {
			return errors.New(res.Error)
		}
		if res.Reloaded {
			st.Logf("Herladen")
		}
		if hint := restoreHint([]string{p.Path}); hint != "" && !res.Reloaded {
			st.Logf("Let op: %s", hint)
		}
		return nil
	})
	s.event(ctx, actor, "node", p.Node.String(), "configfile.written", map[string]any{
		"hostname": p.Hostname, "path": p.Path, "source": p.Source, "changed": p.Changed, "validate": p.Validate,
		"reloaded": res.Reloaded, "rolled_back": res.RolledBack, "error": errString(werr)})
	if werr != nil {
		return werr
	}
	return j.Step(ctx, "Nieuwe versie", func(ctx context.Context, st *jobs.Step) error {
		v, _, err := s.BackupNode(ctx, actor, p.Node, "na bewerking")
		if err != nil {
			st.Logf("Back-up na de bewerking mislukte: %v", err)
			return nil
		}
		st.Logf("Versie %s", v.TakenAt.Local().Format("2006-01-02 15:04:05"))
		return nil
	})
}
