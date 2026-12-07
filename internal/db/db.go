package db

import (
	"context"
	"errors"
	"fmt"

	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ctxKeyTx struct{}

// ErrNoTx is returned by code that must run inside a caller's transaction.
var ErrNoTx = errors.New("no transaction in context")

type DB struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *DB {
	return &DB{pool: pool}
}

// WithTx runs fn in a transaction carried by txCtx, committing if fn returns nil
// and rolling back otherwise. If ctx already carries a transaction, fn joins it
// and the outermost WithTx decides the outcome.
func (db *DB) WithTx(ctx context.Context, fn func(txCtx context.Context) error) error {
	if InTx(ctx) {
		return fn(ctx)
	}

	tx, err := db.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	// No-op once committed. WithoutCancel so a cancelled request still rolls back.
	defer tx.Rollback(context.WithoutCancel(ctx))

	if err := fn(context.WithValue(ctx, ctxKeyTx{}, tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// InTx reports whether ctx carries a transaction.
func InTx(ctx context.Context) bool {
	_, ok := ctx.Value(ctxKeyTx{}).(pgx.Tx)
	return ok
}

// GetDBTX returns queries bound to the transaction in ctx, or to the pool.
func (db *DB) GetDBTX(ctx context.Context) *repo.Queries {
	if tx, ok := ctx.Value(ctxKeyTx{}).(pgx.Tx); ok {
		return repo.New(tx)
	}
	return repo.New(db.pool)
}
