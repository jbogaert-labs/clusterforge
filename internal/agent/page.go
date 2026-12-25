package agent

// Pagina van een app voor cssthema (protocol.WebOpPage): de agent vraagt de
// pagina op bij de dienst op 127.0.0.1, met de publieke hostnaam als Host,
// en geeft de HTML met de gelinkte CSS (en wat afbeeldingen en fonts uit die
// CSS) als zip terug. De bestanden staan in de zip op hun pad op de server
// (/static/app.css wordt static/app.css), zodat relatieve url(...) in de CSS
// blijven kloppen; de links in de HTML wijzen naar die paden.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

var (
	pageLinkRe   = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	pageAttrRe   = regexp.MustCompile(`(?is)([a-z][a-z0-9:_-]*)\s*=\s*("[^"]*"|'[^']*'|[^\s"'>]+)`)
	pageBaseRe   = regexp.MustCompile(`(?is)<base\b[^>]*\bhref\s*=\s*["']([^"']+)["']`)
	pageImportRe = regexp.MustCompile(`(?i)@import\s+(?:url\(\s*)?["']?([^"')\s;]+)["']?\s*\)?[^;]*;`)
	pageURLRe    = regexp.MustCompile(`(?i)url\(\s*(?:"([^"]*)"|'([^']*)'|([^)'"\s]*))\s*\)`)
	pageZipPath  = regexp.MustCompile(`[^A-Za-z0-9._~/-]`)
	pageScriptRe = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script\s*>`)
	pageStyleRe  = regexp.MustCompile(`(?is)<(style|noscript|template)\b[^>]*>.*?</(style|noscript|template)\s*>`)
	pageTagRe    = regexp.MustCompile(`(?s)<[^>]*>`)
	pageHeadRe   = regexp.MustCompile(`(?is)<head\b.*?</head\s*>`)
	// Scripts op dezelfde host en de CSS-bestanden die ze pas later laden (code-splitting:
	// Vite, webpack). Zo ziet cssthema na een app-update ook die regels.
	pageScriptSrcRe = regexp.MustCompile(`(?is)<script\b[^>]*\bsrc\s*=\s*["']([^"']+)["']`)
	pageLaterCSSRe  = regexp.MustCompile("[\"'`]((?:\\.{0,2}/)?[A-Za-z0-9_./-]+\\.css)(?:\\?[^\"'`\\s]*)?[\"'`]")
	pageHeadEndRe   = regexp.MustCompile(`(?i)</head\s*>`)
)

// Grenzen voor de CSS die scripts pas later laden: niet meer dan zoveel scripts lezen, en
// stoppen zodra alle CSS samen zo groot is (de zip mag gecomprimeerd 640 kB zijn).
const (
	maxLaterScripts  = 8
	maxLaterSheets   = 15
	maxLaterCSSBytes = 1536 << 10
)

// pageAssetExt zijn de afbeeldingen en fonts die mee mogen.
var pageAssetExt = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".avif": true, ".svg": true,
	".ico": true, ".woff": true, ".woff2": true, ".ttf": true, ".otf": true,
}

type pageFetcher struct {
	client *http.Client
	host   string
	scheme string
}

func (a *Agent) page(ctx context.Context, p protocol.WebPage) (*protocol.PageResult, error) {
	scheme := "http"
	if p.HTTPS {
		scheme = "https"
	}
	dial := a.webDial
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(p.Port))
	f := &pageFetcher{host: p.Host, scheme: scheme, client: &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			// Altijd de dienst op deze node, wat de URL ook zegt.
			DialContext:     func(ctx context.Context, network, _ string) (net.Conn, error) { return dial(ctx, network, addr) },
			TLSClientConfig: &tls.Config{ServerName: p.Host, InsecureSkipVerify: true}, //nolint:gosec // 127.0.0.1, eigen dienst
			IdleConnTimeout: 10 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	// De bestanden van één pagina delen de verbindingen; daarna gaan ze dicht.
	defer f.client.CloseIdleConnections()
	return f.capture(ctx, p.Path)
}

func (f *pageFetcher) get(ctx context.Context, u *url.URL, limit int64, accept string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) ClusterForge-cssthema/1")
	req.Header.Set("Accept", accept)
	// Zoals NPM hem doorgeeft: de app ziet de publieke host en https.
	req.Header.Set("X-Forwarded-Host", f.host)
	req.Header.Set("X-Forwarded-Proto", "https")
	res, err := f.client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("de app antwoordt niet: %w", unwrapURLError(err))
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return res, nil, err
	}
	if int64(len(body)) > limit {
		return res, nil, fmt.Errorf("%s is groter dan %d kB", u.Path, limit>>10)
	}
	return res, body, nil
}

// sameHost geeft de URL als hij op dezelfde host blijft.
func (f *pageFetcher) sameHost(base *url.URL, ref string) (*url.URL, bool) {
	ref = strings.TrimSpace(html.UnescapeString(ref))
	if ref == "" || strings.HasPrefix(ref, "data:") || strings.HasPrefix(ref, "#") {
		return nil, false
	}
	u, err := base.Parse(ref)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Hostname(), f.host) {
		return nil, false
	}
	u.Scheme, u.Host, u.Fragment = f.scheme, f.host, ""
	return u, true
}

// zipName is de plaats van een bestand in de zip: zijn pad op de server.
// Een stylesheet met een query (app.css?v=3) krijgt een eigen naam; een
// afbeelding of font niet, want cssthema zoekt url(x.woff2?v=3) als x.woff2.
func zipName(u *url.URL) string { return zipNameQ(u, true) }

func assetName(u *url.URL) string { return zipNameQ(u, false) }

func zipNameQ(u *url.URL, withQuery bool) string {
	p := path.Clean("/" + u.Path)
	if p == "/" || strings.HasSuffix(u.Path, "/") {
		p = path.Join(p, "index")
	}
	name := pageZipPath.ReplaceAllString(strings.TrimPrefix(p, "/"), "_")
	if withQuery && u.RawQuery != "" {
		sum := sha256.Sum256([]byte(u.RawQuery))
		ext := path.Ext(name)
		name = strings.TrimSuffix(name, ext) + "-" + hex.EncodeToString(sum[:4]) + ext
	}
	// index.html is de pagina zelf; info.json zou cssthema voor een
	// capture-zip houden.
	if name == "index.html" || path.Base(name) == "info.json" {
		name = "_" + name
	}
	return name
}

func (f *pageFetcher) capture(ctx context.Context, start string) (*protocol.PageResult, error) {
	cur, err := url.Parse(f.scheme + "://" + f.host + start)
	if err != nil {
		return nil, err
	}
	out := &protocol.PageResult{}
	var body []byte
	for hop := 0; ; hop++ {
		res, b, err := f.get(ctx, cur, protocol.MaxPageHTML, "text/html,application/xhtml+xml;q=0.9,*/*;q=0.5")
		if err != nil {
			return nil, err
		}
		out.Status, out.Server = res.StatusCode, res.Header.Get("Server")
		if res.StatusCode >= 300 && res.StatusCode < 400 {
			loc := res.Header.Get("Location")
			next, err := cur.Parse(loc)
			if loc == "" || err != nil {
				return nil, fmt.Errorf("doorverwijzing zonder geldig adres (%d)", res.StatusCode)
			}
			if !strings.EqualFold(next.Hostname(), f.host) {
				out.OffHost = next.Scheme + "://" + next.Host + next.Path
				out.FinalPath = cur.RequestURI()
				return out, nil
			}
			if hop >= protocol.MaxPageRedirects {
				return nil, fmt.Errorf("meer dan %d doorverwijzingen", protocol.MaxPageRedirects)
			}
			next.Scheme, next.Host = f.scheme, f.host
			cur = next
			continue
		}
		body = b
		break
	}
	out.FinalPath = cur.RequestURI()
	if out.Status >= 400 {
		return out, fmt.Errorf("de app gaf http %d op %s", out.Status, out.FinalPath)
	}
	if !bytes.Contains(bytes.ToLower(body[:min(len(body), 4096)]), []byte("<")) {
		return out, fmt.Errorf("%s gaf geen HTML", out.FinalPath)
	}
	out.Title = pageTitle(body)
	out.Shell = isShell(body)
	base := cur
	if m := pageBaseRe.FindSubmatch(body); m != nil {
		if b, err := cur.Parse(html.UnescapeString(string(m[1]))); err == nil {
			base = b
		}
	}

	type file struct {
		name string
		data []byte
	}
	var sheets []file
	seen := map[string]bool{}
	var assets []*url.URL
	assetSeen := map[string]bool{}
	var addSheet func(u *url.URL, depth int) (string, bool)
	addSheet = func(u *url.URL, depth int) (string, bool) {
		name := zipName(u)
		if seen[name] {
			return name, true
		}
		if len(sheets) >= protocol.MaxPageSheets {
			out.Missing = append(out.Missing, u.Path+" (te veel stylesheets)")
			return "", false
		}
		res, css, err := f.get(ctx, u, protocol.MaxPageSheet, "text/css,*/*;q=0.1")
		if err != nil || res.StatusCode != http.StatusOK {
			var why string
			if err != nil {
				why = err.Error()
			} else {
				why = "http " + strconv.Itoa(res.StatusCode)
			}
			out.Missing = append(out.Missing, u.Path+" ("+why+")")
			return "", false
		}
		seen[name] = true
		idx := len(sheets)
		sheets = append(sheets, file{name, nil})
		// @import op dezelfde host: mee in de zip, met een relatief pad.
		if depth < 3 {
			css = pageImportRe.ReplaceAllFunc(css, func(m []byte) []byte {
				sub := pageImportRe.FindSubmatch(m)
				iu, ok := f.sameHost(u, string(sub[1]))
				if !ok {
					return m
				}
				if n, ok := addSheet(iu, depth+1); ok {
					return bytes.Replace(m, sub[1], []byte(relPath(name, n)), 1)
				}
				return m
			})
		}
		for _, m := range pageURLRe.FindAllSubmatch(css, -1) {
			ref := string(m[1]) + string(m[2]) + string(m[3])
			au, ok := f.sameHost(u, ref)
			if !ok || !pageAssetExt[strings.ToLower(path.Ext(au.Path))] {
				continue
			}
			// Absolute paden (/fonts/x.woff2) relatief maken, zodat ze in
			// de zip naast de CSS gevonden worden.
			if strings.HasPrefix(ref, "/") {
				css = bytes.ReplaceAll(css, []byte(ref), []byte(relPath(name, assetName(au))))
			}
			if key := assetName(au); !assetSeen[key] {
				assetSeen[key] = true
				assets = append(assets, au)
			}
		}
		sheets[idx].data = css
		return name, true
	}

	page := pageLinkRe.ReplaceAllFunc(body, func(tag []byte) []byte {
		attrs := map[string]string{}
		for _, m := range pageAttrRe.FindAllSubmatch(tag, -1) {
			k := strings.ToLower(string(m[1]))
			v := string(m[2])
			if len(v) > 1 && (v[0] == '"' || v[0] == '\'') {
				v = v[1 : len(v)-1]
			}
			if _, ok := attrs[k]; !ok {
				attrs[k] = v
			}
		}
		rel := " " + strings.ToLower(attrs["rel"]) + " "
		preload := strings.Contains(rel, " preload ") && strings.EqualFold(attrs["as"], "style")
		if (!strings.Contains(rel, " stylesheet ") && !preload) || attrs["href"] == "" {
			return tag
		}
		u, ok := f.sameHost(base, attrs["href"])
		if !ok {
			if !strings.HasPrefix(attrs["href"], "data:") {
				out.Missing = append(out.Missing, attrs["href"]+" (andere host)")
			}
			return tag
		}
		name, ok := addSheet(u, 0)
		if !ok {
			return tag
		}
		media := ""
		if m := attrs["media"]; m != "" && !strings.ContainsAny(m, `"<>`) {
			media = ` media="` + m + `"`
		}
		return []byte(`<link rel="stylesheet" href="` + name + `"` + media + `>`)
	})

	// CSS die de app pas later laadt (een route, een dialoog): uit de scripts op dezelfde
	// host. Wat niet bestaat is een gok die niet uitkwam, geen ontbrekende stylesheet.
	size := 0
	for _, sh := range sheets {
		size += len(sh.data)
	}
	var later []string
	scripts := 0
	for _, m := range pageScriptSrcRe.FindAllSubmatch(body, -1) {
		if scripts >= maxLaterScripts || len(later) >= maxLaterSheets || size >= maxLaterCSSBytes {
			break
		}
		su, ok := f.sameHost(base, html.UnescapeString(string(m[1])))
		if !ok || !strings.HasSuffix(strings.ToLower(su.Path), ".js") {
			continue
		}
		scripts++
		res, js, err := f.get(ctx, su, protocol.MaxPageHTML, "*/*")
		if err != nil || res.StatusCode != http.StatusOK {
			continue
		}
		for _, cm := range pageLaterCSSRe.FindAllSubmatch(js, -1) {
			if len(later) >= maxLaterSheets || size >= maxLaterCSSBytes {
				break
			}
			ref := string(cm[1])
			// Vite schrijft "assets/x.css" ten opzichte van de basis van de app.
			cu, ok := f.sameHost(base, ref)
			if !ok || seen[zipName(cu)] {
				continue
			}
			missing := len(out.Missing)
			name, ok := addSheet(cu, 0)
			out.Missing = out.Missing[:missing]
			if !ok {
				continue
			}
			later = append(later, name)
			size += len(sheets[len(sheets)-1].data)
		}
	}
	if len(later) > 0 {
		var links bytes.Buffer
		for _, name := range later {
			links.WriteString(`<link rel="stylesheet" href="` + name + `" data-later>`)
		}
		if loc := pageHeadEndRe.FindIndex(page); loc != nil {
			page = append(page[:loc[0]:loc[0]], append(links.Bytes(), page[loc[0]:]...)...)
		} else {
			page = append(page, links.Bytes()...)
		}
	}

	sum := sha256.New()
	sum.Write(page)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	put := func(name string, data []byte) error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	if err := put("index.html", page); err != nil {
		return nil, err
	}
	for _, s := range sheets {
		sum.Write([]byte("\x00" + s.name + "\x00"))
		sum.Write(s.data)
		if err := put(s.name, s.data); err != nil {
			return nil, err
		}
	}
	if err := zw.Flush(); err != nil {
		return nil, err
	}
	if buf.Len() > protocol.MaxPageZip {
		return out, fmt.Errorf("de pagina met haar CSS is gecomprimeerd %d kB; hoogstens %d kB", buf.Len()>>10, protocol.MaxPageZip>>10)
	}
	out.Sheets = len(sheets)
	// Afbeeldingen en fonts zolang ze passen; ze tellen niet mee in de
	// controlesom (een nieuwe versie van de app verandert ook de CSS).
	for _, au := range assets {
		if out.Assets >= protocol.MaxPageAssets {
			out.Skipped++
			continue
		}
		res, data, err := f.get(ctx, au, protocol.MaxPageAsset, "*/*")
		if err != nil || res.StatusCode != http.StatusOK || buf.Len()+len(data)+512 > protocol.MaxPageZip {
			out.Skipped++
			continue
		}
		if err := put(assetName(au), data); err != nil {
			return nil, err
		}
		if err := zw.Flush(); err != nil {
			return nil, err
		}
		out.Assets++
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if buf.Len() > protocol.MaxPageZip {
		return out, fmt.Errorf("de zip is %d kB; hoogstens %d kB", buf.Len()>>10, protocol.MaxPageZip>>10)
	}
	out.Zip = buf.Bytes()
	out.SHA256 = hex.EncodeToString(sum.Sum(nil))
	if len(out.Missing) > 20 {
		out.Missing = out.Missing[:20]
	}
	return out, nil
}

// relPath is het pad van to gezien vanuit de map van from (beide in de zip).
func relPath(from, to string) string {
	fromDir := strings.Split(path.Dir(from), "/")
	if path.Dir(from) == "." {
		fromDir = nil
	}
	parts := strings.Split(to, "/")
	i := 0
	for i < len(fromDir) && i < len(parts)-1 && fromDir[i] == parts[i] {
		i++
	}
	var b []string
	for range fromDir[i:] {
		b = append(b, "..")
	}
	return strings.Join(append(b, parts[i:]...), "/")
}

// isShell: een single-page app zonder inhoud in de HTML (alleen een lege
// <div id="root"> en scripts). Gemeten: minder dan 40 tekens zichtbare tekst
// in de body en minstens één script.
func isShell(body []byte) bool {
	if !pageScriptRe.Match(body) {
		return false
	}
	b := pageHeadRe.ReplaceAll(body, nil)
	b = pageScriptRe.ReplaceAll(b, nil)
	b = pageStyleRe.ReplaceAll(b, nil)
	b = pageTagRe.ReplaceAll(b, []byte(" "))
	text := strings.Join(strings.Fields(html.UnescapeString(string(b))), " ")
	return len(text) < 40
}
