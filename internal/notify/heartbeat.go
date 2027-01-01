package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Heartbeat schedules a message on the ntfy channels with these ids (all of
// them without ids), delivered after
// "in" unless a next heartbeat with the same seq replaces it first (ntfy
// 2.16+ replaces a scheduled message with the same sequence ID). Sent
// every minute this is a dead man's switch: when ClusterForge stops, the
// last scheduled message arrives. It gives how many channels took it.
func (s *Service) Heartbeat(ctx context.Context, channels []string, seq string, in time.Duration, title, body string) (int, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return 0, err
	}
	secs, err := s.secrets(st)
	if err != nil {
		return 0, err
	}
	client := s.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	m := Localize(Message{Title: title, Body: body})
	sent := 0
	var errs []error
	for _, c := range st.Channels {
		sec, ok := secs[c.ID]
		if c.Kind != "ntfy" || !ok || (len(channels) > 0 && !slices.Contains(channels, c.ID)) {
			continue
		}
		if err := publishScheduled(ctx, client, sec, seq, in, m.Title, m.Body); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", c.Name, err))
			continue
		}
		sent++
	}
	return sent, errors.Join(errs...)
}

func publishScheduled(ctx context.Context, client *http.Client, sec Secret, seq string, in time.Duration, title, body string) error {
	pu, err := url.Parse(sec.URL)
	if err != nil {
		return WithoutAddress(err)
	}
	topic := strings.Trim(pu.Path, "/")
	pu.Path = "/"
	b, _ := json.Marshal(map[string]any{
		"topic": topic, "title": title, "message": body, "priority": 5, "tags": []string{"skull"},
		"sequence_id": seq, "delay": fmt.Sprintf("%ds", int(in.Seconds())),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pu.String(), bytes.NewReader(b))
	if err != nil {
		return WithoutAddress(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if sec.Token != "" {
		req.Header.Set("Authorization", "Bearer "+sec.Token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return WithoutAddress(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("ntfy antwoordde %d", resp.StatusCode)
	}
	return nil
}

// CancelHeartbeat removes the scheduled message of seq from every ntfy
// channel, so it is never delivered (the monitoring was turned off).
func (s *Service) CancelHeartbeat(ctx context.Context, seq string) error {
	st, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	secs, err := s.secrets(st)
	if err != nil {
		return err
	}
	client := s.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	var errs []error
	for _, c := range st.Channels {
		sec, ok := secs[c.ID]
		if c.Kind != "ntfy" || !ok {
			continue
		}
		pu, err := url.Parse(sec.URL)
		if err != nil {
			continue
		}
		pu.Path = "/" + strings.Trim(pu.Path, "/") + "/" + url.PathEscape(seq)
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, pu.String(), nil)
		if err != nil {
			continue
		}
		if sec.Token != "" {
			req.Header.Set("Authorization", "Bearer "+sec.Token)
		}
		resp, err := client.Do(req)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", c.Name, WithoutAddress(err)))
			continue
		}
		_ = resp.Body.Close()
	}
	return errors.Join(errs...)
}
