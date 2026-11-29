//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
	"github.com/Youssef-codin/topr/internal/ledger"
	"github.com/Youssef-codin/topr/internal/transfers"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func params(from, to uuid.UUID, amount int64) transfers.CreateParams {
	return transfers.CreateParams{ID: newID(), From: from, To: to, Amount: amount}
}

func schedule(t *testing.T, from, to uuid.UUID, amount int64) uuid.UUID {
	t.Helper()
	p := params(from, to, amount)
	at := time.Now().Add(time.Hour)
	p.ScheduledAt = &at
	tr, err := xfers.Create(context.Background(), p)
	require.NoError(t, err)
	require.Equal(t, repo.TransferStatusPending, tr.Status)
	return tr.ID
}

func makeDue(t *testing.T) {
	t.Helper()
	_, err := pool.Exec(context.Background(),
		`UPDATE transfers SET scheduled_at = NOW() - INTERVAL '1 minute' WHERE scheduled_at IS NOT NULL`)
	require.NoError(t, err)
}

func TestTransfer_ConcurrentReplay_MovesOnce_Integration(t *testing.T) {
	reset(t)
	a, b := open(t, "alice", 10000), open(t, "bob", 0)
	p := params(a, b, 3000)

	parallel(8, func(int) {
		tr, err := xfers.Create(context.Background(), p)
		assert.NoError(t, err)
		assert.Equal(t, repo.TransferStatusCompleted, tr.Status)
	})

	assert.EqualValues(t, 7000, balance(t, a))
	assert.EqualValues(t, 3000, balance(t, b))
	checkBooks(t)
}

func TestTransfer_ConcurrentOverspend_Integration(t *testing.T) {
	reset(t)
	a, b := open(t, "alice", 5000), open(t, "bob", 0)

	results := make([]repo.TransferStatus, 8)
	parallel(len(results), func(i int) {
		tr, err := xfers.Create(context.Background(), params(a, b, 5000))
		assert.NoError(t, err)
		results[i] = tr.Status
	})

	completed := 0
	for _, s := range results {
		if s == repo.TransferStatusCompleted {
			completed++
		} else {
			assert.Equal(t, repo.TransferStatusFailed, s)
		}
	}
	assert.Equal(t, 1, completed)
	assert.Zero(t, balance(t, a))
	checkBooks(t)
}

func TestTransfer_Rejections_Integration(t *testing.T) {
	reset(t)
	ctx := context.Background()
	a, b := open(t, "alice", 100), open(t, "bob", 100)

	reject := func(p transfers.CreateParams, want error) {
		t.Helper()
		_, err := xfers.Create(ctx, p)
		assert.ErrorIs(t, err, want)
	}

	reject(params(a, a, 1), transfers.ErrSelfTransfer)
	reject(params(a, b, 0), transfers.ErrInvalidAmount)
	reject(params(a, uuid.New(), 1), transfers.ErrRecipientNotFound)
	reject(params(a, ledger.ClearingAccountID, 1), transfers.ErrRecipientNotFound)

	p := params(a, b, 1)
	p.ID = uuid.New() // v4
	reject(p, transfers.ErrInvalidID)

	p = params(a, b, 1)
	past := time.Now().Add(-time.Minute)
	p.ScheduledAt = &past
	reject(p, transfers.ErrScheduleInPast)
	_, err := xfers.Get(ctx, p.ID, a)
	assert.ErrorIs(t, err, transfers.ErrNotFound, "rejected transfer must not be stored")

	mine := params(a, b, 1)
	_, err = xfers.Create(ctx, mine)
	require.NoError(t, err)
	theirs := params(b, a, 1)
	theirs.ID = mine.ID
	reject(theirs, transfers.ErrIDConflict)
	checkBooks(t)
}

func TestScheduled_ConcurrentTicks_ExecuteOnce_Integration(t *testing.T) {
	reset(t)
	ctx := context.Background()
	a, b := open(t, "alice", 5000), open(t, "bob", 0)
	paid := schedule(t, a, b, 2000)
	other := schedule(t, a, b, 2000)
	broke := schedule(t, a, b, 2000)

	n, err := xfers.RunDue(ctx)
	require.NoError(t, err)
	require.Zero(t, n, "nothing is due yet")
	makeDue(t)

	counts := make([]int, 4)
	parallel(len(counts), func(i int) {
		n, err := xfers.RunDue(ctx)
		assert.NoError(t, err)
		counts[i] = n
	})

	assert.Equal(t, 3, counts[0]+counts[1]+counts[2]+counts[3])
	assert.EqualValues(t, 1000, balance(t, a))
	assert.EqualValues(t, 4000, balance(t, b))
	failed := 0
	for _, id := range []uuid.UUID{paid, other, broke} {
		if status(t, id) == repo.TransferStatusFailed {
			failed++
		}
	}
	assert.Equal(t, 1, failed)
	checkBooks(t)
}

func TestScheduled_CancelRacesRunDue_Integration(t *testing.T) {
	reset(t)
	ctx := context.Background()
	a, b := open(t, "alice", 1000), open(t, "bob", 0)

	for range 20 {
		before := balance(t, a)
		id := schedule(t, a, b, 10)
		makeDue(t)

		var cancelErr error
		parallel(2, func(i int) {
			if i == 0 {
				_, cancelErr = xfers.Cancel(ctx, id, a)
			} else {
				_, err := xfers.RunDue(ctx)
				assert.NoError(t, err)
			}
		})
		// A tick that skipped the row while Cancel held it finds nothing left.
		_, err := xfers.RunDue(ctx)
		require.NoError(t, err)

		if cancelErr == nil {
			assert.Equal(t, repo.TransferStatusCancelled, status(t, id))
			assert.Equal(t, before, balance(t, a))
		} else {
			assert.ErrorIs(t, cancelErr, transfers.ErrNotCancellable)
			assert.Equal(t, repo.TransferStatusCompleted, status(t, id))
			assert.Equal(t, before-10, balance(t, a))
		}
	}
	checkBooks(t)
}

func TestTransfer_VisibilityAndPaging_Integration(t *testing.T) {
	reset(t)
	ctx := context.Background()
	a, b, c := open(t, "alice", 100), open(t, "bob", 100), open(t, "carol", 100)

	var ids []uuid.UUID
	for _, p := range []transfers.CreateParams{params(a, b, 1), params(b, a, 1), params(a, c, 1)} {
		_, err := xfers.Create(ctx, p)
		require.NoError(t, err)
		ids = append(ids, p.ID)
	}
	_, err := xfers.Create(ctx, params(b, c, 1)) // not alice's
	require.NoError(t, err)

	first, err := xfers.List(ctx, a, nil, 2)
	require.NoError(t, err)
	require.Len(t, first.Items, 2)
	require.NotNil(t, first.NextCursor)
	cursor := uuid.MustParse(*first.NextCursor)
	second, err := xfers.List(ctx, a, &cursor, 2)
	require.NoError(t, err)
	require.Len(t, second.Items, 1)
	assert.Nil(t, second.NextCursor)
	assert.Equal(t, []uuid.UUID{ids[2], ids[1], ids[0]},
		[]uuid.UUID{first.Items[0].ID, first.Items[1].ID, second.Items[0].ID})

	_, err = xfers.Get(ctx, ids[0], c)
	assert.ErrorIs(t, err, transfers.ErrNotFound)
	_, err = xfers.Cancel(ctx, ids[0], c)
	assert.ErrorIs(t, err, transfers.ErrNotFound)
	_, err = xfers.Cancel(ctx, ids[0], a)
	assert.ErrorIs(t, err, transfers.ErrNotCancellable)

	scheduled := schedule(t, a, b, 1)
	_, err = xfers.Cancel(ctx, scheduled, b)
	assert.ErrorIs(t, err, transfers.ErrNotFound, "only the sender may cancel")
}

func TestTransfer_RunDue_SkipsFailingTransfer_Integration(t *testing.T) {
	reset(t)
	a, b := open(t, "alice", 10000), open(t, "bob", 0)
	ctx := context.Background()
	stuck, next := schedule(t, a, b, 1000), schedule(t, a, b, 2000)
	makeDue(t)
	// Put the failing one first in line.
	_, err := pool.Exec(ctx,
		`UPDATE transfers SET scheduled_at = scheduled_at - INTERVAL '1 hour' WHERE id = $1`, stuck)
	require.NoError(t, err)
	// A ledger entry already holding this ref makes its move fail.
	_, err = pool.Exec(ctx, `INSERT INTO ledger_entries (account_id, amount, ref_type, ref_id)
		VALUES ($1, 1, 'transfer', $2)`, a, stuck)
	require.NoError(t, err)

	for _, want := range []int{1, 0} { // retried on the next run
		n, err := xfers.RunDue(ctx)
		assert.ErrorContains(t, err, stuck.String())
		assert.Equal(t, want, n)
	}
	assert.Equal(t, repo.TransferStatusPending, status(t, stuck))
	assert.Equal(t, repo.TransferStatusCompleted, status(t, next))
	assert.EqualValues(t, 2000, balance(t, b))

	_, err = pool.Exec(ctx, `DELETE FROM ledger_entries WHERE ref_id = $1`, stuck)
	require.NoError(t, err)
	n, err := xfers.RunDue(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, repo.TransferStatusCompleted, status(t, stuck))
	checkBooks(t)
}
