package model

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const EpayReconciliationWindow = 24 * time.Hour

// Explicit opt-in preserves orders that operators already settled manually.
// Migration alone must never schedule historical payments for another credit.
type EpayReconciliationState struct {
	EpayReconcileEnabled bool  `json:"-" gorm:"not null;default:false;index:,composite:epay_check,priority:1"`
	EpayNextCheckAt      int64 `json:"-" gorm:"not null;default:0;index:,composite:epay_check,priority:2"`
	EpayCheckLeaseUntil  int64 `json:"-" gorm:"not null;default:0"`
}

type EpayReconciliationOrder struct {
	Id                      int
	TradeNo                 string
	Money                   float64
	PaymentMethod           string
	PaymentProvider         string
	EpayGateway             string
	Status                  string
	CreateTime              int64
	ExpectedPaymentAmount   string
	ExpectedPaymentCurrency string
	VerifiedEventReceipt    string
	Kind                    string `gorm:"-"`
	EpayReconciliationState
}

func epayReconciliationTable(kind string) (any, error) {
	if kind == "topup" {
		return &TopUp{}, nil
	}
	if kind == "subscription" {
		return &SubscriptionOrder{}, nil
	}
	return nil, ErrTopUpNotFound
}

func GetEpayReconciliationOrder(ctx context.Context, kind, tradeNo string) (EpayReconciliationOrder, error) {
	var order EpayReconciliationOrder
	table, err := epayReconciliationTable(kind)
	if err != nil || tradeNo == "" || len(tradeNo) > 255 {
		return order, ErrTopUpNotFound
	}
	err = DB.WithContext(ctx).Model(table).Where("trade_no = ? AND payment_provider = ?", tradeNo, PaymentProviderEpay).Take(&order).Error
	order.Kind = kind
	return order, err
}

func ClaimEpayReconciliation(ctx context.Context, order EpayReconciliationOrder, now int64) (bool, error) {
	if !order.EpayReconcileEnabled || order.CreateTime <= 0 || now-order.CreateTime > int64(EpayReconciliationWindow/time.Second) {
		return false, nil
	}
	table, err := epayReconciliationTable(order.Kind)
	if err != nil {
		return false, err
	}
	interval := int64(15)
	if now-order.CreateTime >= 30*60 {
		interval = 5 * 60
	} else if now-order.CreateTime >= 5*60 {
		interval = 60
	}
	result := DB.WithContext(ctx).Model(table).
		Where("id = ? AND payment_provider = ? AND status IN ? AND epay_reconcile_enabled = ? AND epay_next_check_at <= ? AND epay_check_lease_until <= ?", order.Id, PaymentProviderEpay, []string{common.TopUpStatusPending, common.TopUpStatusExpired}, true, now, now).
		Updates(map[string]any{"epay_next_check_at": now + interval, "epay_check_lease_until": now + 30})
	return result.RowsAffected == 1, result.Error
}

func ReleaseEpayReconciliation(ctx context.Context, order EpayReconciliationOrder, claimedAt int64) error {
	table, err := epayReconciliationTable(order.Kind)
	if err != nil {
		return err
	}
	return DB.WithContext(ctx).Model(table).Where("id = ? AND epay_check_lease_until = ?", order.Id, claimedAt+30).Update("epay_check_lease_until", 0).Error
}

func ListDueEpayReconciliations(ctx context.Context, limit int) ([]EpayReconciliationOrder, error) {
	now := time.Now().Unix()
	limit = min(max(limit, 1), 20)
	var rows []EpayReconciliationOrder
	for _, kind := range []string{"topup", "subscription"} {
		table, _ := epayReconciliationTable(kind)
		var batch []EpayReconciliationOrder
		err := DB.WithContext(ctx).Model(table).
			Where("epay_reconcile_enabled = ? AND epay_next_check_at <= ? AND epay_check_lease_until <= ? AND payment_provider = ? AND status IN ? AND create_time >= ?", true, now, now, PaymentProviderEpay, []string{common.TopUpStatusPending, common.TopUpStatusExpired}, now-int64(EpayReconciliationWindow/time.Second)).
			Order("epay_next_check_at ASC, id ASC").Limit(limit).Find(&batch).Error
		if err != nil {
			return nil, err
		}
		for i := range batch {
			batch[i].Kind = kind
		}
		rows = append(rows, batch...)
	}
	slices.SortStableFunc(rows, func(a, b EpayReconciliationOrder) int {
		if a.EpayNextCheckAt < b.EpayNextCheckAt {
			return -1
		}
		if a.EpayNextCheckAt > b.EpayNextCheckAt {
			return 1
		}
		return 0
	})
	return rows[:min(len(rows), limit)], nil
}

func HasDueEpayReconciliations(ctx context.Context) bool {
	rows, err := ListDueEpayReconciliations(ctx, 1)
	return err != nil && !errors.Is(err, context.Canceled) || len(rows) > 0
}
