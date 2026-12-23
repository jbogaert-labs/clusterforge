package httpapi

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/Jonasz1996/clusterforge/internal/branding"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// The house style: an accent colour, a logo and a background, set by an
// administrator and shown to everyone, on the sign-in page too.

func (s *Server) brandingReady(w http.ResponseWriter) bool {
	if s.branding == nil {
		writeError(w, http.StatusNotFound, "not_found", "huisstijl is hier niet beschikbaar")
		return false
	}
	return true
}

// GetBranding is public: the sign-in page shows the logo and colour too.
func (s *Server) GetBranding(w http.ResponseWriter, r *http.Request) {
	if !s.brandingReady(w) {
		return
	}
	v, err := s.branding.Get(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) PutBranding(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.brandingReady(w) {
		return
	}
	var in branding.Settings
	if !decode(w, r, &in) {
		return
	}
	v, err := s.branding.Save(r.Context(), events.User(p.User.ID), &p.User.ID, in)
	s.brandingResult(w, r, v, err)
}

func (s *Server) GetBrandingPalette(w http.ResponseWriter, r *http.Request, params gen.GetBrandingPaletteParams) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	pal, err := branding.NewPalette(params.Accent)
	var ve *branding.ValidationError
	if errors.As(err, &ve) {
		writeError(w, http.StatusBadRequest, "validation", ve.Msg)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, pal)
}

func (s *Server) UploadBrandingImage(w http.ResponseWriter, r *http.Request, part string) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.brandingReady(w) {
		return
	}
	max, known := branding.MaxSize[branding.Part(part)]
	if !known {
		writeError(w, http.StatusBadRequest, "validation", "alleen het logo en de achtergrond zijn een afbeelding")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(max)))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("bestand te groot: hoogstens %d MB", max>>20))
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	v, err := s.branding.SetImage(r.Context(), events.User(p.User.ID), &p.User.ID, branding.Part(part), data)
	s.brandingResult(w, r, v, err)
}

func (s *Server) ResetBranding(w http.ResponseWriter, r *http.Request, part string) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.brandingReady(w) {
		return
	}
	v, err := s.branding.Reset(r.Context(), events.User(p.User.ID), &p.User.ID, part)
	s.brandingResult(w, r, v, err)
}

func (s *Server) brandingResult(w http.ResponseWriter, r *http.Request, v branding.View, err error) {
	var ve *branding.ValidationError
	if errors.As(err, &ve) {
		writeError(w, http.StatusBadRequest, "validation", ve.Msg)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// brandingImage serves the logo or the background, outside /api/v1 so that a
// browser may keep it: the address carries the version (?v=), which changes
// with every change.
func (s *Server) brandingImage(w http.ResponseWriter, r *http.Request) {
	part := branding.Part(chi.URLParam(r, "part"))
	if s.branding == nil || (part != branding.Logo && part != branding.Background) {
		http.NotFound(w, r)
		return
	}
	data, ct, at, ok, err := s.branding.Image(r.Context(), part)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", "inline")
	h.Set("ETag", `"`+strconv.FormatInt(at.UnixMilli(), 36)+`"`)
	if r.URL.Query().Get("v") != "" {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	// ServeContent answers If-None-Match and ranges; the type is fixed above
	// from the checked first bytes, never sniffed from the data.
	http.ServeContent(w, r, "", at, bytes.NewReader(data))
}
