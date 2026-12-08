package service

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
)

const (
	VerificationScopePaymentRefundRequest   = "payment.refund.request"
	VerificationScopePaymentRefundApprove   = "payment.refund.approve"
	VerificationScopePaymentRefundReject    = "payment.refund.reject"
	VerificationScopePaymentRefundReconcile = "payment.refund.reconcile"
	VerificationScopePaymentRefundConfig    = "payment.refund.config"
)

type PaymentRefundRequestContext struct {
	SourceKind     string `json:"source_kind"`
	SourceID       string `json:"source_id"`
	Amount         string `json:"amount"`
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
	Force          bool   `json:"force"`
	Deduct         bool   `json:"deduct"`
}
type PaymentRefundActionContext struct {
	RefundID int   `json:"refund_id"`
	Version  int64 `json:"version"`
}
type PaymentRefundRejectContext struct {
	RefundID int    `json:"refund_id"`
	Version  int64  `json:"version"`
	Reason   string `json:"reason"`
}
type PaymentRefundConfigContext struct {
	Version            int64 `json:"version"`
	StripeEnabled      bool  `json:"stripe_enabled"`
	EpayEnabled        bool  `json:"epay_enabled"`
	AllowUserRefund    bool  `json:"allow_user_refund"`
	AllowSubsiteRefund bool  `json:"allow_subsite_refund"`
}

func bindPaymentRefundOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	switch operation.Scope {
	case VerificationScopePaymentRefundRequest:
		var input PaymentRefundRequestContext
		if !verificationFieldsMatch(fields, "source_kind", "source_id", "amount", "reason", "idempotency_key", "force", "deduct") || common.Unmarshal(operation.Context, &input) != nil {
			return nil, ErrVerificationContextInvalid
		}
		id, err := strconv.Atoi(input.SourceID)
		amount, amountErr := decimal.NewFromString(input.Amount)
		if input.SourceKind != "topup" && input.SourceKind != "subscription" || err != nil || id <= 0 || strconv.Itoa(id) != input.SourceID || amountErr != nil || !amount.IsPositive() || len(input.Amount) > 80 || amount.Exponent() < -8 || amount.Exponent() > 0 || amount.Coefficient().BitLen() > 128 || amount.String() != input.Amount || strings.TrimSpace(input.Reason) == "" || len(input.Reason) > 500 || len(input.IdempotencyKey) < 16 || len(input.IdempotencyKey) > 64 {
			return nil, ErrVerificationContextInvalid
		}
		for _, r := range input.IdempotencyKey {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return nil, ErrVerificationContextInvalid
			}
		}
		return input, nil
	case VerificationScopePaymentRefundApprove, VerificationScopePaymentRefundReconcile:
		var input PaymentRefundActionContext
		if !verificationFieldsMatch(fields, "refund_id", "version") || common.Unmarshal(operation.Context, &input) != nil || input.RefundID <= 0 || input.Version < 1 {
			return nil, ErrVerificationContextInvalid
		}
		return input, nil
	case VerificationScopePaymentRefundReject:
		var input PaymentRefundRejectContext
		if !verificationFieldsMatch(fields, "refund_id", "version", "reason") || common.Unmarshal(operation.Context, &input) != nil || input.RefundID <= 0 || input.Version < 1 || strings.TrimSpace(input.Reason) == "" || len(input.Reason) > 500 {
			return nil, ErrVerificationContextInvalid
		}
		return input, nil
	case VerificationScopePaymentRefundConfig:
		var input PaymentRefundConfigContext
		if !verificationFieldsMatch(fields, "version", "stripe_enabled", "epay_enabled", "allow_user_refund", "allow_subsite_refund") || common.Unmarshal(operation.Context, &input) != nil || input.Version < 1 {
			return nil, ErrVerificationContextInvalid
		}
		return input, nil
	}
	return nil, ErrVerificationContextInvalid
}
