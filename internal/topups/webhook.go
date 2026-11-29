package topups

import (
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/Youssef-codin/topr/internal/payment"
	"github.com/Youssef-codin/topr/internal/utils/api"
)

const maxWebhookBytes = 64 << 10

// WebhookHandler receives provider events. It needs no auth: the provider's
// signature is the check. Anything but 200 makes the provider retry.
func WebhookHandler(s *Service) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBytes))
		if err != nil {
			api.Error(w, "unreadable body", http.StatusBadRequest)
			return
		}

		err = s.HandleEvent(r.Context(), payload, r.Header)
		switch {
		case errors.Is(err, payment.ErrInvalidEvent):
			slog.WarnContext(r.Context(), "webhook rejected", "error", err)
			api.Error(w, payment.ErrInvalidEvent.Error(), http.StatusBadRequest)
		case err != nil:
			slog.ErrorContext(r.Context(), "webhook failed", "error", err)
			api.Error(w, "internal error", http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusOK)
		}
	})
}
