package notify

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// watchAt stands for the moment of sending in a ready-made message.
var watchAt = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// watchSeq makes the alarms of several watching nodes one message on ntfy,
// which "works again" replaces.
const watchSeq = "cf-watch"

// WatchMessages makes the ready-made messages of the outside watch
// (protocol.WatchConfig) for these channels, or for all without ids. The
// nodes send them when ClusterForge itself is down, so they go around quiet
// hours, mutes and the hourly limit. skipped names the channels that need
// ClusterForge to send (mail).
func (s *Service) WatchMessages(ctx context.Context, ids []string) (cfg protocol.WatchConfig, skipped []string, err error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return cfg, nil, err
	}
	secs, err := s.secrets(st)
	if err != nil {
		return cfg, nil, err
	}
	link := st.Rules.Link
	down := Message{Level: "critical", Priority: 5, Tags: []string{"rotating_light"}, Event: "watch.down", Key: watchSeq, Seq: watchSeq, Link: link, At: watchAt,
		Title: "ClusterForge ligt plat",
		Body:  "ClusterForge werkt al {{minutes}} minuten niet: {{reason}}. Gezien vanaf {{node}}. Zolang dit duurt komen er geen andere alarmen."}
	up := Message{Level: "info", Tags: []string{"white_check_mark"}, Event: "watch.up", Key: watchSeq, Seq: watchSeq, Resolve: true, Link: link, At: watchAt,
		Title: "ClusterForge werkt weer",
		Body:  "ClusterForge antwoordt weer, na {{minutes}} minuten. Gezien vanaf {{node}}. Kijk welke problemen er nog open staan."}
	test := Message{Level: "warning", Priority: 3, Tags: []string{"test_tube"}, Event: "watch.test", Link: link, At: watchAt,
		Title: "Test: wacht op ClusterForge",
		Body:  "{{node}} stuurt dit bericht zelf, buiten ClusterForge om. Komt het aan, dan hoor je het ook als ClusterForge zelf plat ligt."}
	for _, c := range st.Channels {
		if len(ids) > 0 && !slices.Contains(ids, c.ID) {
			continue
		}
		sec, ok := secs[c.ID]
		if c.Kind == KindEmail || !ok {
			skipped = append(skipped, c.Name)
			continue
		}
		for _, x := range []struct {
			m   Message
			dst *[]protocol.WatchMessage
		}{{down, &cfg.Down}, {up, &cfg.Up}, {test, &cfg.Test}} {
			u, headers, body, err := request(c.Kind, sec, x.m)
			if err != nil {
				return cfg, nil, err
			}
			*x.dst = append(*x.dst, protocol.WatchMessage{Channel: c.Name, URL: u, Headers: headers,
				Body: strings.ReplaceAll(string(body), watchAt.Format(time.RFC3339), protocol.WatchVarAt)})
		}
	}
	cfg.Reasons = map[string]string{
		protocol.WatchUnreachable: Localize(Message{Body: "de server is niet bereikbaar"}).Body,
		protocol.WatchHTTPError:   Localize(Message{Body: "de server geeft een fout"}).Body,
		protocol.WatchStalled:     Localize(Message{Body: "de monitoring staat stil"}).Body,
		protocol.WatchDatabase:    Localize(Message{Body: "de server bereikt zijn database niet"}).Body,
		protocol.WatchReadOnly:    Localize(Message{Body: "de database neemt geen wijzigingen aan (alleen-lezen)"}).Body,
		protocol.WatchNATS:        Localize(Message{Body: "NATS werkt niet, dus de agents bereiken de server niet"}).Body,
		protocol.WatchWriteFailed: Localize(Message{Body: "schrijven naar de database mislukt"}).Body,
	}
	return cfg, skipped, nil
}
