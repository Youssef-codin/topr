// Package demo keeps the shared demo account usable: visitors spend its money,
// and each new visit puts the balance back.
package demo

import (
	"context"
	"errors"
	"fmt"

	"github.com/Youssef-codin/topr/internal/db"
	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
	"github.com/Youssef-codin/topr/internal/ledger"
	"github.com/google/uuid"
)

const (
	// Username is the demo account's. Portl's sign-in page fills in its login.
	Username = "rich"
	// StartBalance is what every demo visit starts with, in piastres.
	StartBalance int64 = 121_602_500

	provider = "demo" // names the clearing account resets are paid from and to
)

var ErrNotDemoAccount = errors.New("only the demo account can be reset")

type Service struct {
	db     *db.DB
	ledger *ledger.Ledger
}

func NewService(database *db.DB, l *ledger.Ledger) *Service {
	return &Service{db: database, ledger: l}
}

// Reset puts the demo account's balance back to StartBalance and returns the
// account as it is afterwards. Its transfers and top-ups are left alone.
func (s *Service) Reset(ctx context.Context, account repo.Account) (repo.Account, error) {
	if account.Username != Username {
		return repo.Account{}, ErrNotDemoAccount
	}
	err := s.db.WithTx(ctx, func(txCtx context.Context) error {
		return s.restoreBalance(txCtx, account.ID)
	})
	if err != nil {
		return repo.Account{}, fmt.Errorf("reset demo account: %w", err)
	}
	account.Balance = StartBalance
	return account, nil
}

func (s *Service) restoreBalance(txCtx context.Context, account uuid.UUID) error {
	// Locked until commit, so no transfer can change it between the read and the move.
	balance, err := s.db.GetDBTX(txCtx).LockBalance(txCtx, account)
	if err != nil {
		return fmt.Errorf("lock balance: %w", err)
	}
	if balance == StartBalance {
		return nil
	}

	clearing, err := s.ledger.ClearingAccount(txCtx, provider)
	if err != nil {
		return fmt.Errorf("clearing account: %w", err)
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	ref := ledger.Ref{Type: ledger.RefDemoReset, ID: id}

	if balance < StartBalance {
		return s.ledger.Move(txCtx, clearing, account, StartBalance-balance, ref)
	}
	return s.ledger.Move(txCtx, account, clearing, balance-StartBalance, ref)
}
