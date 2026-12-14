package notify

import (
	"context"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// UseNtfy laat de meldingen naar een eigen ntfy-server gaan (de ntfy op de
// Postfix-relay): base is zoals http://192.168.10.150, token het token van
// ClusterForge op die server. Met replace wijzen alle bestaande
// ntfy-kanalen voortaan naar base/topic; zonder replace, of zonder
// ntfy-kanaal, komt er een kanaal name bij. De andere kanalen en de regels
// blijven zoals ze zijn. Geeft de id's van de kanalen die nu naar base
// wijzen.
func (s *Service) UseNtfy(ctx context.Context, actor events.Actor, userID *uuid.UUID, name, base, token, topic string, replace bool) ([]string, error) {
	base = strings.TrimRight(base, "/")
	target, err := url.JoinPath(base, topic)
	if err != nil {
		return nil, &FieldError{"ongeldig adres van ntfy: " + err.Error()}
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	host := ""
	if u, err := url.Parse(base); err == nil {
		host = u.Host
	}
	var chans []ChannelInput
	var touched []string
	for _, c := range st.Channels {
		in := ChannelInput{ID: c.ID, Kind: c.Kind, Name: c.Name, MinLevel: c.MinLevel, Digests: c.Digests, Reminders: c.Reminders, Quiet: c.Quiet}
		if c.Kind == "ntfy" && (replace || strings.HasPrefix(c.Target, host+"/")) {
			in.URL, in.Token = target, token
			touched = append(touched, c.ID)
		}
		chans = append(chans, in)
	}
	if len(touched) == 0 {
		chans = append(chans, ChannelInput{Kind: "ntfy", Name: name, URL: target, Token: token})
	}
	out, err := s.Update(ctx, actor, userID, st.Rules, chans, nil)
	if err != nil {
		return nil, err
	}
	if len(touched) == 0 {
		touched = []string{out.Channels[len(out.Channels)-1].ID}
	}
	return touched, nil
}
