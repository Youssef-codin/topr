-- name: InsertTransfer :one
INSERT INTO transfers (id, from_account, to_account, amount, note, scheduled_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (id) DO NOTHING
RETURNING *;

-- name: GetTransfer :one
SELECT * FROM transfers WHERE id = $1;

-- name: ClaimTransfer :one
SELECT * FROM transfers
WHERE id = $1 AND status = 'pending'
FOR UPDATE;

-- name: ClaimDueTransfer :one
SELECT * FROM transfers
WHERE status = 'pending' AND scheduled_at <= NOW()
  AND id <> ALL(sqlc.arg(skip)::uuid[]) -- must not be NULL
ORDER BY scheduled_at, id
LIMIT 1
FOR UPDATE SKIP LOCKED;

-- name: FinishTransfer :one
UPDATE transfers SET status = $2, updated_at = NOW()
WHERE id = $1 AND status = 'pending'
RETURNING *;

-- name: CancelTransfer :one
UPDATE transfers SET status = 'cancelled', updated_at = NOW()
WHERE id = $1 AND from_account = $2
  AND status = 'pending' AND scheduled_at IS NOT NULL
RETURNING *;

-- name: ListTransfers :many
SELECT * FROM transfers
WHERE (from_account = sqlc.arg(account_id) OR to_account = sqlc.arg(account_id))
  AND (sqlc.narg(cursor)::uuid IS NULL OR id < sqlc.narg(cursor)::uuid)
ORDER BY id DESC
LIMIT sqlc.arg(max_rows);
