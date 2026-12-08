package service

import (
	"context"

	"errors"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// A changed merchant key or gateway cannot redirect a historical refund. The
// original order keeps only this one-way binding, never another secret copy.
func PaymentRefundProviderBinding(provider string) string {
	if provider == model.PaymentProviderStripe {
		return PaymentRefundStripeBinding(setting.StripeApiSecret)
	}
	if provider == model.PaymentProviderEpay {
		return PaymentRefundEpayBinding(operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey, operation_setting.GetPaymentSetting().EpaySignType)
	}
	return ""
}

func refundInputBinding(ctx context.Context, input *model.PaymentRefundCreateInput) error {
	if _, err := model.ReadPaymentRefundConfig(ctx); err != nil {
		return err
	}
	source, err := model.PaymentRefundSourceTx(model.DB.WithContext(ctx), input.SourceKind, input.SourceID)
	if err != nil {
		return err
	}
	input.ProviderBinding = PaymentRefundProviderBinding(source.Provider)
	return nil
}

func RequestPaymentRefund(ctx context.Context, actorID, subsiteID int, kind, sourceID, amount, reason, idempotencyKey string) (model.PaymentRefund, error) {
	return RequestPaymentRefundWithOptions(ctx, model.PaymentRefundCreateInput{ActorID: actorID, SubsiteID: subsiteID, SourceKind: kind, SourceID: sourceID, Amount: amount, Reason: reason, IdempotencyKey: idempotencyKey, Deduct: true})
}

func RequestPaymentRefundWithOptions(ctx context.Context, input model.PaymentRefundCreateInput) (model.PaymentRefund, error) {
	if err := refundInputBinding(ctx, &input); err != nil {
		return model.PaymentRefund{}, err
	}
	row, _, err := model.CreatePaymentRefund(ctx, input)
	return row, err
}

func PreviewPaymentRefund(ctx context.Context, input model.PaymentRefundCreateInput) (model.PaymentRefundPlan, error) {
	if err := refundInputBinding(ctx, &input); err != nil {
		return model.PaymentRefundPlan{}, err
	}
	return model.PreviewPaymentRefund(ctx, input)
}

func CancelPaymentRefund(ctx context.Context, id int, version int64, actorID, subsiteID int) (model.PaymentRefund, error) {
	return model.CancelPaymentRefund(ctx, id, version, actorID, subsiteID)
}

func ListPaymentRefunds(ctx context.Context, actorID, subsiteID int, kind, sourceID string) ([]model.PaymentRefund, error) {
	return model.ListPaymentRefunds(ctx, actorID, subsiteID, kind, sourceID)
}

type paymentRefundProvider interface {
	Binding() string
	Create(context.Context, model.PaymentRefund) (model.PaymentRefundProviderReceipt, error)
	Query(context.Context, model.PaymentRefund) (model.PaymentRefundProviderReceipt, error)
}

var newPaymentRefundProvider = makePaymentRefundProvider

func refundReceipt(row model.PaymentRefund, state string) model.PaymentRefundProviderReceipt {
	return model.PaymentRefundProviderReceipt{Status: state, PaymentID: row.PaymentID, AttemptKey: row.AttemptKey, Amount: row.Amount, Currency: row.Currency}
}

func ExecutePaymentRefund(ctx context.Context, id int, version int64, actorID int, reconcile bool) (model.PaymentRefund, error) {
	if err := ctx.Err(); err != nil {
		return model.PaymentRefund{}, err
	}
	row, err := model.GetPaymentRefund(ctx, id)
	if err != nil {
		return row, err
	}
	provider, err := newPaymentRefundProvider(row.Provider)
	if err != nil {
		return row, err
	}
	claim, err := model.ClaimPaymentRefundExecution(ctx, id, version, actorID, provider.Binding(), reconcile)
	if err != nil {
		return row, err
	}
	var receipt model.PaymentRefundProviderReceipt
	if reconcile {
		receipt, err = provider.Query(ctx, claim)
	} else {
		receipt, err = provider.Create(ctx, claim)
	}
	if err != nil {
		receipt = refundReceipt(claim, model.PaymentRefundUnknown)
		var definitive *definitivePaymentRefundFailure
		if errors.As(err, &definitive) {
			receipt.Status = model.PaymentRefundFailed
		}
	}
	// A disconnected browser must not erase the receipt of a provider command
	// that may already have executed. No new create is issued after this point.
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), paymentRefundFinishTimeout)
	defer cancel()
	return model.FinishPaymentRefundAttempt(finishCtx, claim, receipt)
}
