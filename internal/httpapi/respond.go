package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

const maxBodyBytes = 1 << 20

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, gen.Error{Code: code, Message: msg})
}

// statusClientClosedRequest is the status of a request the client dropped
// before the answer was ready (the code nginx logs for it). Nobody reads the
// answer; the status keeps the request out of the count of server errors.
const statusClientClosedRequest = 499

// clientGone says that the client dropped the request: the browser reloaded
// or closed the page, or replaced the request by a newer one. A deadline the
// server set itself is not that.
func clientGone(r *http.Request) bool {
	return errors.Is(r.Context().Err(), context.Canceled)
}

// decode leest een JSON-body met een maximale grootte en zonder onbekende velden.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	return decodeFrom(w, dec, v)
}

// decodeMax is decode with its own size limit, for requests that carry a file.
func decodeMax(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	return decodeFrom(w, json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)), v)
}

func decodeFrom(w http.ResponseWriter, dec *json.Decoder, v any) bool {
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "ongeldige JSON: "+err.Error())
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "bad_request", "body bevat meer dan één JSON-object")
		return false
	}
	// PostgreSQL cannot store a NUL character in text; without this check
	// such a request ends as an internal error instead of a clear 400.
	if hasNUL(reflect.ValueOf(v)) {
		writeError(w, http.StatusBadRequest, "bad_request", "ongeldige JSON: een tekst bevat een NUL-teken")
		return false
	}
	return true
}

// transferTime is how long one large upload or download may take in total. The
// server's own limits (30 s to read, 60 s to write) are too short for tens of
// megabytes over a slow line.
const transferTime = 15 * time.Minute

// allowSlowUpload gives this request transferTime to send its body. Call it
// after the caller is known, so that a stranger cannot hold a connection open.
func allowSlowUpload(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	end := time.Now().Add(transferTime)
	_ = rc.SetReadDeadline(end)
	_ = rc.SetWriteDeadline(end.Add(time.Minute))
}

// allowSlowDownload gives this response transferTime to reach the client.
func allowSlowDownload(w http.ResponseWriter) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(transferTime))
}

// hasNUL reports whether any string in v contains a NUL character.
func hasNUL(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String:
		return strings.IndexByte(v.String(), 0) >= 0
	case reflect.Pointer, reflect.Interface:
		return !v.IsNil() && hasNUL(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() && hasNUL(v.Field(i)) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
			return false // bytes, not text
		}
		for i := range v.Len() {
			if hasNUL(v.Index(i)) {
				return true
			}
		}
	case reflect.Map:
		it := v.MapRange()
		for it.Next() {
			if hasNUL(it.Key()) || hasNUL(it.Value()) {
				return true
			}
		}
	}
	return false
}
