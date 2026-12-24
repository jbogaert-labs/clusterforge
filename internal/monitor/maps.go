package monitor

import (
	"context"
	"errors"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Network maps: hosts, clusters, services, other maps and free labels on
// a canvas, with links between them. Each element shows the worst open
// problem behind it, and a link turns to the worst state of its two ends
// when it is marked to follow them. A map can be drawn by hand or laid out
// from the clusters and their hosts.

// Map events.
const (
	EventMapSaved   = "monitor.map_saved"
	EventMapDeleted = "monitor.map_deleted"
)

// MapElementKinds are the kinds of elements on a map.
var MapElementKinds = []string{"host", "cluster", "service", "map", "label"}

const (
	maxMapElements = 500
	maxMapLinks    = 1000
)

// MonMap is a saved network map.
type MonMap struct {
	ID          uuid.UUID    `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Width       int          `json:"width"`
	Height      int          `json:"height"`
	Elements    []MapElement `json:"elements"`
	Links       []MapLink    `json:"links"`
	CreatedAt   time.Time    `json:"created_at"`
	UpdatedAt   time.Time    `json:"updated_at"`
}

// MapElement is one element; Ref points at the host, cluster, service or
// map (empty for a label). X and Y are the centre on the canvas.
type MapElement struct {
	ID    string     `json:"id"`
	Kind  string     `json:"kind"`
	Ref   *uuid.UUID `json:"ref"`
	Label string     `json:"label"`
	X     int        `json:"x"`
	Y     int        `json:"y"`
	// State is filled when the map is read: the worst open problem.
	State *MapState `json:"state,omitempty"`
}

// MapState is the state of an element: the name it points at, the worst
// severity of its open problems (-1 = none) and how many there are.
type MapState struct {
	Name     string `json:"name"`
	Severity int    `json:"severity"`
	Problems int    `json:"problems"`
	// Missing says the element points at something that no longer exists
	// (or that the user may not see).
	Missing bool `json:"missing"`
}

// MapLink connects two elements. With Follow the link shows the worst
// state of its ends.
type MapLink struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Label  string `json:"label"`
	Follow bool   `json:"follow"`
	// Severity is filled when the map is read (-1 = fine).
	Severity *int `json:"severity,omitempty"`
}

// MapInput is a map as a user saves it.
type MapInput struct {
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Width       int          `json:"width"`
	Height      int          `json:"height"`
	Elements    []MapElement `json:"elements"`
	Links       []MapLink    `json:"links"`
}

// MapGenerateInput lays out a new map from clusters and their hosts;
// without clusters it takes all of them, plus the hosts without a cluster.
type MapGenerateInput struct {
	Name       string      `json:"name"`
	ClusterIDs []uuid.UUID `json:"cluster_ids"`
}

func (in *MapInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 128 {
		return invalid("geef de kaart een naam (hoogstens 128 tekens)")
	}
	if len(in.Description) > 1000 {
		return invalid("beschrijving te lang (hoogstens 1000 tekens)")
	}
	if in.Width == 0 {
		in.Width = 1200
	}
	if in.Height == 0 {
		in.Height = 800
	}
	if in.Width < 200 || in.Width > 8000 || in.Height < 200 || in.Height > 8000 {
		return invalid("breedte en hoogte moeten tussen 200 en 8000 liggen")
	}
	if len(in.Elements) > maxMapElements {
		return invalid("hoogstens %d elementen per kaart", maxMapElements)
	}
	if len(in.Links) > maxMapLinks {
		return invalid("hoogstens %d verbindingen per kaart", maxMapLinks)
	}
	if in.Elements == nil {
		in.Elements = []MapElement{}
	}
	if in.Links == nil {
		in.Links = []MapLink{}
	}
	seen := map[string]bool{}
	for i := range in.Elements {
		e := &in.Elements[i]
		if !widgetID.MatchString(e.ID) || seen[e.ID] {
			return invalid("element %d: ongeldige of dubbele id", i+1)
		}
		seen[e.ID] = true
		if err := oneOf("soort element", e.Kind, MapElementKinds); err != nil {
			return err
		}
		e.Label = strings.TrimSpace(e.Label)
		if len(e.Label) > 200 {
			return invalid("element %d: label te lang", i+1)
		}
		if e.Kind == "label" {
			e.Ref = nil
			if e.Label == "" {
				return invalid("element %d: een label heeft tekst nodig", i+1)
			}
		} else if e.Ref == nil {
			return invalid("element %d: kies waar het naar wijst", i+1)
		}
		e.X = min(max(e.X, 0), in.Width)
		e.Y = min(max(e.Y, 0), in.Height)
		e.State = nil
	}
	for i := range in.Links {
		l := &in.Links[i]
		if !seen[l.From] || !seen[l.To] || l.From == l.To {
			return invalid("verbinding %d: kies twee verschillende elementen van de kaart", i+1)
		}
		l.Label = strings.TrimSpace(l.Label)
		if len(l.Label) > 200 {
			return invalid("verbinding %d: label te lang", i+1)
		}
		l.Severity = nil
	}
	return nil
}

const mapSelect = `SELECT id, name, description, width, height, elements, links, created_at, updated_at FROM mon_maps`

func scanMap(row pgx.Row) (MonMap, error) {
	var m MonMap
	var el, ln []byte
	if err := row.Scan(&m.ID, &m.Name, &m.Description, &m.Width, &m.Height, &el, &ln, &m.CreatedAt, &m.UpdatedAt); err != nil {
		return m, err
	}
	m.Elements, m.Links = []MapElement{}, []MapLink{}
	unjs(el, &m.Elements)
	unjs(ln, &m.Links)
	return m, nil
}

// Maps lists the maps without their state.
func (s *Service) Maps(ctx context.Context) ([]MonMap, error) {
	rows, err := s.pool.Query(ctx, mapSelect+` ORDER BY lower(name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MonMap{}
	for rows.Next() {
		m, err := scanMap(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Service) mapByID(ctx context.Context, id uuid.UUID) (MonMap, error) {
	m, err := scanMap(s.pool.QueryRow(ctx, mapSelect+` WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

// Map gives one map with the state of its elements and links, as the
// scope sees it: hosts outside the scope, and services with a limited
// scope, show as missing, without name or problems.
func (s *Service) Map(ctx context.Context, id uuid.UUID, sc *Scope) (MonMap, error) {
	m, err := s.mapByID(ctx, id)
	if err != nil {
		return m, err
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		return m, err
	}
	problems, err := s.ListProblems(ctx, false, 0)
	if err != nil {
		return m, err
	}
	services, err := s.Services(ctx)
	if err != nil {
		return m, err
	}
	maps, err := s.Maps(ctx)
	if err != nil {
		return m, err
	}
	clusters, err := s.clusterNames(ctx)
	if err != nil {
		return m, err
	}
	hostByID := make(map[uuid.UUID]Host, len(hosts))
	for _, h := range hosts {
		hostByID[h.ID] = h
	}
	visible := make([]Problem, 0, len(problems))
	for _, p := range problems {
		if p.Suppressed == "" && sc.allowsProblem(p, hostByID) {
			visible = append(visible, p)
		}
	}
	worst := func(match func(Problem) bool) (int, int) {
		sev, n := -1, 0
		for _, p := range visible {
			if match(p) {
				n++
				sev = max(sev, p.Severity)
			}
		}
		return sev, n
	}
	states := map[string]*MapState{}
	for i := range m.Elements {
		e := &m.Elements[i]
		st := &MapState{Severity: -1}
		switch e.Kind {
		case "host":
			h, ok := hostByID[*e.Ref]
			if !ok || !sc.AllowsHost(h) {
				st.Missing = true
				break
			}
			st.Name = h.Name
			st.Severity, st.Problems = worst(func(p Problem) bool { return p.HostID != nil && *p.HostID == h.ID })
		case "cluster":
			name, ok := clusters[*e.Ref]
			if !ok {
				st.Missing = true
				break
			}
			st.Name = name
			st.Severity, st.Problems = worst(func(p Problem) bool { return p.ClusterID != nil && *p.ClusterID == *e.Ref })
		case "service":
			// A service counts the problems of every host.
			i := slices.IndexFunc(services, func(v MonService) bool { return v.ID == *e.Ref })
			if i < 0 || sc.Restricted() {
				st.Missing = true
				break
			}
			v := services[i]
			st.Name, st.Problems = v.Name, v.Problems
			if v.Down {
				st.Severity = v.Severity
			}
		case "map":
			i := slices.IndexFunc(maps, func(v MonMap) bool { return v.ID == *e.Ref })
			if i < 0 || maps[i].ID == m.ID {
				st.Missing = i < 0
				if i >= 0 {
					st.Name = maps[i].Name
				}
				break
			}
			st.Name = maps[i].Name
			// A submap shows the worst of its hosts and clusters, one
			// level deep.
			for _, sub := range maps[i].Elements {
				if sub.Ref == nil {
					continue
				}
				var sev, n int
				switch sub.Kind {
				case "host":
					if h, ok := hostByID[*sub.Ref]; ok && sc.AllowsHost(h) {
						sev, n = worst(func(p Problem) bool { return p.HostID != nil && *p.HostID == h.ID })
					} else {
						sev = -1
					}
				case "cluster":
					sev, n = worst(func(p Problem) bool { return p.ClusterID != nil && *p.ClusterID == *sub.Ref })
				default:
					continue
				}
				st.Problems += n
				st.Severity = max(st.Severity, sev)
			}
		case "label":
			st.Name = e.Label
		}
		e.State = st
		states[e.ID] = st
	}
	for i := range m.Links {
		l := &m.Links[i]
		sev := -1
		if l.Follow {
			if a := states[l.From]; a != nil {
				sev = max(sev, a.Severity)
			}
			if b := states[l.To]; b != nil {
				sev = max(sev, b.Severity)
			}
		}
		l.Severity = &sev
	}
	return m, nil
}

func (s *Service) clusterNames(ctx context.Context) (map[uuid.UUID]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name FROM clusters`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// SaveMap adds a map, or changes the one with id.
func (s *Service) SaveMap(ctx context.Context, actor events.Actor, id *uuid.UUID, in MapInput) (MonMap, error) {
	if err := in.normalize(); err != nil {
		return MonMap{}, err
	}
	var mid uuid.UUID
	var err error
	if id == nil {
		err = s.pool.QueryRow(ctx, `INSERT INTO mon_maps (name, description, width, height, elements, links) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
			in.Name, in.Description, in.Width, in.Height, js(in.Elements), js(in.Links)).Scan(&mid)
	} else {
		mid = *id
		ct, e := s.pool.Exec(ctx, `UPDATE mon_maps SET name = $2, description = $3, width = $4, height = $5, elements = $6, links = $7, updated_at = now() WHERE id = $1`,
			mid, in.Name, in.Description, in.Width, in.Height, js(in.Elements), js(in.Links))
		err = e
		if e == nil && ct.RowsAffected() == 0 {
			return MonMap{}, ErrNotFound
		}
	}
	if err != nil {
		return MonMap{}, dbErr(err)
	}
	s.audit(ctx, actor, "mon_map", mid, EventMapSaved, map[string]any{"name": in.Name, "elements": len(in.Elements), "links": len(in.Links)})
	return s.Map(ctx, mid, nil)
}

// DeleteMap removes a map; elements on other maps that point at it show
// as missing.
func (s *Service) DeleteMap(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	old, err := s.mapByID(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_maps WHERE id = $1`, id); err != nil {
		return err
	}
	s.audit(ctx, actor, "mon_map", id, EventMapDeleted, map[string]any{"name": old.Name})
	return nil
}

// GenerateMap lays out a new map: each cluster on a row with its hosts in
// a ring around it, linked to the cluster; hosts without a cluster go on
// a last row.
func (s *Service) GenerateMap(ctx context.Context, actor events.Actor, in MapGenerateInput) (MonMap, error) {
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		return MonMap{}, err
	}
	names, err := s.clusterNames(ctx)
	if err != nil {
		return MonMap{}, err
	}
	want := in.ClusterIDs
	if len(want) == 0 {
		for id := range names {
			want = append(want, id)
		}
	}
	sort.Slice(want, func(i, j int) bool { return strings.ToLower(names[want[i]]) < strings.ToLower(names[want[j]]) })
	byCluster := map[uuid.UUID][]Host{}
	var loose []Host
	for _, h := range hosts {
		if h.ClusterID == nil {
			loose = append(loose, h)
			continue
		}
		byCluster[*h.ClusterID] = append(byCluster[*h.ClusterID], h)
	}
	const cell, perRow = 360, 4
	out := MapInput{Name: in.Name, Elements: []MapElement{}, Links: []MapLink{}}
	n := 0
	for _, cid := range want {
		name, ok := names[cid]
		if !ok {
			return MonMap{}, invalid("cluster %s bestaat niet", cid)
		}
		cx, cy := cell/2+(n%perRow)*cell, cell/2+(n/perRow)*cell
		n++
		ref := cid
		eid := "c-" + cid.String()
		out.Elements = append(out.Elements, MapElement{ID: eid, Kind: "cluster", Ref: &ref, Label: name, X: cx, Y: cy})
		members := byCluster[cid]
		sort.Slice(members, func(i, j int) bool { return members[i].Name < members[j].Name })
		for i, h := range members {
			a := 2 * math.Pi * float64(i) / float64(len(members))
			ref := h.ID
			hid := "h-" + h.ID.String()
			out.Elements = append(out.Elements, MapElement{ID: hid, Kind: "host", Ref: &ref, Label: h.Name,
				X: cx + int(120*math.Sin(a)), Y: cy - int(120*math.Cos(a))})
			out.Links = append(out.Links, MapLink{From: eid, To: hid, Follow: true})
		}
	}
	if len(in.ClusterIDs) == 0 && len(loose) > 0 {
		sort.Slice(loose, func(i, j int) bool { return loose[i].Name < loose[j].Name })
		y := cell/2 + ((n+perRow-1)/perRow)*cell
		for i, h := range loose {
			ref := h.ID
			out.Elements = append(out.Elements, MapElement{ID: "h-" + h.ID.String(), Kind: "host", Ref: &ref, Label: h.Name,
				X: 90 + (i%12)*120, Y: y + (i/12)*100})
		}
	}
	if len(out.Elements) == 0 {
		return MonMap{}, invalid("geen clusters of hosts om op de kaart te zetten")
	}
	out.Width, out.Height = 200, 200
	for _, e := range out.Elements {
		out.Width = max(out.Width, e.X+120)
		out.Height = max(out.Height, e.Y+120)
	}
	out.Width, out.Height = min(out.Width, 8000), min(out.Height, 8000)
	if len(out.Elements) > maxMapElements {
		return MonMap{}, invalid("te veel elementen (%d); kies minder clusters", len(out.Elements))
	}
	return s.SaveMap(ctx, actor, nil, out)
}
