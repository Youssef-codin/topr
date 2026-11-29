// Package stripe implements payment.Provider with Stripe PaymentIntents.
package stripe

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/Youssef-codin/topr/internal/payment"
	"github.com/stripe/stripe-go/v84"
	"github.com/stripe/stripe-go/v84/webhook"
)

// requestTimeout bounds one attempt. The SDK retries timeouts, conflicts and
// server errors, reusing the idempotency key.
const requestTimeout = 5 * time.Second

type Config struct {
	SecretKey     string
	WebhookSecret string
	APIURL        string // overrides the Stripe API, for tests
}

type Provider struct {
	client        *stripe.Client
	webhookSecret string
}

var _ payment.Provider = (*Provider)(nil)

func New(cfg Config) *Provider {
	backend := &stripe.BackendConfig{HTTPClient: &http.Client{Timeout: requestTimeout}}
	if cfg.APIURL != "" {
		backend.URL = stripe.String(cfg.APIURL)
	}
	return &Provider{
		client:        stripe.NewClient(cfg.SecretKey, stripe.WithBackends(stripe.NewBackendsWithConfig(backend))),
		webhookSecret: cfg.WebhookSecret,
	}
}

func (p *Provider) Name() string { return "stripe" }

func (p *Provider) CreateIntent(ctx context.Context, req payment.IntentRequest) (payment.Intent, error) {
	params := &stripe.PaymentIntentCreateParams{
		Amount:      stripe.Int64(req.Amount),
		Currency:    stripe.String(string(stripe.CurrencyEGP)),
		Description: stripe.String("Topr top-up"),
		Metadata:    map[string]string{"topup_id": req.TopupID.String()},
		AutomaticPaymentMethods: &stripe.PaymentIntentCreateAutomaticPaymentMethodsParams{
			Enabled:        stripe.Bool(true),
			AllowRedirects: stripe.String("never"),
		},
	}
	params.SetIdempotencyKey(req.TopupID.String())

	pi, err := p.client.V1PaymentIntents.Create(ctx, params)
	if err != nil {
		return payment.Intent{}, fmt.Errorf("create payment intent: %w", err)
	}
	return payment.Intent{ID: pi.ID, ClientSecret: pi.ClientSecret}, nil
}

func (p *Provider) GetIntent(ctx context.Context, intentID string) (payment.Intent, error) {
	pi, err := p.client.V1PaymentIntents.Retrieve(ctx, intentID, nil)
	if err != nil {
		return payment.Intent{}, fmt.Errorf("retrieve payment intent: %w", err)
	}
	return payment.Intent{ID: pi.ID, ClientSecret: pi.ClientSecret}, nil
}

var eventTypes = map[stripe.EventType]payment.EventType{
	stripe.EventTypePaymentIntentProcessing: payment.EventProcessing,
	stripe.EventTypePaymentIntentSucceeded:  payment.EventSucceeded,
	stripe.EventTypePaymentIntentCanceled:   payment.EventCanceled,
}

func (p *Provider) ParseEvent(payload []byte, header http.Header) (payment.Event, error) {
	// Only the type and intent id are read, which are stable across API
	// versions, so an endpoint on another version is not rejected.
	event, err := webhook.ConstructEventWithOptions(payload, header.Get("Stripe-Signature"), p.webhookSecret,
		webhook.ConstructEventOptions{IgnoreAPIVersionMismatch: true})
	if err != nil {
		return payment.Event{}, fmt.Errorf("%w: %w", payment.ErrInvalidEvent, err)
	}

	eventType, ok := eventTypes[event.Type]
	if !ok {
		return payment.Event{Type: payment.EventIgnored}, nil
	}
	var pi stripe.PaymentIntent
	if event.Data == nil {
		return payment.Event{}, fmt.Errorf("%w: %s without data", payment.ErrInvalidEvent, event.Type)
	}
	if err := json.Unmarshal(event.Data.Raw, &pi); err != nil || pi.ID == "" {
		return payment.Event{}, fmt.Errorf("%w: %s without a payment intent", payment.ErrInvalidEvent, event.Type)
	}
	return payment.Event{Type: eventType, IntentID: pi.ID}, nil
}
