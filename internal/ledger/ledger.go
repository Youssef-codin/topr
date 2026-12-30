// Package ledger is the only writer of accounts.balance and ledger_entries.
package ledger

import (
	"context"
	"errors"
	"fmt"

	"github.com/Youssef-codin/topr/internal/db"
	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var (
	ErrInsufficientFunds = errors.New("insufficient funds")
	ErrAccountNotFound   = errors.New("account not found")
	ErrInvalidMove       = errors.New("invalid move")
)

type RefType string

const (
	RefTransfer  RefType = "transfer"
	RefTopup     RefType = "topup"
	RefDemoReset RefType = "demo_reset"
)

// Ref names the record that caused a move.
type Ref struct {
	Type RefType
	ID   uuid.UUID
}

type Ledger struct {
	db *db.DB
}

func New(database *db.DB) *Ledger {
	return &Ledger{db: database}
}

// ClearingAccount returns the id of the provider's clearing account, the
// account its top-ups are paid from. ErrAccountNotFound means the schema has
// no clearing account for that provider.
func (l *Ledger) ClearingAccount(ctx context.Context, provider string) (uuid.UUID, error) {
	id, err := l.db.GetDBTX(ctx).GetClearingAccount(ctx, provider)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrAccountNotFound
	}
	return id, err
}

// IsClearingAccount reports whether id is a provider's clearing account.
func (l *Ledger) IsClearingAccount(ctx context.Context, id uuid.UUID) (bool, error) {
	return l.db.GetDBTX(ctx).IsClearingAccount(ctx, id)
}

// Move transfers amount piastres between two accounts. It must be called inside
// the caller's transaction and never starts its own.
//
// ErrInsufficientFunds and ErrAccountNotFound are returned before anything is
// written, so the caller may carry on with the transaction. After any other
// error the caller must roll back.
func (l *Ledger) Move(txCtx context.Context, from, to uuid.UUID, amount int64, ref Ref) error {
	if !db.InTx(txCtx) {
		return db.ErrNoTx
	}
	if amount <= 0 || from == to {
		return ErrInvalidMove
	}
	q := l.db.GetDBTX(txCtx)

	locked, err := q.LockAccounts(txCtx, []uuid.UUID{from, to})
	if err != nil {
		return fmt.Errorf("lock accounts: %w", err)
	}
	if len(locked) != 2 {
		return ErrAccountNotFound
	}

	rows, err := q.DebitAccount(txCtx, repo.DebitAccountParams{ID: from, Amount: amount})
	if err != nil {
		return fmt.Errorf("debit: %w", err)
	}
	if rows == 0 {
		return ErrInsufficientFunds
	}

	rows, err = q.CreditAccount(txCtx, repo.CreditAccountParams{ID: to, Amount: amount})
	if err != nil {
		return fmt.Errorf("credit: %w", err)
	}
	if rows != 1 {
		return fmt.Errorf("credit: updated %d rows", rows)
	}

	for _, e := range []repo.InsertLedgerEntryParams{
		{AccountID: from, Amount: -amount, RefType: string(ref.Type), RefID: ref.ID},
		{AccountID: to, Amount: amount, RefType: string(ref.Type), RefID: ref.ID},
	} {
		if err := q.InsertLedgerEntry(txCtx, e); err != nil {
			return fmt.Errorf("insert ledger entry: %w", err)
		}
	}
	return nil
}
