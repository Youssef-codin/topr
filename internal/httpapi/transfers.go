package httpapi

import (
	"context"
	"net/http"
	"time"

	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
	"github.com/Youssef-codin/topr/internal/page"
	"github.com/Youssef-codin/topr/internal/transfers"
	"github.com/google/uuid"
)

type transferResponse struct {
	repo.Transfer
	FromUsername string `json:"from_username"`
	ToUsername   string `json:"to_username"`
}

// withUsernames names both sides of each transfer.
func (s *server) withUsernames(ctx context.Context, transfers []repo.Transfer) ([]transferResponse, error) {
	ids := make([]uuid.UUID, 0, 2*len(transfers))
	for _, t := range transfers {
		ids = append(ids, t.FromAccount, t.ToAccount)
	}
	usernames, err := s.Accounts.Usernames(ctx, ids)
	if err != nil {
		return nil, err
	}

	named := make([]transferResponse, len(transfers))
	for i, t := range transfers {
		named[i] = transferResponse{
			Transfer:     t,
			FromUsername: usernames[t.FromAccount],
			ToUsername:   usernames[t.ToAccount],
		}
	}
	return named, nil
}

func (s *server) toTransferResponse(ctx context.Context, transfer repo.Transfer) (transferResponse, error) {
	named, err := s.withUsernames(ctx, []repo.Transfer{transfer})
	if err != nil {
		return transferResponse{}, err
	}
	return named[0], nil
}

func (s *server) createTransfer(r *http.Request) (any, error) {
	var body struct {
		ID          uuid.UUID  `json:"id"`
		To          uuid.UUID  `json:"to"`
		Amount      int64      `json:"amount"`
		Note        string     `json:"note"`
		ScheduledAt *time.Time `json:"scheduled_at"`
	}
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	if !validText(body.Note) {
		return nil, requestError("invalid note")
	}
	account, err := s.account(r)
	if err != nil {
		return nil, err
	}
	transfer, err := s.Transfers.Create(r.Context(), transfers.CreateParams{
		ID:          body.ID,
		From:        account.ID, // the caller's, never from the body
		To:          body.To,
		Amount:      body.Amount,
		Note:        body.Note,
		ScheduledAt: body.ScheduledAt,
	})
	if err != nil {
		return nil, err
	}
	return s.toTransferResponse(r.Context(), transfer)
}

func (s *server) listTransfers(r *http.Request) (any, error) {
	cursor, limit, err := idPage(r)
	if err != nil {
		return nil, err
	}
	account, err := s.account(r)
	if err != nil {
		return nil, err
	}
	list, err := s.Transfers.List(r.Context(), account.ID, cursor, limit)
	if err != nil {
		return nil, err
	}
	items, err := s.withUsernames(r.Context(), list.Items)
	if err != nil {
		return nil, err
	}
	return page.Page[transferResponse]{Items: items, NextCursor: list.NextCursor}, nil
}

func (s *server) getTransfer(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	account, err := s.account(r)
	if err != nil {
		return nil, err
	}
	transfer, err := s.Transfers.Get(r.Context(), id, account.ID)
	if err != nil {
		return nil, err
	}
	return s.toTransferResponse(r.Context(), transfer)
}

func (s *server) cancelTransfer(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	account, err := s.account(r)
	if err != nil {
		return nil, err
	}
	transfer, err := s.Transfers.Cancel(r.Context(), id, account.ID)
	if err != nil {
		return nil, err
	}
	return s.toTransferResponse(r.Context(), transfer)
}
