package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/Youssef-codin/topr/internal/auth"
	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
	"github.com/google/uuid"
)

type accountResponse struct {
	ID        uuid.UUID `json:"id"`
	Username  string    `json:"username"`
	Balance   int64     `json:"balance"` // piastres
	CreatedAt time.Time `json:"created_at"`
}

func toAccountResponse(a repo.Account) accountResponse {
	return accountResponse{ID: a.ID, Username: a.Username, Balance: a.Balance, CreatedAt: a.CreatedAt.Time}
}

func (s *server) openAccount(r *http.Request) (any, error) {
	var body struct {
		Username string `json:"username"`
	}
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	userID, ok := auth.UserID(r.Context())
	if !ok {
		return nil, errors.New("no verified user in context")
	}
	account, err := s.Accounts.Open(r.Context(), userID, body.Username)
	if err != nil {
		return nil, err
	}
	return toAccountResponse(account), nil
}

func (s *server) getAccount(r *http.Request) (any, error) {
	account, err := s.account(r)
	if err != nil {
		return nil, err
	}
	return toAccountResponse(account), nil
}

func (s *server) searchAccounts(r *http.Request) (any, error) {
	// Searching is for people who can then pay someone.
	if _, err := s.account(r); err != nil {
		return nil, err
	}
	query := r.URL.Query()
	prefix, cursor := query.Get("username"), query.Get("cursor")
	if prefix == "" || !validText(prefix) {
		return nil, requestError("username prefix is required")
	}
	if !validText(cursor) {
		return nil, requestError("invalid cursor")
	}
	limit, err := limitParam(r)
	if err != nil {
		return nil, err
	}
	return s.Accounts.Search(r.Context(), prefix, cursor, limit)
}
