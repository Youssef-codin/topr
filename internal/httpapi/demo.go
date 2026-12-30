package httpapi

import "net/http"

func (s *server) resetDemo(r *http.Request) (any, error) {
	account, err := s.account(r)
	if err != nil {
		return nil, err
	}
	account, err = s.Demo.Reset(r.Context(), account)
	if err != nil {
		return nil, err
	}
	return toAccountResponse(account), nil
}
