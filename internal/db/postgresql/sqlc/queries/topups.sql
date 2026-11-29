-- name: InsertTopup :one
INSERT INTO topups (id, account_id, amount, provider)
VALUES ($1, $2, $3, $4)
ON CONFLICT (id) DO NOTHING
RETURNING *;

-- name: GetTopup :one
SELECT * FROM topups WHERE id = $1;

-- name: SetTopupIntent :one
-- The first intent saved wins.
UPDATE topups
SET provider_intent_id = COALESCE(provider_intent_id, sqlc.arg(intent_id)::text), updated_at = NOW()
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: MarkTopupProcessing :execrows
UPDATE topups SET status = 'processing', updated_at = NOW()
WHERE provider = sqlc.arg(provider) AND provider_intent_id = sqlc.arg(intent_id)::text
  AND status = 'pending';

-- name: CancelTopup :execrows
UPDATE topups SET status = 'canceled', updated_at = NOW()
WHERE provider = sqlc.arg(provider) AND provider_intent_id = sqlc.arg(intent_id)::text
  AND status IN ('pending', 'processing');

-- name: SucceedTopup :one
UPDATE topups SET status = 'succeeded', updated_at = NOW()
WHERE provider = sqlc.arg(provider) AND provider_intent_id = sqlc.arg(intent_id)::text
  AND status IN ('pending', 'processing')
RETURNING *;

-- name: GetTopupByIntent :one
SELECT * FROM topups
WHERE provider = sqlc.arg(provider) AND provider_intent_id = sqlc.arg(intent_id)::text;

-- name: ListTopups :many
SELECT * FROM topups
WHERE account_id = sqlc.arg(account_id)
  AND (sqlc.narg(cursor)::uuid IS NULL OR id < sqlc.narg(cursor)::uuid)
ORDER BY id DESC
LIMIT sqlc.arg(max_rows);
