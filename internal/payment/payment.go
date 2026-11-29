// Package payment is the contract between top-ups and a payment provider.
package payment

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
)

// ErrInvalidEvent means a webhook could not be authenticated or decoded.
var ErrInvalidEvent = errors.New("invalid payment event")

// IntentRequest asks a provider to collect a payment.
type IntentRequest struct {
	TopupID uuid.UUID // also the idempotency key
	Amount  int64     // piastres
}

// Intent is the provider's record of one payment.
type Intent struct {
	ID           string
	ClientSecret string // lets the client confirm the payment; never stored
}

type EventType string

const (
	EventProcessing EventType = "processing"
	EventSucceeded  EventType = "succeeded"
	EventCanceled   EventType = "canceled"
	// EventIgnored is a genuine event that changes nothing, such as a failed
	// attempt the client may retry.
	EventIgnored EventType = "ignored"
)

// Event is a verified webhook notification about an intent. It carries no
// amount: the credit always comes from our own row.
type Event struct {
	Type     EventType
	IntentID string // empty when ignored
}

type Provider interface {
	// Name is stored on each top-up.
	Name() string
	// CreateIntent returns the same intent when repeated for the same top-up.
	CreateIntent(ctx context.Context, req IntentRequest) (Intent, error)
	GetIntent(ctx context.Context, intentID string) (Intent, error)
	// ParseEvent authenticates a webhook request and decodes it.
	ParseEvent(payload []byte, header http.Header) (Event, error)
}
