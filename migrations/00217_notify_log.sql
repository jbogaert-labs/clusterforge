-- +goose Up
-- Jonas 1/12, punt 3: belangrijke meldingen mogen niet verzuipen in de ruis.
-- Elke melding die ClusterForge maakte, met wat ermee gebeurde: verstuurd,
-- gebundeld met andere, niet opnieuw gestuurd (dezelfde binnen het uur),
-- gedempt, over de grens van 30 per uur of in de stille uren. Zo toont
-- Instellingen → Meldingen waar de ruis vandaan komt. 30 dagen bewaard.
CREATE TABLE notify_log (
    id       bigserial PRIMARY KEY,
    ts       timestamptz NOT NULL DEFAULT now(),
    event    text NOT NULL,
    level    text NOT NULL,
    title    text NOT NULL,
    -- key is event en titel: dezelfde melding opnieuw heeft dezelfde key.
    key      text NOT NULL,
    outcome  text NOT NULL CHECK (outcome IN ('sent', 'bundled', 'repeat', 'muted', 'limited', 'quiet')),
    channels integer NOT NULL DEFAULT 0
);
CREATE INDEX notify_log_ts ON notify_log (ts);
CREATE INDEX notify_log_key ON notify_log (key, ts);

-- +goose Down
DROP TABLE notify_log;
