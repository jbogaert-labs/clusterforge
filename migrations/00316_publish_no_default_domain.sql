-- +goose Up
-- A new installation starts without a main domain for publishing: the column
-- had the domain of the first installation as its default, so a newcomer saw
-- (and could publish under) a domain that is not theirs. The same goes for two
-- example rules for apps that only that installation has.
--
-- An existing installation (one that already has a user) keeps its domain and
-- its rules.

ALTER TABLE publish_settings ALTER COLUMN domain SET DEFAULT '';

UPDATE publish_settings SET domain = ''
WHERE NOT EXISTS (SELECT 1 FROM users);

DELETE FROM publish_policies
WHERE name IN ('epgiptv', 'guest-portal')
  AND NOT EXISTS (SELECT 1 FROM users);

-- +goose Down
UPDATE publish_settings SET domain = 'example.com' WHERE domain = '';
ALTER TABLE publish_settings ALTER COLUMN domain SET DEFAULT 'example.com';
