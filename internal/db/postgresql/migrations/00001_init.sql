-- +goose Up
CREATE TYPE transfer_status AS ENUM ('pending', 'completed', 'failed', 'cancelled');
CREATE TYPE topup_status AS ENUM ('pending', 'processing', 'succeeded', 'canceled', 'expired');

-- The all-zero id is the stripe_clearing system account: it has no user and is
-- the only account allowed to go negative.
CREATE TABLE accounts (
    id         UUID PRIMARY KEY,
    user_id    TEXT UNIQUE,
    username   TEXT COLLATE "C" NOT NULL UNIQUE,
    balance    BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (balance >= 0 OR id = '00000000-0000-0000-0000-000000000000'),
    CHECK (user_id IS NOT NULL OR id = '00000000-0000-0000-0000-000000000000')
);

INSERT INTO accounts (id, username)
VALUES ('00000000-0000-0000-0000-000000000000', 'stripe_clearing');

CREATE TABLE ledger_entries (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL REFERENCES accounts(id),
    amount     BIGINT NOT NULL CHECK (amount <> 0),
    ref_type   TEXT NOT NULL CHECK (ref_type IN ('transfer', 'topup')),
    ref_id     UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Safety net: one transfer or top-up can touch an account only once.
    UNIQUE (ref_type, ref_id, account_id)
);

CREATE INDEX idx_ledger_entries_account ON ledger_entries (account_id, id);

CREATE TABLE transfers (
    id           UUID PRIMARY KEY,
    from_account UUID NOT NULL REFERENCES accounts(id),
    to_account   UUID NOT NULL REFERENCES accounts(id),
    amount       BIGINT NOT NULL CHECK (amount > 0),
    note         TEXT,
    status       transfer_status NOT NULL DEFAULT 'pending',
    scheduled_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (from_account <> to_account)
);

CREATE INDEX idx_transfers_from ON transfers (from_account, id);
CREATE INDEX idx_transfers_to ON transfers (to_account, id);
CREATE INDEX idx_transfers_due ON transfers (scheduled_at)
    WHERE status = 'pending' AND scheduled_at IS NOT NULL;

CREATE TABLE topups (
    id                 UUID PRIMARY KEY,
    account_id         UUID NOT NULL REFERENCES accounts(id),
    amount             BIGINT NOT NULL CHECK (amount >= 1000),
    status             topup_status NOT NULL DEFAULT 'pending',
    provider           TEXT NOT NULL,
    provider_intent_id TEXT UNIQUE,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_topups_account ON topups (account_id, id);

-- +goose Down
DROP TABLE topups;
DROP TABLE transfers;
DROP TABLE ledger_entries;
DROP TABLE accounts;
DROP TYPE topup_status;
DROP TYPE transfer_status;
