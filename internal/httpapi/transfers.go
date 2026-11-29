package httpapi

import (
	"net/http"
	"time"

	"github.com/Youssef-codin/topr/internal/transfers"
	"github.com/google/uuid"
)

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
	return s.Transfers.Create(r.Context(), transfers.CreateParams{
		ID:          body.ID,
		From:        account.ID, // the caller's, never from the body
		To:          body.To,
		Amount:      body.Amount,
		Note:        body.Note,
		ScheduledAt: body.ScheduledAt,
	})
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
	return s.Transfers.List(r.Context(), account.ID, cursor, limit)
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
	return s.Transfers.Get(r.Context(), id, account.ID)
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
	return s.Transfers.Cancel(r.Context(), id, account.ID)
}
