// Package auth reads who is calling from the header the gateway sets.
//
// It verifies nothing, so the header is only as trustworthy as the path to us:
// on Lambda the API's function URL must be AWS_IAM with invoke granted only to
// the gateway, and the local server listens on loopback only.
//
// It says who the caller is, not what they may do.
package auth

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/Youssef-codin/topr/internal/utils/api"
	"github.com/go-chi/chi/v5/middleware"
)

// Header carries the user's id in identity, an opaque case-sensitive string.
const Header = "X-User-Id"

type ctxKeyUser struct{}

// UserID returns the caller found by Middleware.
func UserID(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(ctxKeyUser{}).(string)
	return id, ok
}

// Middleware rejects requests that name no user. It answers 403, not 401, which
// clients read as "get a new token and retry".
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID := r.Header.Get(Header)
		if userID == "" {
			slog.WarnContext(r.Context(), "request names no user", "request_id", middleware.GetReqID(r.Context()))
			api.Error(w, "no user", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKeyUser{}, userID)))
	})
}
