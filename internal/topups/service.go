// Package topups adds money to accounts through a payment provider.
package topups

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/Youssef-codin/topr/internal/db"
	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
	"github.com/Youssef-codin/topr/internal/ledger"
	"github.com/Youssef-codin/topr/internal/page"
	"github.com/Youssef-codin/topr/internal/payment"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// MinAmount is the smallest top-up, in piastres.
const MinAmount = 1000

var (
	ErrNotFound     = errors.New("top-up not found")
	ErrInvalidID    = errors.New("id must be a UUIDv7")
	ErrAmountTooLow = errors.New("amount is below the minimum")
	ErrIDConflict   = errors.New("top-up id already in use")
	ErrProvider     = errors.New("payment provider unavailable")
)

type CreateParams struct {
	ID      uuid.UUID // client-generated UUIDv7, the idempotency key
	Account uuid.UUID // the caller's account, taken from their token
	Amount  int64
}

type Created struct {
	Topup repo.Topup
	// ClientSecret is empty once the top-up can no longer be paid.
	ClientSecret string
}

type Service struct {
	db       *db.DB
	ledger   *ledger.Ledger
	provider payment.Provider
}

func NewService(database *db.DB, l *ledger.Ledger, provider payment.Provider) *Service {
	return &Service{db: database, ledger: l, provider: provider}
}

// Create stores a pending top-up and opens a payment intent for it. It never
// moves money. Replaying an id returns the stored top-up and its intent, so a
// request that failed at the provider can simply be retried.
//
// It must not run inside a transaction: the row has to be committed before the
// provider is called.
func (s *Service) Create(ctx context.Context, p CreateParams) (Created, error) {
	switch {
	case p.ID.Version() != 7:
		return Created{}, ErrInvalidID
	case p.Amount < MinAmount:
		return Created{}, ErrAmountTooLow
	case db.InTx(ctx):
		return Created{}, errors.New("topups.Create called inside a transaction")
	}
	q := s.db.GetDBTX(ctx)

	topup, err := q.InsertTopup(ctx, repo.InsertTopupParams{
		ID:        p.ID,
		AccountID: p.Account,
		Amount:    p.Amount,
		Provider:  s.provider.Name(),
	})
	if errors.Is(err, pgx.ErrNoRows) { // replay
		topup, err = q.GetTopup(ctx, p.ID)
		if err == nil && topup.AccountID != p.Account {
			return Created{}, ErrIDConflict
		}
	}
	if err != nil {
		return Created{}, fmt.Errorf("insert top-up: %w", err)
	}

	if topup.Status != repo.TopupStatusPending && topup.Status != repo.TopupStatusProcessing {
		return Created{Topup: topup}, nil
	}

	// Fetch a saved intent rather than creating again: providers forget
	// idempotency keys (Stripe after 24 hours) and would open a second one.
	if topup.ProviderIntentID.Valid {
		intent, err := s.provider.GetIntent(ctx, topup.ProviderIntentID.String)
		if err != nil {
			return Created{}, fmt.Errorf("%w: %w", ErrProvider, err)
		}
		return Created{Topup: topup, ClientSecret: intent.ClientSecret}, nil
	}

	// The stored amount, so a replay sends the provider identical parameters.
	intent, err := s.provider.CreateIntent(ctx, payment.IntentRequest{TopupID: topup.ID, Amount: topup.Amount})
	if err != nil {
		return Created{}, fmt.Errorf("%w: %w", ErrProvider, err)
	}
	topup, err = q.SetTopupIntent(ctx, repo.SetTopupIntentParams{ID: topup.ID, IntentID: intent.ID})
	if err != nil {
		return Created{}, fmt.Errorf("save intent id: %w", err)
	}
	// The secret is only handed out for the intent the webhook can match.
	if topup.ProviderIntentID.String != intent.ID {
		return Created{}, fmt.Errorf("%w: top-up %s already has another intent", ErrProvider, topup.ID)
	}
	return Created{Topup: topup, ClientSecret: intent.ClientSecret}, nil
}

// HandleEvent verifies a provider webhook and applies it. Repeated and
// out-of-order events change nothing. It returns payment.ErrInvalidEvent for a
// request that fails verification; any other error means retry later.
func (s *Service) HandleEvent(ctx context.Context, payload []byte, header http.Header) error {
	event, err := s.provider.ParseEvent(payload, header)
	if err != nil {
		return err
	}
	q := s.db.GetDBTX(ctx)
	name := s.provider.Name()

	switch event.Type {
	case payment.EventProcessing:
		_, err = q.MarkTopupProcessing(ctx, repo.MarkTopupProcessingParams{Provider: name, IntentID: event.IntentID})
	case payment.EventCanceled:
		_, err = q.CancelTopup(ctx, repo.CancelTopupParams{Provider: name, IntentID: event.IntentID})
	case payment.EventSucceeded:
		err = s.credit(ctx, event.IntentID)
	}
	if err != nil {
		return fmt.Errorf("apply %s for intent %s: %w", event.Type, event.IntentID, err)
	}
	return nil
}

// credit marks the top-up succeeded and moves its amount in one transaction.
// The guarded update makes it happen once however often it is delivered.
func (s *Service) credit(ctx context.Context, intentID string) error {
	return s.db.WithTx(ctx, func(txCtx context.Context) error {
		q := s.db.GetDBTX(txCtx)

		topup, err := q.SucceedTopup(txCtx, repo.SucceedTopupParams{Provider: s.provider.Name(), IntentID: intentID})
		if errors.Is(err, pgx.ErrNoRows) {
			return s.logUncredited(txCtx, intentID)
		}
		if err != nil {
			return fmt.Errorf("mark succeeded: %w", err)
		}
		clearing, err := s.ledger.ClearingAccount(txCtx, topup.Provider)
		if err != nil {
			return fmt.Errorf("clearing account: %w", err)
		}
		return s.ledger.Move(txCtx, clearing, topup.AccountID, topup.Amount,
			ledger.Ref{Type: ledger.RefTopup, ID: topup.ID})
	})
}

// logUncredited flags a paid intent that is not a duplicate delivery: money was
// taken and no account received it.
func (s *Service) logUncredited(ctx context.Context, intentID string) error {
	topup, err := s.db.GetDBTX(ctx).GetTopupByIntent(ctx,
		repo.GetTopupByIntentParams{Provider: s.provider.Name(), IntentID: intentID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		slog.ErrorContext(ctx, "payment succeeded for an unknown intent", "intent_id", intentID)
	case err != nil:
		return err
	case topup.Status != repo.TopupStatusSucceeded:
		slog.ErrorContext(ctx, "payment succeeded for a closed top-up",
			"intent_id", intentID, "topup_id", topup.ID, "status", topup.Status)
	}
	return nil
}

// Get returns one of the account's top-ups.
func (s *Service) Get(ctx context.Context, id, account uuid.UUID) (repo.Topup, error) {
	t, err := s.db.GetDBTX(ctx).GetTopup(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && t.AccountID != account) {
		return repo.Topup{}, ErrNotFound
	}
	if err != nil {
		return repo.Topup{}, err
	}
	return t, nil
}

// List returns the account's top-ups, newest id first.
func (s *Service) List(ctx context.Context, account uuid.UUID, cursor *uuid.UUID, limit int) (page.Page[repo.Topup], error) {
	limit = page.Limit(limit)
	params := repo.ListTopupsParams{AccountID: account, MaxRows: int32(limit + 1)}
	if cursor != nil {
		params.Cursor = pgtype.UUID{Bytes: *cursor, Valid: true}
	}

	rows, err := s.db.GetDBTX(ctx).ListTopups(ctx, params)
	if err != nil {
		return page.Page[repo.Topup]{}, err
	}
	return page.New(rows, limit, func(t repo.Topup) string { return t.ID.String() }), nil
}
