package service

import (
	"encoding/json"
	"github.com/QuantumNous/new-api/common"
)

const VerificationScopePaymentEventReplay = "payment.event.replay"

type PaymentEventReplayContext struct {
	EventID int   `json:"event_id"`
	Version int64 `json:"version"`
}

func bindPaymentEventReplayOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	var context PaymentEventReplayContext
	if !verificationFieldsMatch(fields, "event_id", "version") || common.Unmarshal(operation.Context, &context) != nil || context.EventID <= 0 || context.Version < 1 {
		return nil, ErrVerificationContextInvalid
	}
	return context, nil
}
