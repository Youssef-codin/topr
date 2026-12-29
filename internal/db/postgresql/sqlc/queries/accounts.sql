-- name: InsertAccount :exec
INSERT INTO accounts (id, user_id, username)
VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO NOTHING;

-- name: GetAccountByUserID :one
SELECT * FROM accounts WHERE user_id = sqlc.arg(user_id)::text;

-- name: SearchAccounts :many
-- pattern is an escaped LIKE prefix; after is the last username of the previous page.
SELECT id, username FROM accounts
WHERE user_id IS NOT NULL
  AND username LIKE sqlc.arg(pattern)::text
  AND username > sqlc.arg(after)::text
ORDER BY username
LIMIT sqlc.arg(max_rows);

-- name: GetUsernames :many
SELECT id, username FROM accounts WHERE id = ANY(sqlc.arg(ids)::uuid[]);
