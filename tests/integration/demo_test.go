//go:build integration

package integration

import (
	"context"
	"testing"

	"github.com/Youssef-codin/topr/internal/demo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const demoUser = "user-" + demo.Username

func TestDemo_Reset_Integration(t *testing.T) {
	for name, start := range map[string]int64{
		"spent":     500,
		"empty":     0,
		"topped up": demo.StartBalance + 7000,
		"unchanged": demo.StartBalance,
	} {
		t.Run(name, func(t *testing.T) {
			reset(t)
			c := newClient(t)
			rich := open(t, demo.Username, start)

			got := c.expect(200, demoUser, "POST", "/demo/reset", nil)

			assert.EqualValues(t, demo.StartBalance, got["balance"])
			assert.EqualValues(t, demo.StartBalance, balance(t, rich))
			checkBooks(t)
		})
	}
}

func TestDemo_ResetIsOnlyForTheDemoAccount_Integration(t *testing.T) {
	reset(t)
	c := newClient(t)
	alice := open(t, "alice", 100)

	c.expect(403, "user-alice", "POST", "/demo/reset", nil)
	c.expect(403, "nobody", "POST", "/demo/reset", nil)
	assert.EqualValues(t, 100, balance(t, alice))
}

func TestDemo_ResetDuringTransfers_Integration(t *testing.T) {
	reset(t)
	ctx := context.Background()
	c := newClient(t)
	rich := open(t, demo.Username, 100_000)
	bob := open(t, "bob", 100_000)

	parallel(40, func(i int) {
		switch i % 3 {
		case 0:
			c.expect(200, demoUser, "POST", "/demo/reset", nil)
		case 1:
			c.expect(200, demoUser, "POST", "/transfers", body{"id": newID(), "to": bob, "amount": 10})
		default:
			c.expect(200, "user-bob", "POST", "/transfers", body{"id": newID(), "to": rich, "amount": 10})
		}
	})
	checkBooks(t)

	account, err := accts.GetByUserID(ctx, demoUser)
	require.NoError(t, err)
	_, err = demos.Reset(ctx, account)
	require.NoError(t, err)
	assert.EqualValues(t, demo.StartBalance, balance(t, rich))
	checkBooks(t)
}
