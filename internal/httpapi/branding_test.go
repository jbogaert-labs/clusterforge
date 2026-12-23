package httpapi

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

type brandingView struct {
	Accent  *string `json:"accent"`
	Palette *struct {
		OnAccent string            `json:"on_accent"`
		Light    map[string]string `json:"light"`
	} `json:"palette"`
	Logo         bool   `json:"logo"`
	Background   bool   `json:"background"`
	BackgroundOn bool   `json:"background_on"`
	Version      string `json:"version"`
}

func (c *client) upload(path string, body []byte) (int, string) {
	c.t.Helper()
	req, _ := http.NewRequest("PUT", c.base+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-CSRF-Token", c.csrf)
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestBranding(t *testing.T) {
	e, c := adminClient(t)
	anon := e.client()

	// Without a choice: the default, for everyone, also without a session.
	var v brandingView
	if s := anon.do("GET", "/api/v1/branding", nil, &v); s != http.StatusOK || v.Accent != nil || v.Palette != nil || v.Logo || v.Background {
		t.Fatalf("default: %d %+v", s, v)
	}
	if s, _, _ := anon.get("/branding/logo"); s != http.StatusNotFound {
		t.Fatalf("logo without one: %d", s)
	}

	// Accent colour.
	var er apiErr
	if s := c.do("PUT", "/api/v1/branding", map[string]any{"accent": "red", "background_on": false}, &er); s != http.StatusBadRequest {
		t.Fatalf("bad colour: %d", s)
	}
	if s := c.do("PUT", "/api/v1/branding", map[string]any{"accent": "#FFDD00", "background_on": false}, &v); s != http.StatusOK ||
		v.Accent == nil || *v.Accent != "#ffdd00" || v.Palette == nil || v.Palette.OnAccent != "#0f0f0f" {
		t.Fatalf("accent: %d %+v", s, v)
	}
	if s := c.do("GET", "/api/v1/branding/palette?accent=%231d4ed8", nil, &v.Palette); s != http.StatusOK || v.Palette.OnAccent != "#ffffff" {
		t.Fatalf("preview: %d %+v", s, v.Palette)
	}

	// Uploads: only PNG, JPEG or WebP, by their first bytes, within the limit.
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	for name, body := range map[string][]byte{
		"svg":  []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`),
		"html": []byte(`<html><script>alert(1)</script>`),
		"gif":  []byte("GIF89a\x01\x00"),
	} {
		if s, body := c.upload("/api/v1/branding/logo", body); s != http.StatusBadRequest || !strings.Contains(body, "PNG") {
			t.Errorf("%s: %d %s", name, s, body)
		}
	}
	if s, body := c.upload("/api/v1/branding/logo", append(png, make([]byte, 1<<20)...)); s != http.StatusRequestEntityTooLarge {
		t.Errorf("logo over 1 MB: %d %s", s, body)
	}
	if s, body := c.upload("/api/v1/branding/accent", png); s != http.StatusBadRequest {
		t.Errorf("accent as image: %d %s", s, body)
	}
	if s, body := c.upload("/api/v1/branding/logo", png); s != http.StatusOK {
		t.Fatalf("logo: %d %s", s, body)
	}
	if s, body := c.upload("/api/v1/branding/background", append(png, make([]byte, 2<<20)...)); s != http.StatusOK {
		t.Fatalf("background: %d %s", s, body)
	}
	if s := anon.do("GET", "/api/v1/branding", nil, &v); s != http.StatusOK || !v.Logo || !v.Background || !v.BackgroundOn {
		t.Fatalf("after uploads: %+v", v)
	}
	s, h, body := anon.get("/branding/logo?v=" + v.Version)
	if s != http.StatusOK || h.Get("Content-Type") != "image/png" || h.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(h.Get("Cache-Control"), "immutable") || body != string(png) {
		t.Fatalf("logo: %d %v", s, h)
	}

	req, _ := http.NewRequest("GET", anon.base+"/branding/logo?v="+v.Version, nil)
	req.Header.Set("If-None-Match", h.Get("ETag"))
	if resp, err := anon.http.Do(req); err != nil || resp.StatusCode != http.StatusNotModified {
		t.Fatalf("logo again: %v %v", resp, err)
	} else {
		_ = resp.Body.Close()
	}

	// Switching the background off keeps the image.
	if s := c.do("PUT", "/api/v1/branding", map[string]any{"accent": "#ffdd00", "background_on": false}, &v); s != http.StatusOK || !v.Background || v.BackgroundOn {
		t.Fatalf("background off: %+v", v)
	}

	// Only an administrator changes it.
	e.createUser("lezer", "een-lang-wachtwoord", store.UserRoleViewer)
	viewer := e.client()
	if s, _, _ := viewer.login("lezer", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatal("login viewer")
	}
	if s := viewer.do("PUT", "/api/v1/branding", map[string]any{"accent": "#000000", "background_on": false}, nil); s != http.StatusForbidden {
		t.Errorf("viewer sets the colour: %d", s)
	}
	if s, _ := viewer.upload("/api/v1/branding/logo", png); s != http.StatusForbidden {
		t.Errorf("viewer uploads a logo: %d", s)
	}
	if s := anon.do("DELETE", "/api/v1/branding/logo", nil, nil); s != http.StatusUnauthorized {
		t.Errorf("anonymous reset: %d", s)
	}

	// Reset per part.
	for _, part := range []string{"accent", "logo", "background"} {
		if s := c.do("DELETE", "/api/v1/branding/"+part, nil, &v); s != http.StatusOK {
			t.Fatalf("reset %s: %d", part, s)
		}
	}
	if v.Accent != nil || v.Logo || v.Background || v.BackgroundOn {
		t.Fatalf("after reset: %+v", v)
	}
	if a := c.audit("action=branding.changed"); len(a.Items) < 6 {
		t.Errorf("audit: %d entries", len(a.Items))
	}
}
