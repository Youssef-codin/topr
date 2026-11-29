//go:build integration

package integration

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Youssef-codin/topr/internal/auth"
	"github.com/Youssef-codin/topr/internal/httpapi"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type body = map[string]any

type client struct {
	t       *testing.T
	handler http.Handler
	key     ed25519.PrivateKey
	topups  *fakeProvider
}

// newClient serves the real API, with tokens checked against a local JWKS.
func newClient(t *testing.T) *client {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"keys":[{"kid":"k","kty":"OKP","crv":"Ed25519","x":%q}]}`,
			base64.RawURLEncoding.EncodeToString(public))
	}))
	t.Cleanup(jwks.Close)
	verifier, err := auth.NewVerifier(auth.Config{Issuer: "test", JWKSURL: jwks.URL})
	require.NoError(t, err)

	topupSvc, provider := newTopups()
	return &client{t: t, key: private, topups: provider, handler: httpapi.New(httpapi.Deps{
		Auth: verifier, Accounts: accts, Transfers: xfers, Topups: topupSvc,
	})}
}

// do sends a request as user, or with no token if user is empty.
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
		token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.MapClaims{
			"iss": "test", "sub": user, "aud": []string{"topr"}, "exp": time.Now().Add(time.Minute).Unix(),
		})
		token.Header["kid"] = "k"
		signed, err := token.SignedString(c.key)
		require.NoError(c.t, err)
		r.Header.Set(auth.Header, signed)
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
	c.expect(401, "", "GET", "/accounts/me", nil)
	c.expect(401, "", "POST", "/webhook/stripe", nil)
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
