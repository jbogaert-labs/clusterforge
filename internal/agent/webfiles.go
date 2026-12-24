package agent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Web files for LookForge (plugin lookforge): read the static files of a
// website from an approved directory. Read only; symbolic links are never
// followed and the file contents never go to a log.

func (a *Agent) onWebFiles(m *nats.Msg) {
	go func() {
		res := a.handleWebFiles(m.Data)
		data, err := envelope(protocol.TypeWebFilesResult, res)
		if err != nil {
			return
		}
		if err := m.Respond(data); err != nil {
			a.Log.Warn("sending the web files answer failed", "err", err)
		}
	}()
}

func (a *Agent) handleWebFiles(data []byte) protocol.WebFilesResponse {
	var env protocol.Envelope
	var req protocol.WebFilesRequest
	if err := json.Unmarshal(data, &env); err != nil || env.Type != protocol.TypeWebFilesRequest {
		return protocol.WebFilesResponse{Error: "ongeldig verzoek"}
	}
	if err := json.Unmarshal(env.Body, &req); err != nil {
		return protocol.WebFilesResponse{Error: "ongeldig verzoek"}
	}
	if !req.Deadline.IsZero() && time.Now().After(req.Deadline) {
		return protocol.WebFilesResponse{Error: "verzoek verlopen; klopt de klok van deze node?"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), protocol.WebFilesTimeout)
	defer cancel()
	switch req.Op {
	case protocol.WebFilesOpSuggest:
		return protocol.WebFilesResponse{Suggestions: a.suggestWebRoots(ctx)}
	case protocol.WebFilesOpList:
		root, err := a.webRoot(ctx, req.Container, req.Path)
		if err != nil {
			return protocol.WebFilesResponse{Error: err.Error()}
		}
		return a.listWebFiles(root)
	case protocol.WebFilesOpRead:
		root, err := a.webRoot(ctx, req.Container, req.Path)
		if err != nil {
			return protocol.WebFilesResponse{Error: err.Error()}
		}
		return a.readWebFile(root, req.File, req.Offset, req.Length)
	}
	return protocol.WebFilesResponse{Error: "onbekend verzoek " + req.Op}
}

// webDir is an approved directory on the host (without a.Root): rel below
// base. Nothing in rel may be a symbolic link, because whoever writes in base
// (a container in its volume) could point one anywhere.
type webDir struct{ base, rel string }

func (d webDir) String() string { return path.Join(d.base, d.rel) }

// webRoot is the directory for an approved path: the path itself, or for a
// container the place in the volume that holds it.
func (a *Agent) webRoot(ctx context.Context, container, p string) (webDir, error) {
	if msg := protocol.ValidWebRoot(p); msg != "" && container == "" {
		return webDir{}, errors.New(msg)
	}
	if container == "" {
		return webDir{base: "/", rel: strings.TrimPrefix(p, "/")}, nil
	}
	if !protocol.ValidContainerName(container) {
		return webDir{}, fmt.Errorf("%q is geen geldige containernaam", container)
	}
	if p == "" || !strings.HasPrefix(p, "/") || path.Clean(p) != p {
		return webDir{}, fmt.Errorf("%q is geen net absoluut pad in de container", p)
	}
	mounts, err := a.containerMounts(ctx, container)
	if err != nil {
		return webDir{}, err
	}
	d, ok := mapToMount(mounts, p)
	if !ok {
		return webDir{}, fmt.Errorf("%s ligt in container %s niet op een volume of bind mount; alleen gegevens op een volume zijn te lezen", p, container)
	}
	if msg := protocol.ValidWebRoot(d.String()); msg != "" {
		return webDir{}, errors.New(msg)
	}
	return d, nil
}

type dockerMount struct {
	Source      string `json:"Source"`
	Destination string `json:"Destination"`
}

func (a *Agent) containerMounts(ctx context.Context, container string) ([]dockerMount, error) {
	status, body, err := a.docker().do(ctx, http.MethodGet, "/containers/"+container+"/json", nil, nil, 4<<20)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound {
		return nil, fmt.Errorf("container %s bestaat niet op deze node", container)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("docker: %s", dockerMessage(status, body))
	}
	var c struct {
		Mounts []dockerMount `json:"Mounts"`
	}
	if err := json.Unmarshal(body, &c); err != nil {
		return nil, fmt.Errorf("antwoord van Docker lezen: %w", err)
	}
	return c.Mounts, nil
}

// mapToMount maps a path inside a container to the host through the mount
// with the longest destination that holds it.
func mapToMount(mounts []dockerMount, p string) (webDir, bool) {
	best := -1
	for i, m := range mounts {
		d := path.Clean(m.Destination)
		if m.Source == "" || (p != d && !strings.HasPrefix(p, strings.TrimSuffix(d, "/")+"/")) {
			continue
		}
		if best < 0 || len(d) > len(path.Clean(mounts[best].Destination)) {
			best = i
		}
	}
	if best < 0 {
		return webDir{}, false
	}
	d := path.Clean(mounts[best].Destination)
	rest := strings.TrimPrefix(strings.TrimPrefix(p, d), "/")
	return webDir{base: path.Clean(mounts[best].Source), rel: rest}, true
}

// openWebRoot opens the directory step by step without following a symbolic
// link below its base. The base of a volume may lie behind a link (a moved
// Docker directory); the place it leads to must be allowed as well.
func (a *Agent) openWebRoot(d webDir) (*os.Root, error) {
	real, err := a.path(d.base)
	if err != nil {
		return nil, err
	}
	if d.base != "/" {
		if real, err = filepath.EvalSymlinks(real); errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s bestaat niet", d.base)
		} else if err != nil {
			return nil, err
		}
		if msg := protocol.ValidWebRoot(path.Join(a.withoutRoot(real), d.rel)); msg != "" {
			return nil, errors.New(msg)
		}
	}
	r, err := os.OpenRoot(real)
	if err != nil {
		return nil, err
	}
	at := d.base
	for _, part := range strings.Split(d.rel, "/") {
		if part == "" {
			continue
		}
		at = path.Join(at, part)
		sub, err := openSubdir(r, part, at)
		_ = r.Close()
		if err != nil {
			return nil, err
		}
		r = sub
	}
	return r, nil
}

// withoutRoot takes a.Root (tests) off a resolved path.
func (a *Agent) withoutRoot(p string) string {
	if a.Root == "" {
		return p
	}
	root, err := filepath.EvalSymlinks(a.Root)
	if err != nil {
		return p
	}
	return "/" + strings.TrimPrefix(strings.TrimPrefix(p, root), "/")
}

func openSubdir(r *os.Root, name, shown string) (*os.Root, error) {
	fi, err := r.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("%s bestaat niet", shown)
	case err != nil:
		return nil, err
	case fi.Mode()&fs.ModeSymlink != 0:
		return nil, fmt.Errorf("%s is een symbolische koppeling; kies de echte map", shown)
	case !fi.IsDir():
		return nil, fmt.Errorf("%s is geen map", shown)
	}
	sub, err := r.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	// Swapped for a link between the check and the opening.
	if got, err := sub.Stat("."); err != nil || !os.SameFile(fi, got) {
		_ = sub.Close()
		return nil, fmt.Errorf("%s veranderde tijdens het openen", shown)
	}
	return sub, nil
}

// listWebFiles walks the root without following links and returns what
// would be sent, within the limits.
func (a *Agent) listWebFiles(root webDir) protocol.WebFilesResponse {
	r, err := a.openWebRoot(root)
	if err != nil {
		return protocol.WebFilesResponse{Error: err.Error()}
	}
	defer func() { _ = r.Close() }()
	res := protocol.WebFilesResponse{Root: root.String(), Files: []protocol.WebFile{}}
	var total int64
	skip := func(p, why string) {
		// The list of skipped files is capped too; it is only a hint.
		if len(res.Skipped) < 500 {
			res.Skipped = append(res.Skipped, protocol.WebSkipped{Path: p, Why: why})
		}
	}
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		f, err := r.Open(dir)
		if err != nil {
			skip(dir, "unreadable")
			return
		}
		entries, err := f.ReadDir(-1)
		_ = f.Close()
		if err != nil {
			skip(dir, "unreadable")
			return
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, e := range entries {
			rel := e.Name()
			if dir != "." {
				rel = dir + "/" + e.Name()
			}
			switch {
			case strings.HasPrefix(e.Name(), "."):
				skip(rel, "hidden")
			case e.Type()&fs.ModeSymlink != 0:
				skip(rel, "symlink")
			case e.IsDir():
				if depth >= protocol.MaxWebDepth {
					skip(rel, "too deep")
					continue
				}
				walk(rel, depth+1)
			case !e.Type().IsRegular():
				// Sockets, pipes and devices.
			default:
				if why := protocol.WebFileAllowed(rel); why != "" {
					skip(rel, why)
					continue
				}
				fi, err := e.Info()
				if err != nil {
					skip(rel, "unreadable")
					continue
				}
				switch {
				case fi.Size() > protocol.MaxWebFile:
					skip(rel, "too large")
					continue
				case len(res.Files) >= protocol.MaxWebFiles:
					skip(rel, "too many")
					continue
				case total+fi.Size() > protocol.MaxWebBundle:
					skip(rel, "bundle full")
					continue
				}
				sum, err := hashWebFile(r, rel)
				if err != nil {
					skip(rel, "unreadable")
					continue
				}
				res.Files = append(res.Files, protocol.WebFile{Path: rel, Size: fi.Size(), SHA256: sum})
				total += fi.Size()
			}
		}
	}
	walk(".", 0)
	return res
}

func openNoFollow(r *os.Root, rel string) (*os.File, error) {
	// Refuse a link anywhere on the way; os.Root already keeps every step
	// inside the root.
	parts := strings.Split(rel, "/")
	for i := range parts {
		fi, err := r.Lstat(strings.Join(parts[:i+1], "/"))
		if err != nil {
			return nil, err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return nil, errors.New("symbolische koppeling")
		}
	}
	f, err := r.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.New("geen gewoon bestand")
	}
	return f, nil
}

func hashWebFile(r *os.Root, rel string) (string, error) {
	f, err := openNoFollow(r, rel)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, protocol.MaxWebFile+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// readWebFile reads one chunk of a file below the root.
func (a *Agent) readWebFile(root webDir, rel string, offset int64, length int) protocol.WebFilesResponse {
	if rel == "" || strings.HasPrefix(rel, "/") || path.Clean(rel) != rel || rel == ".." || strings.HasPrefix(rel, "../") {
		return protocol.WebFilesResponse{Error: fmt.Sprintf("ongeldig bestand %q", rel)}
	}
	if why := protocol.WebFileAllowed(rel); why != "" {
		return protocol.WebFilesResponse{Error: fmt.Sprintf("%s wordt niet verstuurd (%s)", rel, why)}
	}
	if length <= 0 || length > protocol.WebChunk {
		length = protocol.WebChunk
	}
	if offset < 0 || offset > protocol.MaxWebFile {
		return protocol.WebFilesResponse{Error: "ongeldige positie"}
	}
	r, err := a.openWebRoot(root)
	if err != nil {
		return protocol.WebFilesResponse{Error: err.Error()}
	}
	defer func() { _ = r.Close() }()
	f, err := openNoFollow(r, rel)
	if err != nil {
		return protocol.WebFilesResponse{Error: fmt.Sprintf("%s: %v", rel, err)}
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, length)
	n, err := f.ReadAt(buf, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return protocol.WebFilesResponse{Error: fmt.Sprintf("%s: %v", rel, err)}
	}
	fi, _ := f.Stat()
	return protocol.WebFilesResponse{Data: buf[:n], EOF: fi == nil || offset+int64(n) >= fi.Size()}
}

// suggestWebRoots looks for likely web roots: root and DocumentRoot in the
// configuration of nginx and Apache, the directories under /var/www and the
// volumes of running containers. Nothing is fetched from a suggestion
// until an administrator approves it.
func (a *Agent) suggestWebRoots(ctx context.Context) []protocol.WebRootSuggestion {
	var out []protocol.WebRootSuggestion
	add := func(s protocol.WebRootSuggestion) {
		if s.Container == "" && protocol.ValidWebRoot(s.Path) != "" {
			return
		}
		if !slices.ContainsFunc(out, func(o protocol.WebRootSuggestion) bool { return o.Path == s.Path && o.Container == s.Container }) {
			out = append(out, s)
		}
	}
	for _, g := range []struct{ glob, source, directive string }{
		{"/etc/nginx/sites-enabled/*", "nginx", "root"},
		{"/etc/nginx/conf.d/*.conf", "nginx", "root"},
		{"/etc/apache2/sites-enabled/*", "apache", "documentroot"},
	} {
		real, err := a.path(path.Dir(g.glob))
		if err != nil {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(real, path.Base(g.glob)))
		for _, f := range files {
			for _, p := range configRoots(f, g.directive) {
				add(protocol.WebRootSuggestion{Path: p, Source: g.source})
			}
		}
	}
	if real, err := a.path("/var/www"); err == nil {
		if entries, err := os.ReadDir(real); err == nil {
			for _, e := range entries {
				if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
					add(protocol.WebRootSuggestion{Path: "/var/www/" + e.Name(), Source: "var-www"})
				}
			}
		}
	}
	if d := a.docker(); d.present() {
		status, body, err := d.do(ctx, http.MethodGet, "/containers/json", nil, nil, 4<<20)
		if err == nil && status == http.StatusOK {
			var cs []struct {
				Names  []string      `json:"Names"`
				Mounts []dockerMount `json:"Mounts"`
			}
			_ = json.Unmarshal(body, &cs)
			for _, c := range cs {
				if len(c.Names) == 0 {
					continue
				}
				name := strings.TrimPrefix(c.Names[0], "/")
				for _, m := range c.Mounts {
					if protocol.ValidWebRoot(m.Source) == "" && strings.HasPrefix(m.Destination, "/") {
						add(protocol.WebRootSuggestion{Container: name, Path: path.Clean(m.Destination), Source: "docker"})
					}
				}
			}
		}
	}
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

// configRoots reads the root (nginx) or DocumentRoot (Apache) directives of
// one configuration file.
func configRoots(file, directive string) []string {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var out []string
	sc := bufio.NewScanner(io.LimitReader(f, 1<<20))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(strings.TrimSuffix(strings.TrimSpace(line), ";"))
		if len(fields) == 2 && strings.EqualFold(fields[0], directive) {
			p := strings.Trim(fields[1], `"'`)
			if strings.HasPrefix(p, "/") && !strings.Contains(p, "$") {
				out = append(out, path.Clean(p))
			}
		}
	}
	return out
}
