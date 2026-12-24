package agent

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func webReq(t *testing.T, req protocol.WebFilesRequest) []byte {
	t.Helper()
	body, _ := json.Marshal(req)
	data, _ := json.Marshal(protocol.Envelope{V: protocol.Version, Type: protocol.TypeWebFilesRequest, TS: time.Now(), Body: body})
	return data
}

func writeWebFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWebFilesList(t *testing.T) {
	root := t.TempDir()
	writeWebFiles(t, root, map[string]string{
		"srv/site/index.html":            "<html>",
		"srv/site/css/app.css":           "body{}",
		"srv/site/js/app.js":             "x()",
		"srv/site/js/app.js.map":         "{}",
		"srv/site/img/logo.svg":          "<svg/>",
		"srv/site/manifest.json":         "{}",
		"srv/site/config.json":           `{"secret":1}`,
		"srv/site/locales/nl.json":       "{}",
		"srv/site/.env":                  "KEY=1",
		"srv/site/.git/config":           "x",
		"srv/site/backup.sql":            "x",
		"srv/site/fonts/a.woff2":         "w",
		"etc/shadow":                     "root:x",
		"srv/site/deep/a/b/c/d/e/f.html": "x",
	})
	// A link to a file outside the root, and to a directory outside it.
	if err := os.Symlink(filepath.Join(root, "etc/shadow"), filepath.Join(root, "srv/site/shadow.css")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "etc"), filepath.Join(root, "srv/site/etc")); err != nil {
		t.Fatal(err)
	}
	a := &Agent{Root: root}
	res := a.handleWebFiles(webReq(t, protocol.WebFilesRequest{Op: protocol.WebFilesOpList, Path: "/srv/site"}))
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	var got []string
	for _, f := range res.Files {
		got = append(got, f.Path)
		if len(f.SHA256) != 64 {
			t.Errorf("%s: sha %q", f.Path, f.SHA256)
		}
	}
	want := []string{"css/app.css", "deep/a/b/c/d/e/f.html", "fonts/a.woff2", "img/logo.svg", "index.html", "js/app.js", "locales/nl.json", "manifest.json"}
	if !slices.Equal(got, want) {
		t.Errorf("files:\n got %v\nwant %v", got, want)
	}
	why := map[string]string{}
	for _, s := range res.Skipped {
		why[s.Path] = s.Why
	}
	for p, w := range map[string]string{"js/app.js.map": "source map", "config.json": "json", ".env": "hidden", ".git": "hidden",
		"backup.sql": "type", "shadow.css": "symlink", "etc": "symlink"} {
		if why[p] != w {
			t.Errorf("skipped %s = %q, want %q (all: %v)", p, why[p], w, res.Skipped)
		}
	}

	// Reading in chunks gives the file back; links, hidden files and paths
	// outside the root are refused.
	writeWebFiles(t, root, map[string]string{"srv/site/big.js": strings.Repeat("a", 1500)})
	var data []byte
	for off := int64(0); ; {
		r := a.handleWebFiles(webReq(t, protocol.WebFilesRequest{Op: protocol.WebFilesOpRead, Path: "/srv/site", File: "big.js", Offset: off, Length: 600}))
		if r.Error != "" {
			t.Fatal(r.Error)
		}
		data = append(data, r.Data...)
		off += int64(len(r.Data))
		if r.EOF {
			break
		}
	}
	if len(data) != 1500 {
		t.Errorf("read %d bytes", len(data))
	}
	for _, f := range []string{"shadow.css", ".env", "../../etc/shadow", "/etc/shadow", "etc/shadow", "js/app.js.map", "config.json"} {
		r := a.handleWebFiles(webReq(t, protocol.WebFilesRequest{Op: protocol.WebFilesOpRead, Path: "/srv/site", File: f}))
		if r.Error == "" || len(r.Data) > 0 {
			t.Errorf("read %q must be refused: %+v", f, r)
		}
	}
	// The root itself is checked.
	for _, p := range []string{"/", "/srv", "/etc/nginx", "/srv/site/", "/srv/../etc/x", "relative/path", "/var/lib/clusterforge/x"} {
		r := a.handleWebFiles(webReq(t, protocol.WebFilesRequest{Op: protocol.WebFilesOpList, Path: p}))
		if r.Error == "" {
			t.Errorf("root %q must be refused", p)
		}
	}
	// A root that is a link is refused too.
	if err := os.Symlink(filepath.Join(root, "srv/site"), filepath.Join(root, "srv/link")); err != nil {
		t.Fatal(err)
	}
	if r := a.handleWebFiles(webReq(t, protocol.WebFilesRequest{Op: protocol.WebFilesOpList, Path: "/srv/link"})); !strings.Contains(r.Error, "koppeling") {
		t.Errorf("root link: %+v", r.Error)
	}
}

func TestWebFilesLimits(t *testing.T) {
	root := t.TempDir()
	writeWebFiles(t, root, map[string]string{"srv/site/huge.js": strings.Repeat("a", protocol.MaxWebFile+1)})
	a := &Agent{Root: root}
	res := a.handleWebFiles(webReq(t, protocol.WebFilesRequest{Op: protocol.WebFilesOpList, Path: "/srv/site"}))
	if len(res.Files) != 0 || len(res.Skipped) != 1 || res.Skipped[0].Why != "too large" {
		t.Errorf("large file: %+v", res)
	}
}

func TestWebFilesContainer(t *testing.T) {
	f := newFakeDockerAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/web/json":
			_, _ = w.Write([]byte(`{"Mounts":[{"Source":"/srv/vol","Destination":"/usr/share/nginx"},{"Source":"/srv/vol-html","Destination":"/usr/share/nginx/html"}]}`))
		case "/containers/json":
			_, _ = w.Write([]byte(`[{"Names":["/web"],"Mounts":[{"Source":"/srv/vol-html","Destination":"/usr/share/nginx/html"},{"Source":"/etc/nginx","Destination":"/etc/nginx"}]}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"No such container"}`))
		}
	})
	writeWebFiles(t, f.root, map[string]string{"srv/vol-html/index.html": "<html>", "var/www/blog/index.html": "x",
		"etc/nginx/sites-enabled/default": "server {\n  root /var/www/blog; # comment\n  root $doc;\n}\n"})
	a := &Agent{Root: f.root}
	res := a.handleWebFiles(webReq(t, protocol.WebFilesRequest{Op: protocol.WebFilesOpList, Container: "web", Path: "/usr/share/nginx/html"}))
	if res.Error != "" || res.Root != "/srv/vol-html" || len(res.Files) != 1 {
		t.Fatalf("container list: %+v", res)
	}
	for _, c := range []protocol.WebFilesRequest{
		{Container: "web", Path: "/opt/app"},       // not on a volume
		{Container: "gone", Path: "/usr/share/x"},  // unknown container
		{Container: "bad name!", Path: "/usr/x/y"}, // invalid name
	} {
		c.Op = protocol.WebFilesOpList
		if r := a.handleWebFiles(webReq(t, c)); r.Error == "" {
			t.Errorf("%+v must fail", c)
		}
	}
	s := a.handleWebFiles(webReq(t, protocol.WebFilesRequest{Op: protocol.WebFilesOpSuggest}))
	var got []string
	for _, x := range s.Suggestions {
		got = append(got, x.Source+":"+x.Container+":"+x.Path)
	}
	// /etc/nginx is never a web root, not even as a volume.
	want := []string{"nginx::/var/www/blog", "docker:web:/usr/share/nginx/html"}
	if !slices.Equal(got, want) {
		t.Errorf("suggestions:\n got %v\nwant %v", got, want)
	}
}

func TestMapToMount(t *testing.T) {
	m := []dockerMount{{Source: "/a", Destination: "/data"}, {Source: "/b", Destination: "/data/www"}}
	for in, want := range map[string]string{"/data/x": "/a/x", "/data/www/site": "/b/site", "/data/www": "/b", "/database": ""} {
		got, ok := mapToMount(m, in)
		if (want == "") == ok || (ok && got.String() != want) {
			t.Errorf("mapToMount(%q) = %q %v", in, got, ok)
		}
	}
}

// A container can write in its own volume, so a directory on the way to the
// approved one may turn into a link; it must not lead out of the volume.
func TestWebFilesLinkInVolume(t *testing.T) {
	f := newFakeDockerAPI(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"Mounts":[{"Source":"/srv/vol","Destination":"/data"}]}`))
	})
	writeWebFiles(t, f.root, map[string]string{"srv/vol/site/html/index.html": "own", "srv/other/html/index.html": "other", "etc/app/html/index.html": "secret"})
	a := &Agent{Root: f.root}
	list := protocol.WebFilesRequest{Op: protocol.WebFilesOpList, Container: "web", Path: "/data/site/html"}
	read := protocol.WebFilesRequest{Op: protocol.WebFilesOpRead, Container: "web", Path: "/data/site/html", File: "index.html"}
	if r := a.handleWebFiles(webReq(t, read)); r.Error != "" || string(r.Data) != "own" {
		t.Fatalf("read before: %+v", r)
	}
	link := filepath.Join(f.root, "srv/vol/site")
	for _, to := range []string{"srv/other", "etc/app"} {
		if err := os.RemoveAll(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(f.root, to), link); err != nil {
			t.Fatal(err)
		}
		if r := a.handleWebFiles(webReq(t, list)); r.Error == "" || len(r.Files) > 0 {
			t.Errorf("list through a link to %s: %+v", to, r)
		}
		if r := a.handleWebFiles(webReq(t, read)); r.Error == "" || len(r.Data) > 0 {
			t.Errorf("read through a link to %s: %+v", to, r)
		}
		// The same directory approved on the host.
		if r := a.handleWebFiles(webReq(t, protocol.WebFilesRequest{Op: protocol.WebFilesOpList, Path: "/srv/vol/site/html"})); r.Error == "" {
			t.Errorf("host list through a link to %s: %+v", to, r)
		}
	}
}

// A moved Docker directory (the source of a volume behind a link) still works.
func TestWebFilesVolumeBehindLink(t *testing.T) {
	f := newFakeDockerAPI(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"Mounts":[{"Source":"/var/lib/docker/volumes/site/_data","Destination":"/html"}]}`))
	})
	writeWebFiles(t, f.root, map[string]string{"mnt/docker/volumes/site/_data/index.html": "x"})
	if err := os.MkdirAll(filepath.Join(f.root, "var/lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.root, "mnt/docker"), filepath.Join(f.root, "var/lib/docker")); err != nil {
		t.Fatal(err)
	}
	a := &Agent{Root: f.root}
	r := a.handleWebFiles(webReq(t, protocol.WebFilesRequest{Op: protocol.WebFilesOpList, Container: "web", Path: "/html"}))
	if r.Error != "" || len(r.Files) != 1 {
		t.Errorf("volume behind a link: %+v", r)
	}
}
