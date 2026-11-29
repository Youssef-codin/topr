package httpapi

import (
	"net/http"

	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
	"github.com/Youssef-codin/topr/internal/topups"
	"github.com/google/uuid"
)

type createdTopupResponse struct {
	repo.Topup
	ClientSecret string `json:"client_secret,omitempty"`
}

func (s *server) createTopup(r *http.Request) (any, error) {
	var body struct {
		ID     uuid.UUID `json:"id"`
		Amount int64     `json:"amount"`
	}
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	account, err := s.account(r)
	if err != nil {
		return nil, err
	}
	created, err := s.Topups.Create(r.Context(),
		topups.CreateParams{ID: body.ID, Account: account.ID, Amount: body.Amount})
	if err != nil {
		return nil, err
	}
	return createdTopupResponse{Topup: created.Topup, ClientSecret: created.ClientSecret}, nil
}

func (s *server) listTopups(r *http.Request) (any, error) {
	cursor, limit, err := idPage(r)
	if err != nil {
		return nil, err
	}
	account, err := s.account(r)
	if err != nil {
		return nil, err
	}
	return s.Topups.List(r.Context(), account.ID, cursor, limit)
}

func (s *server) getTopup(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	account, err := s.account(r)
	if err != nil {
		return nil, err
	}
	return s.Topups.Get(r.Context(), id, account.ID)
}
