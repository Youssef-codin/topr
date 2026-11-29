//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
	"github.com/Youssef-codin/topr/internal/payment"
	"github.com/Youssef-codin/topr/internal/payment/stripe"
	"github.com/Youssef-codin/topr/internal/topups"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v84/webhook"
)

// fakeProvider behaves like Stripe's idempotency: one intent per top-up. Its
// webhook payloads are "<type> <intent id>", unsigned.
type fakeProvider struct {
	mu      sync.Mutex
	intents map[uuid.UUID]int64 // amount each intent was created with
	creates int
	down    bool
}

func (f *fakeProvider) Name() string { return "stripe" }

func intentID(topup uuid.UUID) string { return "pi_" + topup.String() }

func (f *fakeProvider) CreateIntent(_ context.Context, req payment.IntentRequest) (payment.Intent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return payment.Intent{}, errors.New("provider down")
	}
	f.creates++
	f.intents[req.TopupID] = req.Amount
	id := intentID(req.TopupID)
	return payment.Intent{ID: id, ClientSecret: id + "_secret"}, nil
}

func (f *fakeProvider) GetIntent(_ context.Context, id string) (payment.Intent, error) {
	return payment.Intent{ID: id, ClientSecret: id + "_secret"}, nil
}

func (f *fakeProvider) ParseEvent(payload []byte, _ http.Header) (payment.Event, error) {
	eventType, id, _ := strings.Cut(string(payload), " ")
	return payment.Event{Type: payment.EventType(eventType), IntentID: id}, nil
}

func newTopups() (*topups.Service, *fakeProvider) {
	f := &fakeProvider{intents: map[uuid.UUID]int64{}}
	return topups.NewService(database, books, f), f
}

func deliver(s *topups.Service, eventType payment.EventType, topup uuid.UUID) error {
	return s.HandleEvent(context.Background(), []byte(string(eventType)+" "+intentID(topup)), nil)
}

func topupStatus(t *testing.T, id uuid.UUID) (s repo.TopupStatus) {
	t.Helper()
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT status FROM topups WHERE id = $1`, id).Scan(&s))
	return s
}

func create(t *testing.T, s *topups.Service, account uuid.UUID, amount int64) uuid.UUID {
	t.Helper()
	c, err := s.Create(context.Background(), topups.CreateParams{ID: newID(), Account: account, Amount: amount})
	require.NoError(t, err)
	return c.Topup.ID
}

func TestTopup_Create_ReplayReusesRowAndIntent_Integration(t *testing.T) {
	reset(t)
	a := open(t, "alice", 0)
	s, f := newTopups()
	p := topups.CreateParams{ID: newID(), Account: a, Amount: 5000}

	parallel(8, func(int) {
		c, err := s.Create(context.Background(), p)
		assert.NoError(t, err)
		assert.Equal(t, intentID(p.ID)+"_secret", c.ClientSecret)
	})

	before := f.creates
	p.Amount = 9000 // a replay returns what was stored
	c, err := s.Create(context.Background(), p)
	require.NoError(t, err)
	assert.EqualValues(t, 5000, c.Topup.Amount)
	assert.Equal(t, intentID(p.ID), c.Topup.ProviderIntentID.String)
	assert.Equal(t, repo.TopupStatusPending, c.Topup.Status)
	assert.Equal(t, before, f.creates, "a saved intent is fetched, not created again")
	assert.Zero(t, balance(t, a), "creating a top-up moves nothing")

	require.NoError(t, deliver(s, payment.EventSucceeded, p.ID))
	c, err = s.Create(context.Background(), p)
	require.NoError(t, err)
	assert.Equal(t, repo.TopupStatusSucceeded, c.Topup.Status)
	assert.Empty(t, c.ClientSecret)
}

func TestTopup_Create_RetryAfterProviderFailure_Integration(t *testing.T) {
	reset(t)
	a := open(t, "alice", 0)
	s, f := newTopups()
	p := topups.CreateParams{ID: newID(), Account: a, Amount: 5000}

	f.down = true
	_, err := s.Create(context.Background(), p)
	require.ErrorIs(t, err, topups.ErrProvider)
	assert.Equal(t, repo.TopupStatusPending, topupStatus(t, p.ID))

	f.down = false
	p.Amount = 9000
	c, err := s.Create(context.Background(), p)
	require.NoError(t, err)
	assert.NotEmpty(t, c.ClientSecret)
	assert.EqualValues(t, 5000, f.intents[p.ID], "the intent uses the stored amount")
}

func TestTopup_Create_Rejections_Integration(t *testing.T) {
	reset(t)
	a, b := open(t, "alice", 0), open(t, "bob", 0)
	s, _ := newTopups()
	ctx := context.Background()
	taken := create(t, s, a, topups.MinAmount)

	for want, p := range map[error]topups.CreateParams{
		topups.ErrInvalidID:    {ID: uuid.New(), Account: a, Amount: 5000},
		topups.ErrAmountTooLow: {ID: newID(), Account: a, Amount: topups.MinAmount - 1},
		topups.ErrIDConflict:   {ID: taken, Account: b, Amount: 5000},
	} {
		c, err := s.Create(ctx, p)
		assert.ErrorIs(t, err, want)
		assert.Empty(t, c.ClientSecret)
	}

	require.NoError(t, database.WithTx(ctx, func(txCtx context.Context) error {
		_, err := s.Create(txCtx, topups.CreateParams{ID: newID(), Account: a, Amount: 5000})
		assert.Error(t, err)
		return nil
	}))
}

func TestTopup_ConcurrentSuccess_CreditsOnce_Integration(t *testing.T) {
	reset(t)
	a := open(t, "alice", 0)
	s, _ := newTopups()
	id := create(t, s, a, 5000)

	parallel(8, func(int) {
		assert.NoError(t, deliver(s, payment.EventSucceeded, id))
	})

	assert.EqualValues(t, 5000, balance(t, a))
	assert.Equal(t, repo.TopupStatusSucceeded, topupStatus(t, id))
	checkBooks(t)
}

func TestTopup_FailedCredit_StaysUnpaid_Integration(t *testing.T) {
	reset(t)
	a := open(t, "alice", 0)
	s, _ := newTopups()
	id := create(t, s, a, 5000)
	ctx := context.Background()

	// A ledger entry already holding this ref makes the move fail.
	_, err := pool.Exec(ctx, `INSERT INTO ledger_entries (account_id, amount, ref_type, ref_id)
		VALUES ($1, 1, 'topup', $2)`, a, id)
	require.NoError(t, err)
	require.Error(t, deliver(s, payment.EventSucceeded, id))
	assert.Equal(t, repo.TopupStatusPending, topupStatus(t, id))
	assert.Zero(t, balance(t, a))

	// So a redelivery can still credit it.
	_, err = pool.Exec(ctx, `DELETE FROM ledger_entries WHERE ref_id = $1`, id)
	require.NoError(t, err)
	require.NoError(t, deliver(s, payment.EventSucceeded, id))
	assert.EqualValues(t, 5000, balance(t, a))
	checkBooks(t)
}

func TestTopup_Lifecycle_Integration(t *testing.T) {
	const (
		processing = payment.EventProcessing
		succeeded  = payment.EventSucceeded
		canceled   = payment.EventCanceled
		ignored    = payment.EventIgnored
	)
	for _, tc := range []struct {
		events  []payment.EventType
		status  repo.TopupStatus
		balance int64
	}{
		{[]payment.EventType{ignored}, repo.TopupStatusPending, 0},
		{[]payment.EventType{processing}, repo.TopupStatusProcessing, 0},
		{[]payment.EventType{processing, succeeded}, repo.TopupStatusSucceeded, 5000},
		{[]payment.EventType{succeeded, processing, canceled}, repo.TopupStatusSucceeded, 5000},
		{[]payment.EventType{canceled, processing}, repo.TopupStatusCanceled, 0},
		{[]payment.EventType{processing, canceled, succeeded}, repo.TopupStatusCanceled, 0},
	} {
		t.Run(fmt.Sprint(tc.events), func(t *testing.T) {
			reset(t)
			a := open(t, "alice", 0)
			s, _ := newTopups()
			id := create(t, s, a, 5000)

			for _, e := range tc.events {
				require.NoError(t, deliver(s, e, id))
			}

			assert.Equal(t, tc.status, topupStatus(t, id))
			assert.Equal(t, tc.balance, balance(t, a))
			checkBooks(t)
		})
	}
}

func TestTopup_GetAndList_Integration(t *testing.T) {
	reset(t)
	a, b := open(t, "alice", 0), open(t, "bob", 0)
	s, _ := newTopups()
	ctx := context.Background()
	first, second := create(t, s, a, 1000), create(t, s, a, 2000)
	create(t, s, b, 3000)

	_, err := s.Get(ctx, first, b)
	assert.ErrorIs(t, err, topups.ErrNotFound)
	_, err = s.Get(ctx, newID(), a)
	assert.ErrorIs(t, err, topups.ErrNotFound)

	p, err := s.List(ctx, a, nil, 1)
	require.NoError(t, err)
	require.Len(t, p.Items, 1)
	assert.Equal(t, second, p.Items[0].ID)
	require.NotNil(t, p.NextCursor)

	cursor := uuid.MustParse(*p.NextCursor)
	p, err = s.List(ctx, a, &cursor, 1)
	require.NoError(t, err)
	require.Len(t, p.Items, 1)
	assert.Equal(t, first, p.Items[0].ID)
	assert.Nil(t, p.NextCursor)
}

func TestTopup_Webhook_SignedStripeEvent_Integration(t *testing.T) {
	reset(t)
	a := open(t, "alice", 0)
	fake, _ := newTopups()
	id := create(t, fake, a, 5000)
	const secret = "whsec_test"
	handler := topups.WebhookHandler(topups.NewService(database, books,
		stripe.New(stripe.Config{WebhookSecret: secret})))

	// The amount in the event is ignored in favour of our row.
	body := fmt.Sprintf(`{"object":"event","type":"payment_intent.succeeded","data":{"object":{"id":%q,"amount":999999}}}`, intentID(id))
	post := func(key, body string) int {
		signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: []byte(body), Secret: key})
		r := httptest.NewRequest(http.MethodPost, "/webhook/stripe", strings.NewReader(body))
		r.Header.Set("Stripe-Signature", signed.Header)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}

	assert.Equal(t, http.StatusBadRequest, post("whsec_forged", body))
	assert.Equal(t, http.StatusBadRequest, post(secret, strings.Repeat("x", 70_000)))
	assert.Zero(t, balance(t, a))

	assert.Equal(t, http.StatusOK, post(secret, body))
	assert.Equal(t, http.StatusOK, post(secret, body))
	assert.EqualValues(t, 5000, balance(t, a))
	assert.Equal(t, http.StatusOK, post(secret, strings.ReplaceAll(body, intentID(id), "pi_unknown")))
	checkBooks(t)
}
