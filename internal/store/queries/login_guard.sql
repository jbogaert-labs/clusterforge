-- Backlog 25: login-blokkades in de database.

-- name: LoginGuardBlocked :many
SELECT key, blocked_until FROM login_guard
WHERE key = ANY(@keys::text[]) AND blocked_until > @now::timestamptz;

-- name: LoginGuardFail :one
-- Telt een mislukte poging: oude pogingen buiten het venster vallen weg.
INSERT INTO login_guard (key, fails, updated_at) VALUES (@key, ARRAY[@now::timestamptz], @now::timestamptz)
ON CONFLICT (key) DO UPDATE SET
    fails = array_append(ARRAY(SELECT f FROM unnest(login_guard.fails) f WHERE f > @window_start::timestamptz ORDER BY f), @now::timestamptz),
    updated_at = @now::timestamptz
RETURNING cardinality(fails)::int AS fails, blocked_until;

-- name: LoginGuardBlock :execrows
-- Start een blokkade; alleen als er nog geen loopt (één event bij twee
-- servers tegelijk).
UPDATE login_guard SET blocked_until = @until::timestamptz, fails = '{}', updated_at = @now::timestamptz
WHERE key = @key AND blocked_until <= @now::timestamptz;

-- name: LoginGuardClear :exec
DELETE FROM login_guard WHERE key = @key;

-- name: LoginGuardActive :many
SELECT key, blocked_until FROM login_guard WHERE blocked_until > @now::timestamptz ORDER BY key;

-- name: LoginGuardPrune :exec
DELETE FROM login_guard WHERE blocked_until <= @now::timestamptz AND updated_at < @window_start::timestamptz;
