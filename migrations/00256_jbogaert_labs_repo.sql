-- +goose Up
-- Overstap Jonasz1996 → jbogaert-labs (18/12): een installatie die de
-- releases nog bij de oude repository zocht, of het image nog van
-- ghcr.io/jonasz1996 haalde, wees na de update nog altijd daarheen
-- (Instellingen → Over & updates). De oude adressen gaan naar de nieuwe;
-- een eigen fork of een ander adres blijft zoals het is.
UPDATE about_settings
SET release_url = 'https://github.com/jbogaert-labs/clusterforge'
WHERE lower(rtrim(release_url, '/')) IN ('https://github.com/jonasz1996/clusterforge', 'https://api.github.com/repos/jonasz1996/clusterforge',
    'https://api.github.com/repos/jonasz1996/clusterforge/releases', 'jonasz1996/clusterforge');

UPDATE about_settings
SET image_repo = 'ghcr.io/jbogaert-labs/clusterforge-server'
WHERE lower(image_repo) = 'ghcr.io/jonasz1996/clusterforge-server';

-- +goose Down
SELECT 1;
