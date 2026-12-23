package httpapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/locale"
)

// localeHeader draagt de taal van de webinterface (X-CF-Locale, zie
// web/src/lib/api/client.ts). Zonder header blijft alles Nederlands, zoals
// voor een API-token of een script.
const localeHeader = "X-CF-Locale"

// maxLocalizeBytes: een groter JSON-antwoord gaat ongewijzigd door.
const maxLocalizeBytes = 16 << 20

// localize vertaalt de teksten van de server in een JSON-antwoord naar de
// taal van de webinterface (meertaligheid): foutmeldingen,
// samenvattingen in het logboek, controles en uitleg. Alleen tekenreeksen
// met een spatie komen in aanmerking (geen id's of statuswaarden), en
// alleen wat de catalogus kent (internal/locale/catalog).
func localize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lang := requestLang(r)
		if lang == "nl" || r.Header.Get("Upgrade") != "" ||
			strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			next.ServeHTTP(w, r)
			return
		}
		lw := &localizeWriter{ResponseWriter: w, lang: lang}
		next.ServeHTTP(lw, r)
		lw.finish()
	})
}

// requestLang is the language of the web interface for this request: the
// X-CF-Locale header or the lang query parameter, and nl without either or
// for an unknown language.
func requestLang(r *http.Request) string {
	lang := r.Header.Get(localeHeader)
	if lang == "" {
		lang = r.URL.Query().Get("lang")
	}
	if lang == "" || !locale.Valid(lang) {
		return "nl"
	}
	return lang
}

type localizeWriter struct {
	http.ResponseWriter
	lang   string
	status int
	// mode: 0 nog niets, 1 bufferen (JSON), 2 doorgeven.
	mode int
	buf  bytes.Buffer
}

func (w *localizeWriter) WriteHeader(status int) {
	if w.mode != 0 {
		return
	}
	w.status = status
	ct := w.Header().Get("Content-Type")
	if strings.HasPrefix(ct, "application/json") && w.Header().Get("Content-Encoding") == "" && status != http.StatusNoContent {
		w.mode = 1
		return
	}
	w.mode = 2
	w.ResponseWriter.WriteHeader(status)
}

func (w *localizeWriter) Write(b []byte) (int, error) {
	if w.mode == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.mode == 2 {
		return w.ResponseWriter.Write(b)
	}
	if w.buf.Len()+len(b) > maxLocalizeBytes {
		w.passthrough()
		return w.ResponseWriter.Write(b)
	}
	return w.buf.Write(b)
}

// passthrough stopt met bufferen: wat er al is gaat onvertaald weg.
func (w *localizeWriter) passthrough() {
	if w.mode != 1 {
		return
	}
	w.mode = 2
	w.Header().Del("Content-Length")
	w.ResponseWriter.WriteHeader(w.status)
	_, _ = w.ResponseWriter.Write(w.buf.Bytes())
	w.buf.Reset()
}

// Flush: een stroom (zoals de assistent) gaat onvertaald door.
func (w *localizeWriter) Flush() {
	if w.mode == 0 {
		w.WriteHeader(http.StatusOK)
	}
	w.passthrough()
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *localizeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := w.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("hijack niet ondersteund")
}

func (w *localizeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *localizeWriter) finish() {
	if w.mode != 1 {
		return
	}
	out := w.buf.Bytes()
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err == nil {
		if nv, changed := localizeValue(w.lang, v); changed {
			var b bytes.Buffer
			if err := json.NewEncoder(&b).Encode(nv); err == nil {
				out = b.Bytes()
			}
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.ResponseWriter.WriteHeader(w.status)
	_, _ = w.ResponseWriter.Write(out)
}

// fixedValues are the fields in the audit log whose values come from a fixed
// list in the code and not from a user.
var fixedValues = map[string]bool{"environment": true, "type": true, "lifecycle": true, "state": true, "strength": true, "kind": true, "status": true}

// localizeValue vertaalt de tekenreeksen in een JSON-waarde (geen
// sleutels).
func localizeValue(lang string, v any) (any, bool) {
	switch x := v.(type) {
	case string:
		if !strings.Contains(x, " ") {
			return x, false
		}
		t := locale.Translate(lang, x)
		return t, t != x
	case []any:
		changed := false
		for i, e := range x {
			if n, c := localizeValue(lang, e); c {
				x[i], changed = n, true
			}
		}
		return x, changed
	case map[string]any:
		changed := false
		for k, e := range x {
			// A label is always a text of the server, also when it is one
			// word ("Kwetsbaarheden"). The old and new value of a changed
			// field are only that for fields with a fixed set of values.
			if w, ok := e.(string); ok && (k == "label" || (k == "from" || k == "to") && fixedValues[fmt.Sprint(x["field"])]) {
				if t := locale.Translate(lang, w); t != w {
					x[k], changed = t, true
				}
				continue
			}
			if n, c := localizeValue(lang, e); c {
				x[k], changed = n, true
			}
		}
		return x, changed
	}
	return v, false
}
