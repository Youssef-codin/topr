-- name: LockAccounts :many
-- Locks in id order so opposing moves (A->B, B->A) cannot deadlock.
SELECT id FROM accounts
WHERE id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY id
FOR NO KEY UPDATE;

-- name: DebitAccount :execrows
UPDATE accounts SET balance = balance - sqlc.arg(amount)
WHERE id = sqlc.arg(id)
  AND (balance >= sqlc.arg(amount) OR provider IS NOT NULL);

-- name: CreditAccount :execrows
UPDATE accounts SET balance = balance + sqlc.arg(amount)
WHERE id = sqlc.arg(id);

-- name: InsertLedgerEntry :exec
INSERT INTO ledger_entries (account_id, amount, ref_type, ref_id)
VALUES ($1, $2, $3, $4);

-- name: GetClearingAccount :one
SELECT id FROM accounts WHERE provider = sqlc.arg(provider)::text;

-- name: IsClearingAccount :one
SELECT EXISTS (SELECT 1 FROM accounts WHERE id = $1 AND provider IS NOT NULL);

-- name: LockBalance :one
SELECT balance FROM accounts WHERE id = $1 FOR NO KEY UPDATE;
