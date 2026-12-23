// Package webui serveert de webinterface. De Next.js-app in web/ wordt als
// static export gebouwd en naar dist/ gekopieerd (make web), zodat hij in de
// server-binary wordt ingebed.
package webui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
)

//go:embed all:dist
var dist embed.FS

const placeholder = `<!doctype html><html lang="en"><meta charset="utf-8"><title>ClusterForge</title>
<body style="font-family:sans-serif;max-width:40rem;margin:4rem auto">
<h1>ClusterForge</h1><p>The web interface is not built into this binary.
Run <code>make web</code> and build the server again, or use the Next.js dev server.</p></body></html>`

// Handler serveert de ingebedde bestanden. Paden zonder bestand krijgen de
// 404-pagina van de export.
func Handler() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return handler(sub)
}

// handler serves the files in sub (the export).
func handler(sub fs.FS) http.Handler {
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(placeholder))
		})
	}
	notFound, _ := fs.ReadFile(sub, "404.html")
	policies := pagePolicies(sub)
	gz := &gzipCache{fsys: sub}
	tags := &tagCache{fsys: sub}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := resolve(sub, strings.TrimPrefix(path.Clean(r.URL.Path), "/"))
		if p == "" {
			w.Header().Set("Content-Security-Policy", policies["404.html"])
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write(notFound)
			return
		}
		if strings.HasPrefix(p, "_next/static/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if csp, ok := policies[p]; ok {
			w.Header().Set("Content-Security-Policy", csp)
		}
		// Embedded files have no time, so a content hash tells the browser
		// that the page it has is still the current one.
		tag := tags.get(p)
		if compressible(p) {
			w.Header().Add("Vary", "Accept-Encoding")
			if acceptsGzip(r) {
				if b, ok := gz.get(p); ok {
					serveGzip(w, r, p, tag, b)
					return
				}
			}
		}
		if tag != "" {
			w.Header().Set("ETag", `"`+tag+`"`)
		}
		serveFile(w, r, sub, p)
	})
}

// resolve zoekt het bestand bij een pad: het pad zelf, dan pad.html (zo
// exporteert Next.js /login), dan pad/index.html. Mappen zelf worden nooit
// als lijst getoond. Een lege string betekent: niet gevonden.
func resolve(fsys fs.FS, p string) string {
	if p == "" || p == "." {
		return "index.html"
	}
	if fi, err := fs.Stat(fsys, p); err == nil && !fi.IsDir() {
		return p
	}
	if fi, err := fs.Stat(fsys, p+".html"); err == nil && !fi.IsDir() {
		return p + ".html"
	}
	if fi, err := fs.Stat(fsys, path.Join(p, "index.html")); err == nil && !fi.IsDir() {
		return path.Join(p, "index.html")
	}
	return ""
}

// serveFile serveert één bestand. http.FileServer is hier onhandig: die stuurt
// /index.html door naar / en zou zo een lus maken.
func serveFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	f, err := fsys.Open(name)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, name, fi.ModTime(), rs)
}

// gzipCache keeps the gzip form of each embedded text file, made once on
// first use: the files never change while the server runs.
type gzipCache struct {
	fsys  fs.FS
	mu    sync.Mutex
	files map[string][]byte
}

func (c *gzipCache) get(name string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if b, ok := c.files[name]; ok {
		return b, b != nil
	}
	if c.files == nil {
		c.files = map[string][]byte{}
	}
	raw, err := fs.ReadFile(c.fsys, name)
	if err != nil || len(raw) < minGzip {
		c.files[name] = nil
		return nil, false
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	c.files[name] = buf.Bytes()
	return buf.Bytes(), true
}

// tagCache keeps a hash of the content of each file, made once on first use.
type tagCache struct {
	fsys fs.FS
	tags sync.Map
}

func (c *tagCache) get(name string) string {
	if t, ok := c.tags.Load(name); ok {
		return t.(string)
	}
	raw, err := fs.ReadFile(c.fsys, name)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	t := hex.EncodeToString(sum[:12])
	c.tags.Store(name, t)
	return t
}

// matches reads If-None-Match. A proxy may have made the tag weak (W/).
func matches(header, etag string) bool {
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || strings.TrimPrefix(t, "W/") == etag {
			return true
		}
	}
	return false
}

// minGzip: smaller files are not worth compressing.
const minGzip = 1024

// compressible says whether a file is text that gzip shrinks.
func compressible(name string) bool {
	switch path.Ext(name) {
	case ".html", ".js", ".mjs", ".css", ".json", ".svg", ".txt", ".map", ".webmanifest":
		return true
	}
	return false
}

// acceptsGzip reads Accept-Encoding; "gzip;q=0" refuses it.
func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		enc, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(enc), "gzip") && strings.TrimSpace(enc) != "*" {
			continue
		}
		q := strings.ReplaceAll(strings.TrimSpace(params), " ", "")
		return q != "q=0" && q != "q=0.0" && q != "q=0.00" && q != "q=0.000"
	}
	return false
}

// serveGzip sends the compressed form of name, without range support (a
// range of a gzip stream is not useful to a browser).
func serveGzip(w http.ResponseWriter, r *http.Request, name, tag string, b []byte) {
	ct := mime.TypeByExtension(path.Ext(name))
	if ct == "" {
		ct = "application/octet-stream"
	}
	h := w.Header()
	if tag != "" {
		etag := `"` + tag + `-gz"`
		h.Set("ETag", etag)
		if matches(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	h.Set("Content-Type", ct)
	h.Set("Content-Encoding", "gzip")
	h.Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(b)
	}
}
