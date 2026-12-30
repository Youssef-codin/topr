//go:build integration

package integration

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Youssef-codin/topr/internal/accounts"
	"github.com/Youssef-codin/topr/internal/db"
	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
	"github.com/Youssef-codin/topr/internal/demo"
	"github.com/Youssef-codin/topr/internal/ledger"
	"github.com/Youssef-codin/topr/internal/transfers"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

var (
	pool     *pgxpool.Pool
	database *db.DB
	books    *ledger.Ledger
	accts    *accounts.Service
	xfers    *transfers.Service
	demos    *demo.Service
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx := context.Background()

	container, err := postgres.Run(ctx, "postgres:17-alpine", postgres.BasicWaitStrategies())
	if err != nil {
		log.Printf("start postgres: %v", err)
		return 1
	}
	defer container.Terminate(ctx)

	url, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		log.Printf("connection string: %v", err)
		return 1
	}
	pool, err = pgxpool.New(ctx, url)
	if err != nil {
		log.Printf("pool: %v", err)
		return 1
	}
	defer pool.Close()

	if err := migrate(ctx); err != nil {
		log.Printf("migrate: %v", err)
		return 1
	}

	database = db.New(pool)
	books = ledger.New(database)
	accts = accounts.NewService(database)
	xfers = transfers.NewService(database, books)
	demos = demo.NewService(database, books)

	return m.Run()
}

// migrate runs the up half of every migration, in order.
func migrate(ctx context.Context) error {
	paths, err := filepath.Glob("../../internal/db/postgresql/migrations/*.sql")
	if err != nil {
		return err
	}
	for _, path := range paths {
		migration, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		up, _, _ := strings.Cut(string(migration), "-- +goose Down")
		if _, err := pool.Exec(ctx, up); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return nil
}

// reset empties everything but the clearing accounts the schema seeds.
func reset(t *testing.T) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `
		TRUNCATE topups, transfers, ledger_entries;
		DELETE FROM accounts WHERE provider IS NULL OR provider NOT IN ('stripe', 'demo');
		UPDATE accounts SET balance = 0`)
	require.NoError(t, err)
}

// open creates an account funded from the clearing account, as a top-up would.
func open(t *testing.T, username string, balance int64) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	a, err := accts.Open(ctx, "user-"+username, username)
	require.NoError(t, err)
	if balance > 0 {
		require.NoError(t, database.WithTx(ctx, func(txCtx context.Context) error {
			return books.Move(txCtx, clearing(t), a.ID, balance,
				ledger.Ref{Type: ledger.RefTopup, ID: newID()})
		}))
	}
	return a.ID
}

// clearing is the stripe clearing account seeded by the schema.
func clearing(t *testing.T) uuid.UUID {
	t.Helper()
	id, err := books.ClearingAccount(context.Background(), "stripe")
	require.NoError(t, err)
	return id
}

func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }

func balance(t *testing.T, id uuid.UUID) (b int64) {
	t.Helper()
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT balance FROM accounts WHERE id = $1`, id).Scan(&b))
	return b
}

func status(t *testing.T, id uuid.UUID) (s repo.TransferStatus) {
	t.Helper()
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT status FROM transfers WHERE id = $1`, id).Scan(&s))
	return s
}

// checkBooks asserts that balances sum to zero and match the ledger entries.
func checkBooks(t *testing.T) {
	t.Helper()
	var total, drifted int64
	require.NoError(t, pool.QueryRow(context.Background(), `
		SELECT COALESCE(SUM(balance), 0),
		       COUNT(*) FILTER (WHERE balance <> COALESCE(
		           (SELECT SUM(amount) FROM ledger_entries e WHERE e.account_id = a.id), 0))
		FROM accounts a`).Scan(&total, &drifted))
	require.Zero(t, total, "balances must sum to zero")
	require.Zero(t, drifted, "balances must match ledger entries")
}

func parallel(n int, fn func(i int)) {
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { fn(i) })
	}
	wg.Wait()
}
