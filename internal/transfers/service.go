// Package transfers sends, schedules and cancels transfers between accounts.
package transfers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Youssef-codin/topr/internal/db"
	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
	"github.com/Youssef-codin/topr/internal/ledger"
	"github.com/Youssef-codin/topr/internal/page"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

var (
	ErrNotFound          = errors.New("transfer not found")
	ErrInvalidID         = errors.New("id must be a UUIDv7")
	ErrInvalidAmount     = errors.New("amount must be positive")
	ErrSelfTransfer      = errors.New("cannot transfer to self")
	ErrRecipientNotFound = errors.New("recipient not found")
	ErrScheduleInPast    = errors.New("scheduled_at must be in the future")
	ErrIDConflict        = errors.New("transfer id already in use")
	ErrNotCancellable    = errors.New("only pending scheduled transfers can be cancelled")
)

type CreateParams struct {
	ID          uuid.UUID // client-generated UUIDv7, the idempotency key
	From        uuid.UUID // the sender's account: the caller's, never client input
	To          uuid.UUID
	Amount      int64
	Note        string
	ScheduledAt *time.Time // nil sends now
}

type Service struct {
	db     *db.DB
	ledger *ledger.Ledger
}

func NewService(database *db.DB, l *ledger.Ledger) *Service {
	return &Service{db: database, ledger: l}
}

// Create stores a transfer and, unless it is scheduled, executes it in the same
// transaction. Replaying an id returns the stored transfer. Insufficient funds
// is not an error: the transfer comes back with status failed.
func (s *Service) Create(ctx context.Context, p CreateParams) (repo.Transfer, error) {
	switch {
	case p.ID.Version() != 7:
		return repo.Transfer{}, ErrInvalidID
	case p.Amount <= 0:
		return repo.Transfer{}, ErrInvalidAmount
	case p.From == p.To:
		return repo.Transfer{}, ErrSelfTransfer
	}
	// Clearing accounts are only paid from, by top-ups.
	isClearing, err := s.ledger.IsClearingAccount(ctx, p.To)
	if err != nil {
		return repo.Transfer{}, err
	}
	if isClearing {
		return repo.Transfer{}, ErrRecipientNotFound
	}

	params := repo.InsertTransferParams{
		ID:          p.ID,
		FromAccount: p.From,
		ToAccount:   p.To,
		Amount:      p.Amount,
		Note:        pgtype.Text{String: p.Note, Valid: p.Note != ""},
	}
	if p.ScheduledAt != nil {
		params.ScheduledAt = pgtype.Timestamptz{Time: *p.ScheduledAt, Valid: true}
	}

	var transfer repo.Transfer
	err = s.db.WithTx(ctx, func(txCtx context.Context) error {
		q := s.db.GetDBTX(txCtx)

		inserted, err := q.InsertTransfer(txCtx, params)
		if errors.Is(err, pgx.ErrNoRows) { // replay
			transfer, err = q.GetTransfer(txCtx, p.ID)
			if err == nil && transfer.FromAccount != p.From {
				return ErrIDConflict
			}
			return err
		}
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok &&
			pgErr.ConstraintName == "transfers_to_account_fkey" {
			return ErrRecipientNotFound
		}
		if err != nil {
			return fmt.Errorf("insert transfer: %w", err)
		}

		if p.ScheduledAt != nil {
			// Checked only on first insert, so a late replay still succeeds.
			if !p.ScheduledAt.After(time.Now()) {
				return ErrScheduleInPast
			}
			transfer = inserted
			return nil
		}

		transfer, err = s.execute(txCtx, inserted.ID)
		return err
	})
	if err != nil {
		return repo.Transfer{}, err
	}
	return transfer, nil
}

// execute claims a pending transfer, moves the money and records the outcome.
// A transfer that is no longer pending is returned untouched.
func (s *Service) execute(txCtx context.Context, id uuid.UUID) (repo.Transfer, error) {
	q := s.db.GetDBTX(txCtx)

	t, err := q.ClaimTransfer(txCtx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return q.GetTransfer(txCtx, id)
	}
	if err != nil {
		return repo.Transfer{}, fmt.Errorf("claim transfer: %w", err)
	}

	status := repo.TransferStatusCompleted
	err = s.ledger.Move(txCtx, t.FromAccount, t.ToAccount, t.Amount,
		ledger.Ref{Type: ledger.RefTransfer, ID: t.ID})
	if errors.Is(err, ledger.ErrInsufficientFunds) {
		status = repo.TransferStatusFailed
	} else if err != nil {
		return repo.Transfer{}, fmt.Errorf("move: %w", err)
	}

	return q.FinishTransfer(txCtx, repo.FinishTransferParams{ID: t.ID, Status: status})
}

// RunDue executes every due scheduled transfer, one transaction each, and
// reports how many it processed. A transfer that fails unexpectedly stays
// pending for the next run and is skipped by this one, so it cannot hold up the
// rest; those failures come back joined. Safe to run concurrently.
func (s *Service) RunDue(ctx context.Context) (int, error) {
	done := 0
	skip := []uuid.UUID{} // not nil, which would reach the query as NULL
	var failures []error
	for {
		var id uuid.UUID // stays zero unless a transfer was claimed
		err := s.db.WithTx(ctx, func(txCtx context.Context) error {
			due, err := s.db.GetDBTX(txCtx).ClaimDueTransfer(txCtx, skip)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("claim due transfer: %w", err)
			}
			id = due.ID
			_, err = s.execute(txCtx, due.ID)
			return err
		})
		switch {
		case err == nil && id == uuid.Nil:
			return done, errors.Join(failures...)
		case err == nil:
			done++
		case id == uuid.Nil || ctx.Err() != nil: // nothing else can succeed either
			return done, errors.Join(append(failures, err)...)
		default:
			skip = append(skip, id)
			failures = append(failures, fmt.Errorf("transfer %s: %w", id, err))
		}
	}
}

// Cancel cancels the sender's pending scheduled transfer.
func (s *Service) Cancel(ctx context.Context, id, sender uuid.UUID) (repo.Transfer, error) {
	t, err := s.db.GetDBTX(ctx).CancelTransfer(ctx, repo.CancelTransferParams{ID: id, FromAccount: sender})
	if !errors.Is(err, pgx.ErrNoRows) {
		return t, err
	}

	t, err = s.Get(ctx, id, sender)
	if err != nil {
		return repo.Transfer{}, err
	}
	if t.FromAccount != sender {
		return repo.Transfer{}, ErrNotFound
	}
	return repo.Transfer{}, ErrNotCancellable
}

// Get returns a transfer the account sent or received.
func (s *Service) Get(ctx context.Context, id, account uuid.UUID) (repo.Transfer, error) {
	t, err := s.db.GetDBTX(ctx).GetTransfer(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return repo.Transfer{}, ErrNotFound
	}
	if err != nil {
		return repo.Transfer{}, err
	}
	if t.FromAccount != account && t.ToAccount != account {
		return repo.Transfer{}, ErrNotFound
	}
	return t, nil
}

// List returns transfers the account sent or received, newest id first.
func (s *Service) List(ctx context.Context, account uuid.UUID, cursor *uuid.UUID, limit int) (page.Page[repo.Transfer], error) {
	limit = page.Limit(limit)
	params := repo.ListTransfersParams{AccountID: account, MaxRows: int32(limit + 1)}
	if cursor != nil {
		params.Cursor = pgtype.UUID{Bytes: *cursor, Valid: true}
	}

	rows, err := s.db.GetDBTX(ctx).ListTransfers(ctx, params)
	if err != nil {
		return page.Page[repo.Transfer]{}, err
	}
	return page.New(rows, limit, func(t repo.Transfer) string { return t.ID.String() }), nil
}
