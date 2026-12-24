-- name: CreateSession :exec
INSERT INTO sessions (id, user_id, csrf_token, ip, user_agent, expires_at)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: GetSessionWithUser :one
SELECT sqlc.embed(sessions), sqlc.embed(users)
FROM sessions
JOIN users ON users.id = sessions.user_id
WHERE sessions.id = $1
  AND sessions.expires_at > now()
  AND users.disabled_at IS NULL;

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = now(), expires_at = $2 WHERE id = $1;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id = $1;

-- name: DeleteUserSessionsExcept :exec
DELETE FROM sessions WHERE user_id = $1 AND id <> $2;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at <= now();

-- name: ListUserSessions :many
SELECT id, ip, user_agent, created_at, last_seen_at, expires_at
FROM sessions
WHERE user_id = $1 AND expires_at > now()
ORDER BY last_seen_at DESC;

-- name: DeleteUserSession :execrows
DELETE FROM sessions WHERE user_id = $1 AND id = $2;

-- name: DeleteUserOtherSessions :execrows
DELETE FROM sessions WHERE user_id = $1 AND id <> $2;

-- name: CreateSessionWithMethod :exec
INSERT INTO sessions (id, user_id, csrf_token, ip, user_agent, expires_at, auth_method, mfa)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: StoreMemSession :exec
-- A session that was kept in memory while the database was read-only, with
-- the moment of its sign-in.
INSERT INTO sessions (id, user_id, csrf_token, ip, user_agent, created_at, expires_at, auth_method, mfa)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (id) DO NOTHING;

-- name: SetSessionReauth :execrows
-- Na opnieuw bevestigen via Authentik; mfa wordt alleen hoger, nooit lager.
UPDATE sessions SET reauth_at = now(), mfa = mfa OR $3
WHERE id = $1 AND user_id = $2 AND expires_at > now();

-- name: HashCSRFTokens :execrows
UPDATE sessions SET csrf_token = 'sha256:' || encode(sha256(convert_to(csrf_token, 'UTF8')), 'hex')
WHERE csrf_token NOT LIKE 'sha256:%';
