//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Youssef-codin/topr/internal/auth"
	"github.com/Youssef-codin/topr/internal/httpapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type body = map[string]any

type client struct {
	t       *testing.T
	handler http.Handler
	topups  *fakeProvider
}

// newClient serves the real API.
func newClient(t *testing.T) *client {
	topupSvc, provider := newTopups()
	return &client{t: t, topups: provider, handler: httpapi.New(httpapi.Deps{
		Accounts: accts, Transfers: xfers, Topups: topupSvc, Demo: demos,
	})}
}

// do sends a request as the gateway would for user, or with no user if empty.
func (c *client) do(user, method, path string, in any) (int, body) {
	c.t.Helper()
	raw, ok := in.(string)
	if !ok && in != nil {
		encoded, err := json.Marshal(in)
		require.NoError(c.t, err)
		raw = string(encoded)
	}
	r := httptest.NewRequest(method, path, strings.NewReader(raw))
	if user != "" {
		r.Header.Set(auth.Header, user)
	}
	w := httptest.NewRecorder()
	c.handler.ServeHTTP(w, r)
	var out body
	if strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		require.NoError(c.t, json.Unmarshal(w.Body.Bytes(), &out))
	}
	return w.Code, out
}

// expect asserts the status and returns the body.
func (c *client) expect(status int, user, method, path string, in any) body {
	c.t.Helper()
	got, out := c.do(user, method, path, in)
	assert.Equal(c.t, status, got, "%s %s as %q: %v", method, path, user, out)
	return out
}

func TestHTTP_AuthAndAccounts_Integration(t *testing.T) {
	reset(t)
	c := newClient(t)

	c.expect(204, "", "GET", "/healthx", nil)
	for _, route := range []string{
		"POST /accounts", "GET /accounts", "GET /accounts/me",
		"POST /transfers", "GET /transfers", "GET /transfers/x", "DELETE /transfers/x",
		"POST /topups", "GET /topups", "GET /topups/x",
		"POST /demo/reset",
	} {
		method, path, _ := strings.Cut(route, " ")
		c.expect(403, "", method, path, nil)
	}
	c.expect(403, "", "POST", "/webhook/stripe", nil)
	c.expect(403, "u1", "GET", "/accounts/me", nil)
	c.expect(403, "u1", "GET", "/accounts?username=a", nil)
	c.expect(403, "u1", "POST", "/transfers", body{"id": newID(), "to": newID(), "amount": 1})

	c.expect(400, "u1", "POST", "/accounts", body{"username": "No Spaces"})
	c.expect(400, "u1", "POST", "/accounts", body{"username": "alice", "balance": 100})
	c.expect(400, "u1", "POST", "/accounts", `{"username":"alice"}{}`)
	c.expect(400, "u1", "POST", "/accounts", "")
	opened := c.expect(200, "u1", "POST", "/accounts", body{"username": "alice"})
	assert.Equal(t, "alice", opened["username"])
	assert.EqualValues(t, 0, opened["balance"])
	assert.NotContains(t, opened, "user_id")
	assert.Equal(t, opened["id"], c.expect(200, "u1", "POST", "/accounts", body{"username": "alice"})["id"])
	assert.Equal(t, opened["id"], c.expect(200, "u1", "GET", "/accounts/me", nil)["id"])
	c.expect(409, "u2", "POST", "/accounts", body{"username": "alice"})

	found := c.expect(200, "u1", "GET", "/accounts?username=al", nil)
	assert.Len(t, found["items"], 1)
	for _, query := range []string{"", "?username=", "?username=%00", "?username=a&cursor=%ff", "?username=a&limit=x"} {
		c.expect(400, "u1", "GET", "/accounts"+query, nil)
	}
}

func TestHTTP_Transfers_Integration(t *testing.T) {
	reset(t)
	c := newClient(t)
	alice := open(t, "alice", 5000)
	bob := open(t, "bob", 0)
	open(t, "carol", 0)
	const a, b, other = "user-alice", "user-bob", "user-carol"

	send := body{"id": newID(), "to": bob, "amount": 2000, "note": "lunch"}
	sent := c.expect(200, a, "POST", "/transfers", send)
	assert.Equal(t, "completed", sent["status"])
	assert.Equal(t, alice.String(), sent["from_account"])
	assert.Equal(t, "lunch", sent["note"])
	assert.Equal(t, "alice", sent["from_username"])
	assert.Equal(t, "bob", sent["to_username"])
	for _, user := range []string{a, b} {
		items := c.expect(200, user, "GET", "/transfers", nil)["items"].([]any)
		require.Len(t, items, 1)
		assert.Equal(t, "alice", items[0].(body)["from_username"])
		assert.Equal(t, "bob", items[0].(body)["to_username"])
	}
	c.expect(200, a, "POST", "/transfers", send)
	assert.EqualValues(t, 3000, balance(t, alice))
	c.expect(409, b, "POST", "/transfers", body{"id": send["id"], "to": alice, "amount": 1})

	poor := c.expect(200, a, "POST", "/transfers", body{"id": newID(), "to": bob, "amount": 99999})
	assert.Equal(t, "failed", poor["status"])

	c.expect(400, a, "POST", "/transfers", body{"to": bob, "amount": 1})
	c.expect(400, a, "POST", "/transfers", body{"id": newID(), "to": bob, "amount": -5})
	c.expect(400, a, "POST", "/transfers", body{"id": newID(), "to": bob, "amount": 1.5})
	c.expect(400, a, "POST", "/transfers", body{"id": newID(), "to": alice, "amount": 1})
	c.expect(400, a, "POST", "/transfers", body{"id": newID(), "to": bob, "amount": 1, "note": "a\x00"})
	c.expect(400, a, "POST", "/transfers", body{"id": newID(), "to": bob, "amount": 1, "from": bob})
	c.expect(404, a, "POST", "/transfers", body{"id": newID(), "to": newID(), "amount": 1})

	later := c.expect(200, a, "POST", "/transfers", body{
		"id": newID(), "to": bob, "amount": 100, "scheduled_at": time.Now().Add(time.Hour),
	})
	path := "/transfers/" + later["id"].(string)
	c.expect(200, b, "GET", path, nil)
	c.expect(404, other, "GET", path, nil)
	c.expect(404, b, "DELETE", path, nil)
	assert.Equal(t, "cancelled", c.expect(200, a, "DELETE", path, nil)["status"])
	c.expect(409, a, "DELETE", path, nil)
	c.expect(400, a, "GET", "/transfers/nope", nil)

	first := c.expect(200, b, "GET", "/transfers?limit=2", nil)
	assert.Len(t, first["items"], 2)
	second := c.expect(200, b, "GET", "/transfers?limit=2&cursor="+first["next_cursor"].(string), nil)
	assert.Len(t, second["items"], 1)
	assert.Nil(t, second["next_cursor"])
	assert.Empty(t, c.expect(200, other, "GET", "/transfers", nil)["items"])
	c.expect(400, a, "GET", "/transfers?cursor=nope", nil)
	c.expect(400, a, "GET", "/transfers?limit=0", nil)
	checkBooks(t)
}

func TestHTTP_Topups_Integration(t *testing.T) {
	reset(t)
	c := newClient(t)
	open(t, "alice", 0)
	open(t, "bob", 0)
	const a, b = "user-alice", "user-bob"
	topup := body{"id": newID(), "amount": 5000}

	c.topups.down = true
	failed := c.expect(502, a, "POST", "/topups", topup)
	assert.Equal(t, "payment provider unavailable", failed["error"], "the cause is not exposed")
	c.topups.down = false

	created := c.expect(200, a, "POST", "/topups", topup)
	assert.Equal(t, "pending", created["status"])
	assert.NotEmpty(t, created["client_secret"])
	c.expect(409, b, "POST", "/topups", topup)
	c.expect(400, a, "POST", "/topups", body{"id": newID(), "amount": 999})

	path := "/topups/" + created["id"].(string)
	got := c.expect(200, a, "GET", path, nil)
	assert.NotContains(t, got, "client_secret")
	c.expect(404, b, "GET", path, nil)
	assert.Len(t, c.expect(200, a, "GET", "/topups", nil)["items"], 1)
	assert.Empty(t, c.expect(200, b, "GET", "/topups", nil)["items"])
}
