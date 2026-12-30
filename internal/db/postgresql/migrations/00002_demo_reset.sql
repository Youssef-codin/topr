-- +goose Up
-- The other side of every demo reset, so the books still sum to zero.
INSERT INTO accounts (id, provider, username)
VALUES (gen_random_uuid(), 'demo', 'demo_clearing');

ALTER TABLE ledger_entries DROP CONSTRAINT ledger_entries_ref_type_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_ref_type_check
    CHECK (ref_type IN ('transfer', 'topup', 'demo_reset'));

-- +goose Down
-- Fails once a reset has run: its ledger entries are history and are not deleted.
ALTER TABLE ledger_entries DROP CONSTRAINT ledger_entries_ref_type_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_ref_type_check
    CHECK (ref_type IN ('transfer', 'topup'));
DELETE FROM accounts WHERE provider = 'demo';
