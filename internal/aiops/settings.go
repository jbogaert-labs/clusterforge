package aiops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Standaarden: Ollama op een eigen AI-machine (vul het adres in bij de
// instellingen; migratie 00258 bewaarde het oude adres) met het model en
// de contextgrootte die AI-verslag gebruikt (LLM_CTX 12288; een
// andere num_ctx laat Ollama het model opnieuw laden).
const (
	DefaultURL     = "http://ollama.home.arpa:11434"
	DefaultModel   = "qwen3.5:9b"
	DefaultNumCtx  = 12288
	DefaultTimeout = 300
	DefaultMaxWait = 120
)

// Settings zijn de instellingen van de plugin.
type Settings struct {
	OllamaURL string
	Model     string
	NumCtx    int
	Windows   string
	// RequestTimeout is hoe lang één antwoord van het model mag duren.
	RequestTimeout time.Duration
	// MaxWait is hoe lang een vraag of scan in de wachtrij mag staan.
	MaxWait       time.Duration
	ReleaseAtEnd  bool
	AllowCommands bool
	ViewerAccess  bool
	// CVENightly: elke nacht de AI-CVE-check (plugin ai-diagnose) rond
	// CVEHour (uur van de server).
	CVENightly bool
	CVEHour    int
	UpdatedAt  *time.Time
	UpdatedBy  *uuid.UUID

	// Provider is het model: ProviderOllama (de lokale Ollama, standaard)
	// of ProviderAnthropic (de API van Anthropic, alleen als een beheerder
	// er een sleutel voor invult).
	Provider   string
	CloudModel string
	// CloudKey is alleen invoer: een nieuwe sleutel (leeg = de oude
	// houden). ClearCloudKey wist hem. Lezen geeft alleen CloudKeySet en de
	// laatste 4 tekens.
	CloudKey      string
	ClearCloudKey bool
	CloudKeySet   bool
	CloudKeyLast4 string

	// De kill-switch (alleen lezen hier; SetKillSwitch zet hem).
	// KillSwitchEnv: CF_AI_KILL_SWITCH staat aan op de server, dan kan de
	// webinterface hem niet uitzetten.
	KillSwitch    bool
	KillSwitchEnv bool
	KillSwitchAt  *time.Time
	KillSwitchBy  *uuid.UUID
	// KillSwitchByName: de gebruikersnaam van KillSwitchBy.
	KillSwitchByName string

	cloudKeyEnc []byte
	cloudKeyID  string
}

// Providers.
const (
	ProviderOllama    = "ollama"
	ProviderAnthropic = "anthropic"
	// DefaultCloudModel is het cloudmodel zolang niemand een ander kiest.
	DefaultCloudModel = "claude-opus-5-5"
)

// Killed zegt of de kill-switch aan staat (in de database of op de
// server).
func (s Settings) Killed() bool { return s.KillSwitch || s.KillSwitchEnv }

// Cloud zegt of de vragen naar de API van Anthropic gaan.
func (s Settings) Cloud() bool { return s.Provider == ProviderAnthropic }

// ModelName is het model dat nu antwoordt.
func (s Settings) ModelName() string {
	if s.Cloud() {
		return s.CloudModel
	}
	return s.Model
}

// Defaults zijn de instellingen zolang niemand ze opslaat.
func Defaults() Settings {
	return Settings{
		OllamaURL: DefaultURL, Model: DefaultModel, NumCtx: DefaultNumCtx, Windows: DefaultWindows,
		RequestTimeout: DefaultTimeout * time.Second, MaxWait: DefaultMaxWait * time.Minute, ReleaseAtEnd: true,
		Provider: ProviderOllama, CloudModel: DefaultCloudModel, KillSwitchEnv: killEnv(), CVENightly: true, CVEHour: 2,
	}
}

// ParsedWindows geeft de vensters; een ongeldige waarde (kan niet via
// Save) telt als de standaard.
func (s Settings) ParsedWindows() Windows {
	ws, err := ParseWindows(s.Windows)
	if err != nil {
		ws, _ = ParseWindows(DefaultWindows)
	}
	return ws
}

// ValidationError is foute invoer, met het veld.
type ValidationError struct{ Field, Msg string }

func (e ValidationError) Error() string { return e.Msg }

var modelRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,99}$`)

// cloudModelRe: een id van een model van Anthropic, zoals claude-opus-5-5.
var cloudModelRe = regexp.MustCompile(`^claude-[a-z0-9.-]{1,60}$`)

// killEnv: CF_AI_KILL_SWITCH=1 (of true, aan, ja) zet de kill-switch vast
// aan, ook als de database onbereikbaar is of iemand hem in de
// webinterface uitzet.
func killEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CF_AI_KILL_SWITCH"))) {
	case "1", "true", "aan", "ja", "on", "yes":
		return true
	}
	return false
}

// validCloudKey: een API-sleutel van Anthropic.
func validCloudKey(k string) error {
	if len(k) < 20 || len(k) > 300 || strings.ContainsAny(k, " \t\r\n") || !strings.HasPrefix(k, "sk-ant-") {
		return ValidationError{"cloud_key", "dat is geen API-sleutel van Anthropic; die begint met sk-ant-"}
	}
	return nil
}

func last4(k string) string {
	if len(k) <= 4 {
		return k
	}
	return k[len(k)-4:]
}

// Validate controleert en normaliseert de instellingen.
func (s *Settings) Validate() error {
	u, err := ValidURL(s.OllamaURL)
	if err != nil {
		return ValidationError{"ollama_url", err.Error()}
	}
	s.OllamaURL = u
	s.Model = strings.TrimSpace(s.Model)
	if !modelRe.MatchString(s.Model) {
		return ValidationError{"model", "de naam van het model is zoals qwen3.5:9b"}
	}
	if s.NumCtx < 2048 || s.NumCtx > 262144 {
		return ValidationError{"num_ctx", "de contextgrootte ligt tussen 2048 en 262144"}
	}
	ws, err := ParseWindows(s.Windows)
	if err != nil {
		return ValidationError{"windows", err.Error()}
	}
	s.Windows = ws.String()
	if s.RequestTimeout < 10*time.Second || s.RequestTimeout > time.Hour {
		return ValidationError{"request_timeout_seconds", "de time-out per antwoord ligt tussen 10 en 3600 seconden"}
	}
	if s.MaxWait < time.Minute || s.MaxWait > 24*time.Hour {
		return ValidationError{"max_wait_minutes", "de wachttijd in de wachtrij ligt tussen 1 en 1440 minuten"}
	}
	if s.CVEHour < 0 || s.CVEHour > 23 {
		return ValidationError{"cve_hour", "het uur van de CVE-check ligt tussen 0 en 23"}
	}
	if s.Provider == "" {
		s.Provider = ProviderOllama
	}
	if s.Provider != ProviderOllama && s.Provider != ProviderAnthropic {
		return ValidationError{"provider", "het model is ollama (lokaal) of anthropic (cloud)"}
	}
	s.CloudModel = strings.TrimSpace(s.CloudModel)
	if s.CloudModel == "" {
		s.CloudModel = DefaultCloudModel
	}
	if !cloudModelRe.MatchString(s.CloudModel) {
		return ValidationError{"cloud_model", "het cloudmodel is een id van Anthropic, zoals " + DefaultCloudModel}
	}
	s.CloudKey = strings.TrimSpace(s.CloudKey)
	if s.CloudKey != "" {
		if err := validCloudKey(s.CloudKey); err != nil {
			return err
		}
	}
	return nil
}

// Settings leest de instellingen, of de standaard zolang er geen zijn.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	st := Defaults()
	var timeout, wait int
	err := s.pool.QueryRow(ctx, `SELECT ollama_url, model, num_ctx, windows, request_timeout_s, max_wait_min, release_at_end,
		allow_commands, viewer_access, updated_at, updated_by, kill_switch, kill_switch_at, kill_switch_by, provider, cloud_model,
		cloud_key_enc, cloud_key_id, cloud_key_last4,
		coalesce((SELECT username FROM users WHERE users.id = ai_settings.kill_switch_by), ''), cve_nightly, cve_hour FROM ai_settings WHERE id`).Scan(
		&st.OllamaURL, &st.Model, &st.NumCtx, &st.Windows, &timeout, &wait, &st.ReleaseAtEnd, &st.AllowCommands, &st.ViewerAccess,
		&st.UpdatedAt, &st.UpdatedBy, &st.KillSwitch, &st.KillSwitchAt, &st.KillSwitchBy, &st.Provider, &st.CloudModel,
		&st.cloudKeyEnc, &st.cloudKeyID, &st.CloudKeyLast4, &st.KillSwitchByName, &st.CVENightly, &st.CVEHour)
	if errors.Is(err, pgx.ErrNoRows) {
		return Defaults(), nil
	}
	if err != nil {
		return Settings{}, err
	}
	st.RequestTimeout, st.MaxWait = time.Duration(timeout)*time.Second, time.Duration(wait)*time.Minute
	st.CloudKeySet = len(st.cloudKeyEnc) > 0
	if st.CloudModel == "" {
		st.CloudModel = DefaultCloudModel
	}
	st.KillSwitchEnv = killEnv()
	return st, nil
}

// SaveSettings bewaart de instellingen; het logboek krijgt wat veranderde.
func (s *Service) SaveSettings(ctx context.Context, actor events.Actor, by *uuid.UUID, in Settings) (Settings, error) {
	if err := in.Validate(); err != nil {
		return Settings{}, err
	}
	cur, err := s.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	// De sleutel: een nieuwe versleutelen, wissen, of de oude houden. Hij
	// komt nooit in het logboek of het auditlog, alleen dat hij veranderde.
	enc, keyID, l4 := cur.cloudKeyEnc, cur.cloudKeyID, cur.CloudKeyLast4
	keyChanged := ""
	switch {
	case in.CloudKey != "":
		if s.Box == nil {
			return Settings{}, ValidationError{"cloud_key", "deze server heeft geen sleutel om geheimen te versleutelen (CF_MASTER_KEY)"}
		}
		enc, keyID, l4 = s.Box.Seal([]byte(in.CloudKey), cloudKeyAAD), s.Box.KeyID, last4(in.CloudKey)
		keyChanged = "nieuw (…" + l4 + ")"
	case in.ClearCloudKey:
		enc, keyID, l4 = nil, "", ""
		if cur.CloudKeySet {
			keyChanged = "gewist"
		}
	}
	if in.Provider == ProviderAnthropic && len(enc) == 0 {
		return Settings{}, ValidationError{"cloud_key", "vul een API-sleutel van Anthropic in om het cloudmodel te gebruiken"}
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO ai_settings (id, ollama_url, model, num_ctx, windows, request_timeout_s, max_wait_min,
		release_at_end, allow_commands, viewer_access, updated_at, updated_by, provider, cloud_model, cloud_key_enc, cloud_key_id, cloud_key_last4,
		cve_nightly, cve_hour)
		VALUES (true, $1, $2, $3, $4, $5, $6, $7, $8, $9, now(), $10, $11, $12, $13, $14, $15, $16, $17)
		ON CONFLICT (id) DO UPDATE SET ollama_url = $1, model = $2, num_ctx = $3, windows = $4, request_timeout_s = $5,
		max_wait_min = $6, release_at_end = $7, allow_commands = $8, viewer_access = $9, updated_at = now(), updated_by = $10,
		provider = $11, cloud_model = $12, cloud_key_enc = $13, cloud_key_id = $14, cloud_key_last4 = $15,
		cve_nightly = $16, cve_hour = $17`,
		in.OllamaURL, in.Model, in.NumCtx, in.Windows, int(in.RequestTimeout/time.Second), int(in.MaxWait/time.Minute),
		in.ReleaseAtEnd, in.AllowCommands, in.ViewerAccess, by, in.Provider, in.CloudModel, enc, keyID, l4, in.CVENightly, in.CVEHour)
	if err != nil {
		return Settings{}, err
	}
	diff := map[string]any{}
	change := func(field string, from, to any) {
		if from != to {
			diff[field] = map[string]any{"from": from, "to": to}
		}
	}
	change("ollama_url", cur.OllamaURL, in.OllamaURL)
	change("model", cur.Model, in.Model)
	change("num_ctx", cur.NumCtx, in.NumCtx)
	change("windows", cur.Windows, in.Windows)
	change("request_timeout_seconds", int(cur.RequestTimeout/time.Second), int(in.RequestTimeout/time.Second))
	change("max_wait_minutes", int(cur.MaxWait/time.Minute), int(in.MaxWait/time.Minute))
	change("release_at_end", cur.ReleaseAtEnd, in.ReleaseAtEnd)
	change("allow_commands", cur.AllowCommands, in.AllowCommands)
	change("viewer_access", cur.ViewerAccess, in.ViewerAccess)
	change("provider", cur.Provider, in.Provider)
	change("cloud_model", cur.CloudModel, in.CloudModel)
	change("cve_nightly", cur.CVENightly, in.CVENightly)
	change("cve_hour", cur.CVEHour, in.CVEHour)
	if keyChanged != "" {
		diff["cloud_key"] = keyChanged
	}
	if len(diff) > 0 {
		_ = s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "ai", SubjectID: "settings", Action: "ai.settings_updated", Payload: diff})
	}
	s.Kick()
	return s.Settings(ctx)
}

// describeWait is de zin bij een vraag die op een venster wacht. Alleen de
// minuut: de server draait in UTC, wie leest niet.
func describeWait(ws Windows, now time.Time) string {
	next := ws.Next(now)
	return fmt.Sprintf("wacht op het GPU-venster (%s); het volgende opent om :%02d", ws.Label(), next.Minute())
}

// cloudKeyAAD bindt de versleutelde sleutel aan zijn plaats.
var cloudKeyAAD = []byte("ai_settings:cloud_key")

// cloudKey ontsleutelt de API-sleutel van Anthropic.
func (s *Service) cloudKey(st Settings) (string, error) {
	if len(st.cloudKeyEnc) == 0 {
		return "", permanent{"er is geen API-sleutel van Anthropic ingevuld (AI → Instellingen)"}
	}
	if s.Box == nil {
		return "", permanent{"deze server kan de API-sleutel niet ontsleutelen (geen CF_MASTER_KEY)"}
	}
	b, err := s.Box.Open(st.cloudKeyEnc, cloudKeyAAD, st.cloudKeyID)
	if err != nil {
		return "", permanent{"de API-sleutel is versleuteld met een andere sleutel van de server; vul hem opnieuw in"}
	}
	return string(b), nil
}

// ErrKilled: de kill-switch staat aan.
var ErrKilled = errors.New("de kill-switch van de AI staat aan: de AI vraagt, stelt voor en voert niets uit tot een beheerder hem uitzet")

// SetKillSwitch zet de kill-switch aan of uit. Aan annuleert meteen elke
// wachtende en lopende vraag, scan en diagnose; voorstellen blijven staan
// maar kunnen niet uitgevoerd worden zolang hij aan staat.
func (s *Service) SetKillSwitch(ctx context.Context, actor events.Actor, by *uuid.UUID, on bool, ip string) (Settings, error) {
	if !on && killEnv() {
		return Settings{}, ValidationError{"kill_switch", "de kill-switch staat vast aan op de server (CF_AI_KILL_SWITCH); haal die variabele weg en herstart"}
	}
	d := Defaults()
	_, err := s.pool.Exec(ctx, `INSERT INTO ai_settings (id, ollama_url, model, num_ctx, windows, request_timeout_s, max_wait_min,
		kill_switch, kill_switch_at, kill_switch_by) VALUES (true, $1, $2, $3, $4, $5, $6, $7, now(), $8)
		ON CONFLICT (id) DO UPDATE SET kill_switch = $7, kill_switch_at = now(), kill_switch_by = $8`,
		d.OllamaURL, d.Model, d.NumCtx, d.Windows, int(d.RequestTimeout/time.Second), int(d.MaxWait/time.Minute), on, by)
	if err != nil {
		return Settings{}, err
	}
	canceled := int64(0)
	if on {
		tag, err := s.pool.Exec(ctx, `UPDATE ai_jobs SET status = 'canceled', finished_at = now(), error = 'kill-switch'
			WHERE status IN ('queued', 'running')`)
		if err == nil {
			canceled = tag.RowsAffected()
		}
		s.mu.Lock()
		for _, cancel := range s.running {
			cancel()
		}
		s.mu.Unlock()
	}
	s.audit(ctx, AuditEntry{Source: "gui", Kind: "killswitch", Tool: map[bool]string{true: "aan", false: "uit"}[on], OK: true, UserID: by,
		IP: ip, Args: map[string]any{"canceled": canceled}})
	action := "ai.kill_switch_off"
	if on {
		action = "ai.kill_switch_on"
	}
	_ = s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "ai", SubjectID: "settings", Action: action,
		Payload: map[string]any{"canceled": canceled}})
	s.Kick()
	return s.Settings(ctx)
}
