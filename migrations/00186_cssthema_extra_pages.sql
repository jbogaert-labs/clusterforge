-- +goose Up
-- Extra pagina's per host naar cssthema (30/11): naast de startpagina ook
-- paden zoals /login. De stand is per host en pagina.
ALTER TABLE publish_cssthema ADD COLUMN extra_paths text[] NOT NULL DEFAULT '{}';
ALTER TABLE publish_cssthema_pages ADD COLUMN page text NOT NULL DEFAULT 'start';
ALTER TABLE publish_cssthema_pages DROP CONSTRAINT publish_cssthema_pages_pkey;
ALTER TABLE publish_cssthema_pages ADD PRIMARY KEY (host_id, page);

-- +goose Down
DELETE FROM publish_cssthema_pages WHERE page <> 'start';
ALTER TABLE publish_cssthema_pages DROP CONSTRAINT publish_cssthema_pages_pkey;
ALTER TABLE publish_cssthema_pages ADD PRIMARY KEY (host_id);
ALTER TABLE publish_cssthema_pages DROP COLUMN page;
ALTER TABLE publish_cssthema DROP COLUMN extra_paths;
