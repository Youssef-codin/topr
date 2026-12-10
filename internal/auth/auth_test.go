package auth

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMiddleware(t *testing.T) {
	handler := Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, ok := UserID(r.Context())
		assert.True(t, ok)
		fmt.Fprint(w, userID)
	}))
	serve := func(headers map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		for name, value := range headers {
			r.Header.Set(name, value)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	w := serve(map[string]string{"x-user-id": "usr_Ab1"})
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "usr_Ab1", w.Body.String())

	// No other header names a user.
	for _, headers := range []map[string]string{
		nil,
		{Header: ""},
		{"Authorization": "Bearer x", "X-Access-Token": "x", "X-User-Email": "a@example.com"},
	} {
		assert.Equal(t, http.StatusForbidden, serve(headers).Code, headers)
	}
}
