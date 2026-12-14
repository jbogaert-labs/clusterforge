-- +goose Up
-- Plugin over-updates (Jonas 13/12): pagina Instellingen → Over & updates
-- met de versie, nieuwe releases (GitHub Releases), de documentatie en een
-- bescheiden koffielink. Niets is hardcoded: zonder release-URL kijkt
-- ClusterForge nergens naar buiten (privacy, geen telemetrie).
-- 00244-00246 vrijgelaten voor de threads Zabbix-bugfixes en
-- firewallvereisten Cloudflare (zelfde week); goose staat out-of-order toe.
CREATE TABLE about_settings (
    id             boolean PRIMARY KEY DEFAULT true CHECK (id),
    -- Waar de releases staan: https://github.com/<org>/<repo>, <org>/<repo>
    -- of de volledige API-URL van de releases (ook Gitea/Forgejo).
    release_url    text NOT NULL DEFAULT '',
    -- Het image zonder tag waarin een release staat (ghcr.io/<org>/clusterforge-server);
    -- leeg = de repository van het huidige image.
    image_repo     text NOT NULL DEFAULT '',
    docs_url       text NOT NULL DEFAULT '',
    coffee_url     text NOT NULL DEFAULT '',
    -- Ook voorversies (v1.2.0-rc1) tonen.
    prereleases    boolean NOT NULL DEFAULT false,
    -- De laatste release waarvoor al een melding in het logboek staat.
    notified_tag   text NOT NULL DEFAULT '',
    updated_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at     timestamptz NOT NULL DEFAULT now()
);

-- Meertaligheid (Jonas 13/12): de taal per gebruiker (leeg = de
-- standaardtaal) en de standaardtaal van de installatie. Een nieuwe
-- installatie is Engels; een bestaande blijft Nederlands.
CREATE TABLE user_prefs (
    user_id    uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    locale     text CHECK (locale ~ '^[a-z]{2}(-[A-Z]{2})?$'),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE locale_settings (
    id             boolean PRIMARY KEY DEFAULT true CHECK (id),
    default_locale text NOT NULL CHECK (default_locale ~ '^[a-z]{2}(-[A-Z]{2})?$'),
    updated_at     timestamptz NOT NULL DEFAULT now()
);
INSERT INTO locale_settings (id, default_locale) SELECT true, 'nl' WHERE EXISTS (SELECT 1 FROM users);

-- +goose Down
DROP TABLE locale_settings;
DROP TABLE user_prefs;
DROP TABLE about_settings;
