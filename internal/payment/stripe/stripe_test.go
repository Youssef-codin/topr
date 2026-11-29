package stripe

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Youssef-codin/topr/internal/payment"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v84/webhook"
)

const secret = "whsec_test"

func TestIntentRequests(t *testing.T) {
	var got []*http.Request
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.NoError(t, r.ParseForm())
		got = append(got, r)
		fmt.Fprint(w, `{"id":"pi_1","client_secret":"pi_1_secret"}`)
	}))
	defer api.Close()
	p := New(Config{SecretKey: "sk_test", APIURL: api.URL})
	id := uuid.Must(uuid.NewV7())
	want := payment.Intent{ID: "pi_1", ClientSecret: "pi_1_secret"}

	created, err := p.CreateIntent(context.Background(), payment.IntentRequest{TopupID: id, Amount: 2500})
	require.NoError(t, err)
	assert.Equal(t, want, created)
	fetched, err := p.GetIntent(context.Background(), "pi_1")
	require.NoError(t, err)
	assert.Equal(t, want, fetched)

	require.Len(t, got, 2)
	assert.Equal(t, "/v1/payment_intents", got[0].URL.Path)
	assert.Equal(t, id.String(), got[0].Header.Get("Idempotency-Key"))
	assert.Equal(t, "2500", got[0].PostForm.Get("amount"))
	assert.Equal(t, "egp", got[0].PostForm.Get("currency"))
	assert.Equal(t, id.String(), got[0].PostForm.Get("metadata[topup_id]"))
	assert.Equal(t, "/v1/payment_intents/pi_1", got[1].URL.Path)
}

func sign(payload, key string, at time.Time) http.Header {
	signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{
		Payload: []byte(payload), Secret: key, Timestamp: at,
	})
	return http.Header{"Stripe-Signature": {signed.Header}}
}

func TestParseEvent(t *testing.T) {
	p := New(Config{WebhookSecret: secret})
	// An old API version on purpose: it must still be accepted.
	body := func(eventType string) string {
		return fmt.Sprintf(`{"object":"event","type":%q,"api_version":"2023-10-16","data":{"object":{"id":"pi_1"}}}`, eventType)
	}

	for eventType, want := range map[string]payment.Event{
		"payment_intent.processing":     {Type: payment.EventProcessing, IntentID: "pi_1"},
		"payment_intent.succeeded":      {Type: payment.EventSucceeded, IntentID: "pi_1"},
		"payment_intent.canceled":       {Type: payment.EventCanceled, IntentID: "pi_1"},
		"payment_intent.payment_failed": {Type: payment.EventIgnored},
		"charge.refunded":               {Type: payment.EventIgnored},
	} {
		got, err := p.ParseEvent([]byte(body(eventType)), sign(body(eventType), secret, time.Now()))
		require.NoError(t, err, eventType)
		assert.Equal(t, want, got, eventType)
	}

	ok := body("payment_intent.succeeded")
	for name, tc := range map[string]struct {
		payload string
		header  http.Header
	}{
		"unsigned":     {ok, http.Header{}},
		"wrong secret": {ok, sign(ok, "whsec_other", time.Now())},
		"stale":        {ok, sign(ok, secret, time.Now().Add(-time.Hour))},
		"tampered":     {ok + " ", sign(ok, secret, time.Now())},
		"no intent": {
			`{"object":"event","type":"payment_intent.succeeded"}`,
			sign(`{"object":"event","type":"payment_intent.succeeded"}`, secret, time.Now()),
		},
	} {
		_, err := p.ParseEvent([]byte(tc.payload), tc.header)
		assert.ErrorIs(t, err, payment.ErrInvalidEvent, name)
	}
}
