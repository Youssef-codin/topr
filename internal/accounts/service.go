// Package accounts opens wallet accounts and looks them up.
package accounts

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/Youssef-codin/topr/internal/db"
	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
	"github.com/Youssef-codin/topr/internal/page"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

var (
	ErrNotFound        = errors.New("account not found")
	ErrUsernameTaken   = errors.New("username taken")
	ErrInvalidInput    = errors.New("user id is required")
	ErrInvalidUsername = errors.New("username must be 3-30 of a-z, 0-9 and _")
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9_]{3,30}$`)

type Match struct {
	ID       uuid.UUID `json:"id"`
	Username string    `json:"username"`
}

type Service struct {
	db *db.DB
}

func NewService(database *db.DB) *Service {
	return &Service{db: database}
}

// Open creates the user's account, or returns the existing one unchanged. The
// user picks the username on first open and it never changes.
func (s *Service) Open(ctx context.Context, userID, username string) (repo.Account, error) {
	if userID == "" {
		return repo.Account{}, ErrInvalidInput
	}
	if !usernamePattern.MatchString(username) {
		return repo.Account{}, ErrInvalidUsername
	}
	id, err := uuid.NewV7()
	if err != nil {
		return repo.Account{}, err
	}

	err = s.db.GetDBTX(ctx).InsertAccount(ctx, repo.InsertAccountParams{
		ID:       id,
		UserID:   pgtype.Text{String: userID, Valid: true},
		Username: username,
	})
	if err != nil {
		// Two concurrent opens by one user can trip the username constraint
		// before the user_id one, so check for our own row before blaming the name.
		pgErr, ok := errors.AsType[*pgconn.PgError](err)
		if !ok || pgErr.ConstraintName != "accounts_username_key" {
			return repo.Account{}, err
		}
		account, err := s.GetByUserID(ctx, userID)
		if errors.Is(err, ErrNotFound) {
			return repo.Account{}, ErrUsernameTaken
		}
		return account, err
	}
	return s.GetByUserID(ctx, userID)
}

func (s *Service) GetByUserID(ctx context.Context, userID string) (repo.Account, error) {
	account, err := s.db.GetDBTX(ctx).GetAccountByUserID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return repo.Account{}, ErrNotFound
	}
	return account, err
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Search lists accounts whose username starts with prefix, ordered by username.
// cursor is the next_cursor of the previous page, or "" for the first.
func (s *Service) Search(ctx context.Context, prefix, cursor string, limit int) (page.Page[Match], error) {
	limit = page.Limit(limit)
	rows, err := s.db.GetDBTX(ctx).SearchAccounts(ctx, repo.SearchAccountsParams{
		Pattern: likeEscaper.Replace(prefix) + "%",
		After:   cursor,
		MaxRows: int32(limit + 1),
	})
	if err != nil {
		return page.Page[Match]{}, err
	}

	matches := make([]Match, len(rows))
	for i, r := range rows {
		matches[i] = Match{ID: r.ID, Username: r.Username}
	}
	return page.New(matches, limit, func(m Match) string { return m.Username }), nil
}

// Usernames returns the usernames of the given accounts, by account id.
func (s *Service) Usernames(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := s.db.GetDBTX(ctx).GetUsernames(ctx, ids)
	if err != nil {
		return nil, err
	}
	usernames := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		usernames[row.ID] = row.Username
	}
	return usernames, nil
}
