-- +goose Up
-- Backlog 88: de rem per API-token. normal = 60 meteen, daarna 2 per
-- seconde (zoals voordien); high = 300 meteen, daarna 10 per seconde, voor
-- een scraper of dashboard met veel doelen.
ALTER TABLE api_tokens ADD COLUMN rate text NOT NULL DEFAULT 'normal' CHECK (rate IN ('normal', 'high'));

-- +goose Down
ALTER TABLE api_tokens DROP COLUMN rate;
