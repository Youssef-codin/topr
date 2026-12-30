// Package httpapi is the user-facing API. Every route but the health check
// needs a user, named by the gateway. The provider webhook is not served here.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Youssef-codin/topr/internal/accounts"
	"github.com/Youssef-codin/topr/internal/auth"
	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
	"github.com/Youssef-codin/topr/internal/demo"
	"github.com/Youssef-codin/topr/internal/topups"
	"github.com/Youssef-codin/topr/internal/transfers"
	"github.com/Youssef-codin/topr/internal/utils/api"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
)

const maxBodyBytes = 16 << 10

type Deps struct {
	Accounts  *accounts.Service
	Transfers *transfers.Service
	Topups    *topups.Service
	Demo      *demo.Service
}

type server struct{ Deps }

func New(deps Deps) http.Handler {
	s := &server{deps}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	r.Get("/healthx", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// Auth runs before routing, so a caller with no user cannot probe which
	// routes exist: every path but the health check answers 403.
	private := chi.NewRouter()
	private.Use(auth.Middleware)
	private.Route("/accounts", func(r chi.Router) {
		r.Post("/", handle(s.openAccount))
		r.Get("/", handle(s.searchAccounts))
		r.Get("/me", handle(s.getAccount))
	})
	private.Route("/transfers", func(r chi.Router) {
		r.Post("/", handle(s.createTransfer))
		r.Get("/", handle(s.listTransfers))
		r.Get("/{id}", handle(s.getTransfer))
		r.Delete("/{id}", handle(s.cancelTransfer))
	})
	private.Route("/topups", func(r chi.Router) {
		r.Post("/", handle(s.createTopup))
		r.Get("/", handle(s.listTopups))
		r.Get("/{id}", handle(s.getTopup))
	})
	private.Post("/demo/reset", handle(s.resetDemo))
	r.Mount("/", private)
	return r
}

// handlerFunc returns the body of a 200 response, or an error.
type handlerFunc func(r *http.Request) (any, error)

// requestError is a malformed request; its text is safe to show.
type requestError string

func (e requestError) Error() string { return string(e) }

var errNoAccount = errors.New("open an account first")

// statuses maps the errors clients may see. Anything else is a 500 whose cause
// is only logged. Avoid 401 here: clients read it as "refresh the token".
// Every service call takes the caller's account, which is the permission check.
var statuses = []struct {
	err    error
	status int
}{
	{errNoAccount, http.StatusForbidden},
	{accounts.ErrNotFound, http.StatusNotFound},
	{accounts.ErrUsernameTaken, http.StatusConflict},
	{accounts.ErrInvalidUsername, http.StatusBadRequest},
	{transfers.ErrNotFound, http.StatusNotFound},
	{transfers.ErrRecipientNotFound, http.StatusNotFound},
	{transfers.ErrInvalidID, http.StatusBadRequest},
	{transfers.ErrInvalidAmount, http.StatusBadRequest},
	{transfers.ErrSelfTransfer, http.StatusBadRequest},
	{transfers.ErrScheduleInPast, http.StatusBadRequest},
	{transfers.ErrIDConflict, http.StatusConflict},
	{transfers.ErrNotCancellable, http.StatusConflict},
	{topups.ErrNotFound, http.StatusNotFound},
	{topups.ErrInvalidID, http.StatusBadRequest},
	{topups.ErrAmountTooLow, http.StatusBadRequest},
	{topups.ErrIDConflict, http.StatusConflict},
	{topups.ErrProvider, http.StatusBadGateway},
	{demo.ErrNotDemoAccount, http.StatusForbidden},
}

func handle(h handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := h(r)
		if err == nil {
			api.Respond(w, body, http.StatusOK)
			return
		}

		status, message := http.StatusInternalServerError, "internal error"
		if reqErr, ok := errors.AsType[requestError](err); ok {
			status, message = http.StatusBadRequest, reqErr.Error()
		}
		for _, s := range statuses {
			if errors.Is(err, s.err) {
				// The sentinel's text, not the wrapped cause.
				status, message = s.status, s.err.Error()
				break
			}
		}
		if status >= http.StatusInternalServerError {
			slog.ErrorContext(r.Context(), "request failed",
				"request_id", middleware.GetReqID(r.Context()),
				"method", r.Method, "path", r.URL.Path, "status", status, "error", err)
		}
		api.Error(w, message, status)
	}
}

// account is the caller's account, found by their id in identity.
func (s *server) account(r *http.Request) (repo.Account, error) {
	userID, ok := auth.UserID(r.Context())
	if !ok {
		return repo.Account{}, errors.New("no user in context")
	}
	account, err := s.Accounts.GetByUserID(r.Context(), userID)
	if errors.Is(err, accounts.ErrNotFound) {
		return repo.Account{}, errNoAccount
	}
	return account, err
}

func readJSON(r *http.Request, into any) error {
	d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBodyBytes))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		return requestError("invalid request body")
	}
	if _, err := d.Token(); err != io.EOF {
		return requestError("invalid request body")
	}
	return nil
}

// validText reports whether Postgres can store s.
func validText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

func pathID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, requestError("invalid id")
	}
	return id, nil
}

// limitParam returns 0, meaning the default, when there is no limit.
func limitParam(r *http.Request) (int, error) {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, requestError("invalid limit")
	}
	return n, nil
}

// idPage reads the cursor and limit of a list ordered by id.
func idPage(r *http.Request) (*uuid.UUID, int, error) {
	limit, err := limitParam(r)
	if err != nil {
		return nil, 0, err
	}
	raw := r.URL.Query().Get("cursor")
	if raw == "" {
		return nil, limit, nil
	}
	cursor, err := uuid.Parse(raw)
	if err != nil {
		return nil, 0, requestError("invalid cursor")
	}
	return &cursor, limit, nil
}
