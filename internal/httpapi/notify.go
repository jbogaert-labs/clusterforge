package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/notify"
)

func (s *Server) notifyError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *notify.FieldError
	if errors.As(err, &fe) {
		writeError(w, http.StatusBadRequest, "invalid", fe.Msg)
		return
	}
	s.internalError(w, r, err)
}

func (s *Server) notifyOff(w http.ResponseWriter) bool {
	if s.notify == nil {
		writeError(w, http.StatusNotFound, "not_found", "meldingen staan uit op deze server")
		return true
	}
	return false
}

func (s *Server) GetNotify(w http.ResponseWriter, r *http.Request) {
	if s.notifyOff(w) {
		return
	}
	st, err := s.notify.Settings(r.Context())
	if err != nil {
		s.notifyError(w, r, err)
		return
	}
	s.writeNotify(w, r, st)
}

func (s *Server) UpdateNotify(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || s.notifyOff(w) {
		return
	}
	var in gen.NotifyInput
	if !decode(w, r, &in) {
		return
	}
	var chans []notify.ChannelInput
	for _, c := range in.Channels {
		ci := notify.ChannelInput{Kind: string(c.Kind)}
		if c.Id != nil {
			ci.ID = *c.Id
		}
		if c.Name != nil {
			ci.Name = *c.Name
		}
		if c.Url != nil {
			ci.URL = *c.Url
		}
		if c.Token != nil {
			ci.Token = *c.Token
		}
		if c.MinLevel != nil {
			ci.MinLevel = string(*c.MinLevel)
		}
		if c.Digests != nil {
			ci.Digests = string(*c.Digests)
		}
		if c.Reminders != nil {
			ci.Reminders = string(*c.Reminders)
		}
		if c.Quiet != nil {
			ci.Quiet = string(*c.Quiet)
		}
		chans = append(chans, ci)
	}
	var extra map[string]notify.Secret
	if in.FromCrowdsec != nil && *in.FromCrowdsec && s.crowdsec != nil {
		cs, sec, err := s.crowdsec.NotifyChannels(r.Context())
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "de kanalen van CrowdSec zijn niet te lezen: "+err.Error())
			return
		}
		extra = map[string]notify.Secret{}
		for _, c := range cs {
			id := "cs-" + c.ID
			if slices.ContainsFunc(chans, func(x notify.ChannelInput) bool { return x.ID == id }) {
				continue
			}
			if v, ok := sec[c.ID]; ok {
				extra[id] = v
				chans = append(chans, notify.ChannelInput{ID: id, Kind: c.Kind, Name: c.Name})
			}
		}
	}
	ru := in.Rules
	uid := p.User.ID
	st, err := s.notify.Update(r.Context(), events.User(p.User.ID), &uid, notify.Rules{
		Incidents: string(ru.Incidents), Resolved: ru.Resolved, Lab: ru.Lab, Failures: ru.Failures, Certificates: ru.Certificates,
		QuietFrom: ru.QuietFrom, QuietTo: ru.QuietTo, Link: ru.Link,
		// Zonder waarde (oudere webinterface) blijft "dienst plat" aan.
		ServiceDown:  ru.ServiceDown == nil || *ru.ServiceDown,
		ZabbixFrom:   zabbixFrom(ru.ZabbixFrom),
		RemindRed:    zabbixFrom(ru.RemindRed),
		RemindRepeat: ru.RemindRepeat != nil && *ru.RemindRepeat,
		Daily:        ru.Daily != nil && *ru.Daily,
		Weekly:       ru.Weekly != nil && *ru.Weekly,
		Bundle:       bundleRule(ru.Bundle),
	}, chans, extra)
	if err != nil {
		s.notifyError(w, r, err)
		return
	}
	s.writeNotify(w, r, st)
}

func (s *Server) TestNotify(w http.ResponseWriter, r *http.Request, params gen.TestNotifyParams) {
	if _, ok := requireAdmin(w, r); !ok || s.notifyOff(w) {
		return
	}
	res, err := s.notify.Test(r.Context(), deref(params.Channel))
	if err != nil {
		s.notifyError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, gen.CrowdSecNotifyTest{Results: res})
}

// sendNotifyNow stuurt het dagoverzicht of de weekmelding meteen (backlog
// 37); de webinterface vraagt eerst een bevestiging.
func (s *Server) SendNotifyNow(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || s.notifyOff(w) {
		return
	}
	var in struct {
		Kind string `json:"kind"`
	}
	if !decode(w, r, &in) {
		return
	}
	res, err := s.notify.SendNow(r.Context(), events.User(p.User.ID), in.Kind)
	if errors.Is(err, notify.ErrNoSource) {
		writeError(w, http.StatusConflict, "unavailable", err.Error())
		return
	}
	if err != nil {
		s.notifyError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": res})
}

func (s *Server) writeNotify(w http.ResponseWriter, r *http.Request, st notify.Settings) {
	p, _ := principalFrom(r.Context())
	hide, err := s.hiddenEvents(r.Context(), p)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	muted := st.Rules.Muted
	if hide != nil {
		muted = withoutTitles(muted, hide)
	}
	if muted == nil {
		muted = []string{}
	}
	out := gen.NotifySettings{
		Channels: make([]gen.CrowdSecNotifyChannel, 0, len(st.Channels)), Available: st.Available, UpdatedAt: &st.UpdatedAt,
		FailureActions: notify.FailureActions,
		Rules: gen.NotifyRules{
			Incidents: gen.NotifyRulesIncidents(st.Rules.Incidents), Resolved: st.Rules.Resolved, Lab: st.Rules.Lab, Failures: st.Rules.Failures,
			Certificates: st.Rules.Certificates, QuietFrom: st.Rules.QuietFrom, QuietTo: st.Rules.QuietTo, Link: st.Rules.Link,
			ServiceDown:  &st.Rules.ServiceDown,
			ZabbixFrom:   &st.Rules.ZabbixFrom,
			RemindRed:    &st.Rules.RemindRed,
			RemindRepeat: &st.Rules.RemindRepeat,
			Daily:        &st.Rules.Daily,
			Weekly:       &st.Rules.Weekly,
			Bundle:       ptr(gen.NotifyRulesBundleOn),
			Muted:        &muted,
		},
	}
	if st.Rules.Bundle == "off" {
		out.Rules.Bundle = ptr(gen.NotifyRulesBundleOff)
	}
	recent, err := s.recentDeliveries(r.Context())
	if err != nil {
		s.log.WarnContext(r.Context(), "meldingen: laatste afleveringen", "err", err)
	}
	for _, c := range st.Channels {
		lvl := gen.CrowdSecNotifyChannelMinLevelAll
		if c.MinLevel != "" {
			lvl = gen.CrowdSecNotifyChannelMinLevel(c.MinLevel)
		}
		dig, rem := gen.CrowdSecNotifyChannelDigestsAuto, gen.CrowdSecNotifyChannelRemindersAuto
		if c.Digests != "" {
			dig = gen.CrowdSecNotifyChannelDigests(c.Digests)
		}
		if c.Reminders != "" {
			rem = gen.CrowdSecNotifyChannelReminders(c.Reminders)
		}
		quiet := gen.CrowdSecNotifyChannelQuietFollow
		if c.Quiet == "off" {
			quiet = gen.CrowdSecNotifyChannelQuietOff
		}
		ch := gen.CrowdSecNotifyChannel{Id: c.ID, Kind: gen.CrowdSecNotifyChannelKind(c.Kind), Name: c.Name, Target: c.Target, MinLevel: &lvl,
			Digests: &dig, Reminders: &rem, Quiet: &quiet}
		if l, ok := st.Status[c.ID]; ok {
			ch.Last = &gen.NotifyChannelLast{At: l.At, Ok: l.OK, Test: &l.Test, Fails: &l.Fails}
			if l.Error != "" {
				ch.Last.Error = &l.Error
			}
		}
		if r, ok := recent[c.ID]; ok {
			ch.Recent = &r
		}
		out.Channels = append(out.Channels, ch)
	}
	if s.crowdsec != nil {
		if cs, err := s.crowdsec.Settings(r.Context()); err == nil {
			out.CrowdsecChannels = len(cs.Notify.Channels)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// zabbixFrom: zonder waarde (oudere webinterface) blijft het uit.
// zabbixFrom leest een optioneel getal; zonder waarde 0 (uit).
func zabbixFrom(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

func bundleRule(b *gen.NotifyRulesBundle) string {
	if b != nil && *b == gen.NotifyRulesBundleOff {
		return "off"
	}
	return ""
}

// GetNotifyNoise geeft wat de meldingen de laatste dagen deden.
func (s *Server) GetNotifyNoise(w http.ResponseWriter, r *http.Request, params gen.GetNotifyNoiseParams) {
	if s.notifyOff(w) {
		return
	}
	// Backlog 222: 24 uur, 7 of 30 dagen; standaard 7.
	days := 7
	if params.Days != nil {
		days = int(*params.Days)
	}
	if days != 1 && days != 7 && days != 30 {
		writeError(w, http.StatusBadRequest, "bad_request", "days is 1, 7 of 30")
		return
	}
	p, _ := principalFrom(r.Context())
	hide, err := s.hiddenEvents(r.Context(), p)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	n, err := s.notify.Noise(r.Context(), days)
	if err != nil {
		s.notifyError(w, r, err)
		return
	}
	if hide != nil {
		n.HideTitles(hide)
	}
	writeJSON(w, http.StatusOK, n)
}

// MuteNotify dempt een soort melding of zet ze weer aan; de webinterface
// vraagt eerst een bevestiging.
func (s *Server) MuteNotify(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || s.notifyOff(w) {
		return
	}
	var in struct {
		Event string `json:"event"`
		Mute  bool   `json:"mute"`
		Hours int    `json:"hours"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.notify.SetMuted(r.Context(), events.User(p.User.ID), in.Event, in.Mute, in.Hours); err != nil {
		s.notifyError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// recentDeliveries geeft per kanaal-id de laatste 5 afleveringen, nieuwste
// eerst (backlog 262), uit notify_deliveries.
func (s *Server) recentDeliveries(ctx context.Context) (map[string][]gen.NotifyDelivery, error) {
	out := map[string][]gen.NotifyDelivery{}
	rows, err := s.pool.Query(ctx, `SELECT channel_id, ts, ok, test, event FROM (
		SELECT channel_id, ts, ok, test, event, row_number() OVER (PARTITION BY channel_id ORDER BY ts DESC, id DESC) AS n
		FROM notify_deliveries) d WHERE n <= 5 ORDER BY channel_id, ts DESC`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var d gen.NotifyDelivery
		if err := rows.Scan(&id, &d.At, &d.Ok, &d.Test, &d.Event); err != nil {
			return out, err
		}
		out[id] = append(out[id], d)
	}
	return out, rows.Err()
}
