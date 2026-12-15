// Package worker delivers the messages that delivery-api queued.
package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	accountsv1 "github.com/okteto/messages/delivery/gen/accounts/v1"
	"github.com/okteto/messages/delivery/internal/baggage"
	"github.com/okteto/messages/delivery/internal/queue"
	"github.com/okteto/messages/delivery/internal/store"
)

type Worker struct {
	Store    *store.Store
	Accounts accountsv1.AccountsServiceClient
	// DeliveryTime is how long the simulated delivery of a message takes.
	DeliveryTime time.Duration
}

// Handle delivers a message, charges its account and stores the result. An
// error sends the delivery back to the queue. The gRPC call propagates the
// baggage header that ctx carries, which came in the headers of the message.
func (w *Worker) Handle(ctx context.Context, d queue.Delivery) error {
	message, err := w.Store.Get(ctx, d.MessageID)
	if errors.Is(err, store.ErrNotFound) {
		slog.Warn("dropping a delivery for an unknown message", "message", d.MessageID)
		return nil
	}
	if err != nil {
		return err
	}
	if message.Status != store.StatusQueued {
		// Delivered before: the broker redelivers when an acknowledgement is lost.
		return nil
	}

	// A real application would call its SMS, email or push provider here.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(w.DeliveryTime):
	}

	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	charge, err := w.Accounts.Charge(callCtx, &accountsv1.ChargeRequest{AccountId: message.AccountID, MessageId: message.ID, Amount: message.Cost})
	if err != nil {
		return fmt.Errorf("could not charge the account: %w", err)
	}

	status, reason := store.StatusSent, ""
	if !charge.GetCharged() {
		status, reason = store.StatusFailed, charge.GetReason()
	}
	if _, err := w.Store.Finish(ctx, message.ID, status, reason); err != nil {
		return err
	}

	log := slog.With("message", message.ID, "account", message.AccountID, "type", message.Type, "cost", message.Cost)
	if value := baggage.FromContext(ctx); value != "" {
		log = log.With("baggage", value)
	}
	if status == store.StatusFailed {
		log.Info("message failed", "reason", reason)
		return nil
	}
	log.Info("message sent")
	return nil
}
