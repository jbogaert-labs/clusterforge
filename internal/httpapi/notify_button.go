package httpapi

import (
	"errors"
	"io"
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/locale"
	"github.com/Jonasz1996/clusterforge/internal/meldknoppen"
)

// PressNotifyButton is public: the phone that shows the notification has no
// session, only the key of the button, which it sends as the body. The key
// names one action on one problem and works once (plugin meldknoppen).
func (s *Server) PressNotifyButton(w http.ResponseWriter, r *http.Request) {
	// The web app of ntfy sends the request from the browser, from the
	// address of the ntfy server. No cookie goes with it and none is used,
	// so any origin may read the answer.
	w.Header().Set("Access-Control-Allow-Origin", "*")
	// The phone names no language: answer in that of the server, as the
	// notification itself. With a language in the request the translation
	// of the API does it.
	say := func(msg string) string { return msg }
	if r.Header.Get(localeHeader) == "" && r.URL.Query().Get("lang") == "" {
		say = func(msg string) string { return locale.Translate(locale.Server(), msg) }
	}
	if s.buttons == nil {
		writeError(w, http.StatusNotFound, "not_found", say("niet gevonden"))
		return
	}
	if !s.buttonLimiter.allow(clientIP(r)) {
		w.Header().Set("Retry-After", "2")
		writeError(w, http.StatusTooManyRequests, "rate_limited", say("te veel knoppen na elkaar, probeer het straks opnieuw"))
		return
	}
	// One byte more than a key can be: a longer body is no key.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, meldknoppen.MaxKey+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_button", say(meldknoppen.ErrInvalid.Error()))
		return
	}
	res, err := s.buttons.Press(r.Context(), string(body))
	var refused *meldknoppen.Refused
	switch {
	case errors.Is(err, meldknoppen.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_button", say(err.Error()))
	case errors.Is(err, meldknoppen.ErrExpired):
		writeError(w, http.StatusGone, "button_expired", say(err.Error()))
	case errors.As(err, &refused):
		writeError(w, http.StatusConflict, "refused", say(refused.Msg))
	case err != nil:
		s.internalError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, gen.NotifyButtonResult{Message: say(res.Text)})
	}
}
