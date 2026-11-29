package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const issuer = "https://id.example.com/auth"

// identity serves a JWKS and signs tokens with the matching keys.
type identity struct {
	server  *httptest.Server
	keys    map[string]ed25519.PrivateKey
	down    bool
	fetches int
}

func newIdentity(t *testing.T) *identity {
	id := &identity{keys: map[string]ed25519.PrivateKey{}}
	id.addKey(t, "k1")
	id.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		id.fetches++
		if id.down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		var jwks []string
		for kid, key := range id.keys {
			x := base64.RawURLEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
			jwks = append(jwks, fmt.Sprintf(`{"kid":%q,"kty":"OKP","crv":"Ed25519","x":%q}`, kid, x))
		}
		fmt.Fprintf(w, `{"keys":[%s]}`, strings.Join(jwks, ","))
	}))
	t.Cleanup(id.server.Close)
	return id
}

func (id *identity) addKey(t *testing.T, kid string) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	id.keys[kid] = key
}

func claims() jwt.MapClaims {
	return jwt.MapClaims{
		"iss": issuer,
		"sub": "usr_1",
		"aud": []string{"blndr", "topr"},
		"exp": time.Now().Add(time.Minute).Unix(),
	}
}

func (id *identity) sign(t *testing.T, kid string, c jwt.MapClaims) string {
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, c)
	token.Header["kid"] = kid
	signed, err := token.SignedString(id.keys[kid])
	require.NoError(t, err)
	return signed
}

func newVerifier(t *testing.T, id *identity) *Verifier {
	v, err := NewVerifier(Config{Issuer: issuer, JWKSURL: id.server.URL})
	require.NoError(t, err)
	return v
}

func TestVerify(t *testing.T) {
	id := newIdentity(t)
	v := newVerifier(t, id)
	with := func(name string, value any) string {
		c := claims()
		if value == nil {
			delete(c, name)
		} else {
			c[name] = value
		}
		return id.sign(t, "k1", c)
	}

	sub, err := v.Verify(context.Background(), id.sign(t, "k1", claims()))
	require.NoError(t, err)
	assert.Equal(t, "usr_1", sub)

	stranger := newIdentity(t) // same kid, different key
	hmac := jwt.NewWithClaims(jwt.SigningMethodHS256, claims())
	hmac.Header["kid"] = "k1"
	symmetric, err := hmac.SignedString([]byte(id.keys["k1"].Public().(ed25519.PublicKey)))
	require.NoError(t, err)

	expiredElsewhere := claims()
	expiredElsewhere["aud"] = []string{"blndr"}
	expiredElsewhere["exp"] = time.Now().Add(-time.Minute).Unix()

	for name, tc := range map[string]struct {
		token string
		want  error
	}{
		"empty":                {"", ErrInvalidToken},
		"garbage":              {"a.b.c", ErrInvalidToken},
		"forged":               {stranger.sign(t, "k1", claims()), ErrInvalidToken},
		"symmetric":            {symmetric, ErrInvalidToken},
		"expired":              {with("exp", time.Now().Add(-time.Minute).Unix()), ErrInvalidToken},
		"no expiry":            {with("exp", nil), ErrInvalidToken},
		"other issuer":         {with("iss", "https://evil.example.com/auth"), ErrInvalidToken},
		"no issuer":            {with("iss", nil), ErrInvalidToken},
		"no subject":           {with("sub", nil), ErrInvalidToken},
		"expired and not ours": {id.sign(t, "k1", expiredElsewhere), ErrInvalidToken},
		"other product":        {with("aud", []string{"blndr"}), ErrWrongAudience},
		"no products":          {with("aud", []string{}), ErrWrongAudience},
	} {
		sub, err := v.Verify(context.Background(), tc.token)
		assert.ErrorIs(t, err, tc.want, name)
		assert.Empty(t, sub, name)
	}
}

func TestKeyRefresh(t *testing.T) {
	id := newIdentity(t)
	v := newVerifier(t, id)
	now := time.Now()
	v.keys.now = func() time.Time { return now }
	ctx := context.Background()
	verify := func(kid string) error {
		_, err := v.Verify(ctx, id.sign(t, kid, claims()))
		return err
	}

	id.down = true
	assert.ErrorIs(t, verify("k1"), ErrKeysUnavailable)
	id.down = false
	require.NoError(t, verify("k1"), "with no keys yet, every request tries again")
	require.NoError(t, verify("k1"))
	assert.Equal(t, 2, id.fetches, "keys are cached")

	id.addKey(t, "k2")
	assert.ErrorIs(t, verify("k2"), ErrInvalidToken, "unknown kids wait out the cooldown")
	now = now.Add(keyCooldown)
	require.NoError(t, verify("k2"))
	assert.Equal(t, 3, id.fetches)

	id.down = true
	now = now.Add(keyMaxAge)
	require.NoError(t, verify("k1"), "the last good keys stay in use")
	assert.Equal(t, 4, id.fetches)

	id.down = false
	retired := id.sign(t, "k1", claims())
	delete(id.keys, "k1")
	now = now.Add(keyCooldown)
	_, err := v.Verify(ctx, retired)
	assert.ErrorIs(t, err, ErrInvalidToken, "a retired key is dropped on refresh")
}

func TestMiddleware(t *testing.T) {
	id := newIdentity(t)
	v := newVerifier(t, id)
	handler := v.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, ok := UserID(r.Context())
		assert.True(t, ok)
		fmt.Fprint(w, userID)
	}))
	other := claims()
	other["aud"] = []string{"blndr"}

	for token, want := range map[string]int{
		id.sign(t, "k1", claims()): http.StatusOK,
		"":                         http.StatusUnauthorized,
		id.sign(t, "k1", other):    http.StatusForbidden,
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set(Header, token)
		r.Header.Set("X-User-Id", "usr_someone_else") // never trusted
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		assert.Equal(t, want, w.Code)
		if want == http.StatusOK {
			assert.Equal(t, "usr_1", w.Body.String())
		}
	}

	_, err := NewVerifier(Config{JWKSURL: id.server.URL})
	assert.Error(t, err)
}
