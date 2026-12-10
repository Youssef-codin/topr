// Package auth verifies the access token the gateway forwards. The token is the
// only thing trusted about who is calling.
package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"

	"github.com/Youssef-codin/topr/internal/utils/api"
	"github.com/golang-jwt/jwt/v5"
)

const (
	// Header carries the bare JWT. Authorization is taken by the gateway's AWS
	// signature.
	Header = "X-Access-Token"
	// Audience is this product's name in identity.
	Audience = "topr"
)

var (
	ErrInvalidToken    = errors.New("invalid or expired access token")
	ErrWrongAudience   = errors.New("access token is not for topr")
	ErrKeysUnavailable = errors.New("signing keys unavailable")
)

type Config struct {
	Issuer  string // identity's public URL, including /auth
	JWKSURL string
}

type Verifier struct {
	keys   *keyCache
	parser *jwt.Parser
}

func NewVerifier(cfg Config) (*Verifier, error) {
	// An empty issuer would silently switch the issuer check off.
	if cfg.Issuer == "" || cfg.JWKSURL == "" {
		return nil, errors.New("auth: issuer and JWKS URL are required")
	}
	return &Verifier{
		keys: newKeyCache(cfg.JWKSURL),
		parser: jwt.NewParser(
			jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
			jwt.WithIssuer(cfg.Issuer),
			jwt.WithExpirationRequired(),
		),
	}, nil
}

// Verify returns the token's subject, the user's id in identity.
func (v *Verifier) Verify(ctx context.Context, token string) (string, error) {
	var claims jwt.RegisteredClaims
	_, err := v.parser.ParseWithClaims(token, &claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return v.keys.get(ctx, kid)
	})
	switch {
	case errors.Is(err, ErrKeysUnavailable):
		return "", err
	case err != nil:
		return "", fmt.Errorf("%w: %w", ErrInvalidToken, err)
	case claims.Subject == "":
		return "", fmt.Errorf("%w: no subject", ErrInvalidToken)
	// Checked last, so an expired token is reported as expired and refreshed.
	case !slices.Contains(claims.Audience, Audience):
		return "", ErrWrongAudience
	}
	return claims.Subject, nil
}

type ctxKeyUser struct{}

// UserID returns the caller verified by Middleware.
func UserID(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(ctxKeyUser{}).(string)
	return id, ok
}

// Middleware rejects requests without a valid token. 401 tells the client to get
// a new token, so a token for another product gets 403.
func (v *Verifier) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, err := v.Verify(r.Context(), r.Header.Get(Header))
		if err != nil {
			status, public := http.StatusUnauthorized, ErrInvalidToken
			switch {
			case errors.Is(err, ErrWrongAudience):
				status, public = http.StatusForbidden, ErrWrongAudience
			case errors.Is(err, ErrKeysUnavailable):
				status, public = http.StatusServiceUnavailable, ErrKeysUnavailable
			}
			slog.WarnContext(r.Context(), "request not authenticated",
				"request_id", r.Header.Get("X-Request-Id"), "error", err)
			api.Error(w, public.Error(), status)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKeyUser{}, userID)))
	})
}
