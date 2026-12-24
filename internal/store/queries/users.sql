-- name: CreateUser :one
INSERT INTO users (username, password_hash, role)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetUserByUsername :one
SELECT * FROM users WHERE lower(username) = lower($1);

-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- name: CountUsers :one
SELECT count(*) FROM users;

-- name: SetUserPassword :exec
UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1;

-- name: SetPendingTOTPSecret :execrows
-- Never over a second factor that is on; that one is turned off first.
UPDATE users SET totp_secret = $2, totp_last_step = NULL, updated_at = now() WHERE id = $1 AND totp_enabled_at IS NULL;

-- name: EnableTOTP :exec
UPDATE users SET totp_enabled_at = now(), updated_at = now() WHERE id = $1 AND totp_secret IS NOT NULL;

-- name: DisableTOTP :exec
UPDATE users SET totp_secret = NULL, totp_enabled_at = NULL, totp_last_step = NULL, updated_at = now() WHERE id = $1;

-- name: UseTOTPStep :execrows
-- Legt de gebruikte TOTP-periode vast; 0 rijen betekent dat de code (of een
-- latere) al gebruikt is.
UPDATE users SET totp_last_step = $2
WHERE id = $1 AND (totp_last_step IS NULL OR totp_last_step < $2);

-- name: ListUsers :many
SELECT id, username, role FROM users WHERE disabled_at IS NULL ORDER BY lower(username);

-- name: ResetUserByCLI :exec
-- Zet een tijdelijk wachtwoord, schakelt TOTP uit en dwingt bij de
-- volgende login een nieuw wachtwoord en een nieuwe TOTP af.
UPDATE users SET
    password_hash = $2,
    temp_password_expires_at = $3,
    temp_password_used_at = NULL,
    must_change_password = true,
    must_setup_totp = true,
    totp_secret = NULL, totp_enabled_at = NULL, totp_last_step = NULL,
    updated_at = now()
WHERE id = $1;

-- name: UseTempPassword :execrows
-- Markeert het tijdelijke wachtwoord als gebruikt; 0 rijen betekent dat het
-- al gebruikt of verlopen is.
UPDATE users SET temp_password_used_at = now()
WHERE id = $1 AND must_change_password
  AND temp_password_used_at IS NULL
  AND temp_password_expires_at > now();

-- name: CompleteForcedPassword :exec
UPDATE users SET password_hash = $2, must_change_password = false,
    temp_password_expires_at = NULL, temp_password_used_at = NULL, updated_at = now()
WHERE id = $1;

-- name: ClearMustSetupTOTP :exec
UPDATE users SET must_setup_totp = false, updated_at = now() WHERE id = $1;

-- name: DeleteAllUserSessions :execrows
DELETE FROM sessions WHERE user_id = $1;

-- name: CreateResetRequest :exec
INSERT INTO password_reset_requests (code_hash, username, ip, expires_at)
VALUES ($1, $2, $3, $4);

-- name: ClaimResetRequest :one
-- Neemt een openstaand, niet verlopen verzoek; daarna werkt de code niet meer.
UPDATE password_reset_requests SET used_at = now()
WHERE code_hash = $1 AND used_at IS NULL AND expires_at > now()
RETURNING *;

-- name: DeleteOldResetRequests :execrows
DELETE FROM password_reset_requests WHERE expires_at < now() - interval '7 days';

-- name: GetUserByOIDC :one
SELECT * FROM users WHERE oidc_issuer = $1 AND oidc_subject = $2;

-- name: LinkUserOIDC :exec
UPDATE users SET oidc_issuer = $2, oidc_subject = $3, updated_at = now() WHERE id = $1;

-- name: CreateOIDCUser :one
INSERT INTO users (username, password_hash, role, oidc_issuer, oidc_subject)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: SetUserRole :exec
UPDATE users SET role = $2, updated_at = now() WHERE id = $1;

-- name: CountActiveAdmins :one
SELECT count(*) FROM users WHERE role = 'admin' AND disabled_at IS NULL;

-- name: AddUserLoginIP :one
-- Backlog 128: zet een nieuw adres bij de gekende (hoogstens 20, de oudste
-- valt eraf). Geen rij terug = het adres was al bekend.
UPDATE users
SET known_ips = (array_append(known_ips, @ip::text))[greatest(1, cardinality(known_ips) - 18):]
WHERE id = @id AND NOT (@ip::text = ANY(known_ips))
RETURNING cardinality(known_ips)::int AS known;

-- name: ClearUserLoginIPs :one
-- Backlog 137: de gekende adressen wissen; geeft terug hoeveel er waren.
WITH old AS (SELECT u.id, cardinality(u.known_ips)::int AS n FROM users u WHERE u.id = @id FOR UPDATE)
UPDATE users SET known_ips = '{}' FROM old WHERE users.id = old.id
RETURNING old.n AS cleared;

-- name: ListUsersOverview :many
-- Backlog 338: alle accounts voor `user list`, met de laatste login.
-- Nooit aangemeld: last_login is 1970-01-01.
SELECT u.username, u.role, (u.totp_enabled_at IS NOT NULL)::boolean AS totp, u.break_glass, u.note, (u.disabled_at IS NOT NULL)::boolean AS disabled,
    (u.oidc_subject IS NOT NULL)::boolean AS linked,
    coalesce((SELECT max(e.ts) FROM events e WHERE e.action = 'auth.login' AND e.subject_type = 'user' AND e.subject_id = u.id::text), 'epoch')::timestamptz AS last_login
FROM users u ORDER BY lower(u.username);

-- name: SetUserBreakGlass :exec
UPDATE users SET break_glass = $2, updated_at = now() WHERE id = $1;

-- name: ListPlainTOTPSecrets :many
-- Users whose TOTP secret is not sealed with the master key yet (security
-- review CF-12); sealed values start with "cfbox1:".
SELECT id, totp_secret FROM users WHERE totp_secret IS NOT NULL AND totp_secret NOT LIKE 'cfbox1:%';

-- name: ReplaceTOTPSecret :execrows
-- Replaces a plain TOTP secret by its sealed form, only when it did not
-- change in between.
UPDATE users SET totp_secret = sqlc.arg(sealed)::text WHERE id = sqlc.arg(id) AND totp_secret = sqlc.arg(plain)::text;
