//go:build integration

package integration

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Youssef-codin/topr/internal/accounts"
	"github.com/Youssef-codin/topr/internal/db"
	"github.com/Youssef-codin/topr/internal/ledger"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ref() ledger.Ref { return ledger.Ref{Type: ledger.RefTransfer, ID: newID()} }

func TestLedger_Guards_Integration(t *testing.T) {
	reset(t)
	ctx := context.Background()
	a, b := open(t, "alice", 100), open(t, "bob", 0)

	assert.ErrorIs(t, books.Move(ctx, a, b, 1, ref()), db.ErrNoTx)

	require.NoError(t, database.WithTx(ctx, func(tx context.Context) error {
		assert.ErrorIs(t, books.Move(tx, a, b, 101, ref()), ledger.ErrInsufficientFunds)
		assert.ErrorIs(t, books.Move(tx, a, uuid.New(), 1, ref()), ledger.ErrAccountNotFound)
		assert.ErrorIs(t, books.Move(tx, a, a, 1, ref()), ledger.ErrInvalidMove)
		assert.ErrorIs(t, books.Move(tx, a, b, 0, ref()), ledger.ErrInvalidMove)
		return nil
	}))

	assert.EqualValues(t, 100, balance(t, a))
	assert.EqualValues(t, -100, balance(t, clearing(t)))
	checkBooks(t)
}

func TestLedger_RollbackAndDuplicateRef_Integration(t *testing.T) {
	reset(t)
	ctx := context.Background()
	a, b := open(t, "alice", 100), open(t, "bob", 0)
	r := ref()
	move := func(tx context.Context) error { return books.Move(tx, a, b, 10, r) }

	boom := errors.New("boom")
	err := database.WithTx(ctx, func(tx context.Context) error {
		// The inner WithTx joins this transaction, so it rolls back too.
		require.NoError(t, database.WithTx(tx, move))
		return boom
	})
	require.ErrorIs(t, err, boom)
	assert.EqualValues(t, 100, balance(t, a))

	require.NoError(t, database.WithTx(ctx, move))
	require.Error(t, database.WithTx(ctx, move), "same ref must not apply twice")
	assert.EqualValues(t, 90, balance(t, a))
	checkBooks(t)
}

func TestLedger_OpposingMoves_NoDeadlock_Integration(t *testing.T) {
	reset(t)
	ctx := context.Background()
	a, b := open(t, "alice", 1000), open(t, "bob", 1000)

	parallel(40, func(i int) {
		from, to := a, b
		if i%2 == 1 {
			from, to = b, a
		}
		assert.NoError(t, database.WithTx(ctx, func(tx context.Context) error {
			return books.Move(tx, from, to, 10, ref())
		}))
	})

	assert.EqualValues(t, 1000, balance(t, a))
	checkBooks(t)
}

func TestAccounts_Open_Integration(t *testing.T) {
	reset(t)
	ctx := context.Background()

	ids := make([]uuid.UUID, 8)
	parallel(len(ids), func(i int) {
		a, err := accts.Open(ctx, "user-1", "alice")
		assert.NoError(t, err)
		ids[i] = a.ID
	})
	for _, id := range ids {
		assert.Equal(t, ids[0], id)
	}

	again, err := accts.Open(ctx, "user-1", "renamed")
	require.NoError(t, err)
	assert.Equal(t, "alice", again.Username, "username is immutable")

	for _, bad := range []string{"", "ab", "Alice", "al ice", "alice\n", strings.Repeat("a", 31)} {
		_, err = accts.Open(ctx, "user-2", bad)
		assert.ErrorIs(t, err, accounts.ErrInvalidUsername, "%q", bad)
	}
	_, err = accts.Open(ctx, "user-2", "alice")
	assert.ErrorIs(t, err, accounts.ErrUsernameTaken)
	_, err = accts.Open(ctx, "user-2", "stripe_clearing")
	assert.ErrorIs(t, err, accounts.ErrUsernameTaken)
}

func TestAccounts_Search_Integration(t *testing.T) {
	reset(t)
	ctx := context.Background()
	for _, name := range []string{"sam_a", "sam_b", "samxc", "tom"} {
		open(t, name, 0)
	}

	first, err := accts.Search(ctx, "sam", "", 2)
	require.NoError(t, err)
	require.Len(t, first.Items, 2)
	require.NotNil(t, first.NextCursor)

	second, err := accts.Search(ctx, "sam", *first.NextCursor, 2)
	require.NoError(t, err)
	require.Len(t, second.Items, 1)
	assert.Equal(t, "samxc", second.Items[0].Username)
	assert.Nil(t, second.NextCursor)

	literal, err := accts.Search(ctx, "sam_", "", 0)
	require.NoError(t, err)
	assert.Len(t, literal.Items, 2, "_ is not a wildcard")

	system, err := accts.Search(ctx, "stripe", "", 0)
	require.NoError(t, err)
	assert.Empty(t, system.Items)
}

func TestLedger_ClearingAccounts_Integration(t *testing.T) {
	reset(t)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `
		INSERT INTO accounts (id, provider, username)
		VALUES (gen_random_uuid(), 'paymob', 'paymob_clearing')`)
	require.NoError(t, err)

	paymob, err := books.ClearingAccount(ctx, "paymob")
	require.NoError(t, err)
	assert.NotEqual(t, clearing(t), paymob)
	_, err = books.ClearingAccount(ctx, "nope")
	assert.ErrorIs(t, err, ledger.ErrAccountNotFound)

	a := open(t, "alice", 50)
	require.NoError(t, database.WithTx(ctx, func(tx context.Context) error {
		return books.Move(tx, paymob, a, 70, ledger.Ref{Type: ledger.RefTopup, ID: newID()})
	}))
	assert.EqualValues(t, 120, balance(t, a))
	assert.EqualValues(t, -50, balance(t, clearing(t)))
	assert.EqualValues(t, -70, balance(t, paymob))

	isClearing, err := books.IsClearingAccount(ctx, paymob)
	require.NoError(t, err)
	assert.True(t, isClearing)
	isClearing, err = books.IsClearingAccount(ctx, a)
	require.NoError(t, err)
	assert.False(t, isClearing)

	// An account is a user's or a provider's, never both or neither.
	_, err = pool.Exec(ctx, `
		INSERT INTO accounts (id, user_id, provider, username)
		VALUES (gen_random_uuid(), 'user-x', 'other', 'x')`)
	assert.Error(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO accounts (id, username) VALUES (gen_random_uuid(), 'y')`)
	assert.Error(t, err)
	checkBooks(t)
}
