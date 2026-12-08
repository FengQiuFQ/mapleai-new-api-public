package service

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

func AcceptVerifiedPaymentEvent(ctx context.Context, event model.VerifiedPaymentEvent) error {
	row, err := model.RecordVerifiedPaymentEvent(ctx, event)
	if err != nil {
		return err
	}
	return replayPaymentEvent(ctx, row.ID, "callback", -1)
}

// Replay only consumes the persisted minimal receipt; it never contacts a
// checkout provider or trusts a caller-supplied replacement payload.
func ReplayPaymentEvent(ctx context.Context, id int, manual bool, expected int64) error {
	source := "automatic"
	if manual {
		source = "manual"
	}
	return replayPaymentEvent(ctx, id, source, expected)
}

func replayPaymentEvent(ctx context.Context, id int, source string, expected int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	row, claimed, err := model.ClaimPaymentEvent(ctx, id, source, expected)
	if err != nil || !claimed {
		return err
	}
	event, err := model.DecodePaymentEvent(row)
	if err == nil {
		err = fulfillPaymentEvent(ctx, event)
	}
	mismatch := errors.Is(err, model.ErrPaymentEventReceipt) || errors.Is(err, model.ErrPaymentReceiptMismatch) || errors.Is(err, model.ErrPaymentMethodMismatch)
	// When a money commit outcome is unknown, the next pass calls the original
	// idempotent order operation and reads its receipt instead of adding quota.
	finishErr := model.FinishPaymentEvent(ctx, row, err == nil, mismatch)
	if finishErr != nil {
		return finishErr
	}
	return err
}

func fulfillPaymentEvent(ctx context.Context, event model.VerifiedPaymentEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	kind, done, err := model.PreparePaymentEventOrder(ctx, event)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if event.Provider == model.PaymentProviderStripe {
		amount, err := strconv.ParseInt(event.Amount, 10, 64)
		if err != nil {
			return model.ErrPaymentEventReceipt
		}
		receipt := model.StripePaymentReceipt{SessionID: event.PaymentID, CustomerID: event.CustomerID, AmountTotal: amount, Currency: event.Currency}
		if kind == "subscription" {
			payload, err := common.Marshal(map[string]any{"session_id": event.PaymentID, "customer": event.CustomerID, "amount_total": amount, "currency": event.Currency})
			if err != nil {
				return err
			}
			return model.CompleteSubscriptionOrder(event.OrderNo, string(payload), event.Provider, "")
		}
		return model.Recharge(event.OrderNo, event.CustomerID, "", receipt)
	}
	if done {
		return nil
	}
	if kind == "subscription" {
		payload, err := common.Marshal(map[string]any{"provider": event.Provider, "payment_id": event.PaymentID, "amount": event.Amount, "currency": event.Currency})
		if err != nil {
			return err
		}
		return model.CompleteSubscriptionOrder(event.OrderNo, string(payload), event.Provider, event.PaymentMethod)
	}
	if event.Provider == model.PaymentProviderCreem {
		err = model.RechargeCreem(event.OrderNo, "", "", "")
	} else if event.Provider == model.PaymentProviderWaffo {
		err = model.RechargeWaffo(event.OrderNo, "")
	} else if event.Provider == model.PaymentProviderWaffoPancake {
		err = model.RechargeWaffoPancake(event.OrderNo)
	} else if event.Provider == model.PaymentProviderEpay {
		_, err = model.RechargeEpay(event.OrderNo, event.PaymentMethod, "")
	} else {
		return model.ErrPaymentEventReceipt
	}
	if err != nil {
		// Creem's legacy recharge reports an already-successful order as an error.
		// Another worker or an ambiguous commit may already have finished it.
		_, committed, readErr := model.PreparePaymentEventOrder(ctx, event)
		if readErr == nil && committed {
			return nil
		}
	}
	return err
}

func RunPaymentEventRecoveryPass(ctx context.Context) error {
	rows, err := model.ListRecoverablePaymentEvents(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := ReplayPaymentEvent(ctx, row.ID, false, -1); err != nil && !errors.Is(err, model.ErrPaymentEventConflict) {
			// A durable per-event attempt/result is retained; do not log provider
			// payloads or DB errors that may carry private receipt fields.
			continue
		}
	}
	return ctx.Err()
}

const PaymentEventRecoveryTaskType = "payment_event_recovery"

type paymentEventRecoveryTask struct{}

var _ ScheduledSystemTaskHandler = paymentEventRecoveryTask{}

func init()                                              { RegisterSystemTaskHandler(paymentEventRecoveryTask{}) }
func (paymentEventRecoveryTask) Type() string            { return PaymentEventRecoveryTaskType }
func (paymentEventRecoveryTask) Interval() time.Duration { return time.Minute }
func (paymentEventRecoveryTask) NewPayload() any         { return nil }
func (paymentEventRecoveryTask) Enabled() bool {
	if model.DB == nil {
		return false
	}
	pending, err := model.HasRecoverablePaymentEvents()
	return err != nil || pending
}
func (paymentEventRecoveryTask) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := RunPaymentEventRecoveryPass(ctx); err != nil {
		failSystemTask(task, runnerID, errors.New("Payment event recovery pass failed"))
		return
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, map[string]any{"progress": 100}, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}
