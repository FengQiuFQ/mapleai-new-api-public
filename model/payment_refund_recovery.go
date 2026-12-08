package model

import (
	"context"
	"time"
)

// Only Stripe supplies an authenticated lookup for the original attempt. The
// legacy EasyPay command is never retried after an ambiguous network outcome.
func ListRecoverablePaymentRefunds(ctx context.Context) ([]PaymentRefund, error) {
	rows := []PaymentRefund{}
	now := time.Now().Unix()
	err := DB.WithContext(ctx).Where("provider = ? AND updated_at <= ? AND (state IN ? OR (state = ? AND lease_until <= ?))", PaymentProviderStripe, now-60, []string{PaymentRefundPending, PaymentRefundUnknown}, PaymentRefundSubmitting, now).Order("updated_at, id").Limit(50).Find(&rows).Error
	return rows, err
}

func HasRecoverablePaymentRefunds() (bool, error) {
	var count int64
	now := time.Now().Unix()
	err := DB.Model(&PaymentRefund{}).Where("provider = ? AND updated_at <= ? AND (state IN ? OR (state = ? AND lease_until <= ?))", PaymentProviderStripe, now-60, []string{PaymentRefundPending, PaymentRefundUnknown}, PaymentRefundSubmitting, now).Limit(1).Count(&count).Error
	return count > 0, err
}
