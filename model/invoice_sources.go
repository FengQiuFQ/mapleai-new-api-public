package model

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func invoiceAmount(raw string) (decimal.Decimal, bool) {
	v, err := decimal.NewFromString(raw)
	return v, err == nil && len(raw) <= 80 && v.IsPositive() && v.Exponent() >= -8 && v.Exponent() <= 12 && v.Coefficient().BitLen() <= 128 && v.LessThanOrEqual(decimal.NewFromInt(1000000000000))
}

func NormalizeInvoiceSourceIDs(ids []string) ([]string, error) {
	if len(ids) == 0 || len(ids) > 100 {
		return nil, ErrInvoiceInput
	}
	out := append([]string(nil), ids...)
	sort.Strings(out)
	for i, key := range out {
		kind, id, ok := strings.Cut(key, ":")
		n, err := strconv.Atoi(id)
		if !ok || err != nil || n <= 0 || strconv.Itoa(n) != id || (kind != "topup" && kind != "redeem") || i > 0 && out[i-1] == key {
			return nil, ErrInvoiceInput
		}
	}
	return out, nil
}

func resolveInvoiceTopup(row TopUp) InvoiceSource {
	s := InvoiceSource{ID: fmt.Sprintf("topup:%d", row.Id), Kind: "topup", SourceID: row.Id, UserID: row.UserId, Reference: row.TradeNo, CreatedAt: row.CompleteTime}
	if row.Status != common.TopUpStatusSuccess {
		s.Reason = "Only completed payments are eligible"
		return s
	}
	provider := strings.ToLower(row.PaymentProvider + " " + row.PaymentMethod)
	if strings.Contains(provider, "crypto") || strings.Contains(provider, "usdt") || strings.Contains(provider, "balance") {
		s.Reason = "This funding source is not eligible for a fiat invoice"
		return s
	}
	amount, currency := "", ""
	if row.PaymentProvider == PaymentProviderStripe && row.PaymentReceipt != "" {
		var r StripePaymentReceipt
		if common.Unmarshal([]byte(row.PaymentReceipt), &r) == nil && r.SessionID != "" && (row.StripeSessionID == "" || row.StripeSessionID == r.SessionID) && r.AmountTotal > 0 {
			amount = decimal.NewFromInt(r.AmountTotal).Div(decimal.NewFromInt(100)).String()
			currency = r.Currency
		}
	}
	if row.VerifiedEventReceipt != "" {
		var r VerifiedPaymentEvent
		if common.Unmarshal([]byte(row.VerifiedEventReceipt), &r) != nil || r.Validate() != nil || r.Provider != row.PaymentProvider || r.OrderNo != row.TradeNo {
			s.Reason = "The verified payment receipt requires reconciliation"
			return s
		}
		amount, currency = r.Amount, r.Currency
		if r.Provider == PaymentProviderStripe || r.Provider == PaymentProviderCreem {
			v, ok := invoiceAmount(amount)
			if ok {
				amount = v.Div(decimal.NewFromInt(100)).String()
			}
		}
	}
	v, ok := invoiceAmount(amount)
	if !ok || currency != "CNY" {
		s.Reason = "A verified CNY payment amount is required"
		return s
	}
	refund, err := decimal.NewFromString(row.RefundedPaymentAmount)
	if err != nil || len(row.RefundedPaymentAmount) > 80 || refund.IsNegative() || refund.Exponent() < -8 || refund.Exponent() > 12 || refund.Coefficient().BitLen() > 128 {
		s.Reason = "Verified refund tracking is required for this payment"
		return s
	}
	if row.PaymentProvider == PaymentProviderStripe || row.PaymentProvider == PaymentProviderCreem {
		refund = refund.Div(decimal.NewFromInt(100))
	}
	if refund.GreaterThan(v) {
		s.Reason = "Payment refund requires reconciliation"
		return s
	}
	v = v.Sub(refund)
	s.AmountCNY = v.Round(2).StringFixed(2)
	// Credited quota is informational only. Invoice face value always uses the
	// verified cash receipt, independently of coupons or wallet conversion.
	quota := decimal.NewFromInt(row.Amount)
	if row.PaymentProvider == PaymentProviderStripe {
		quota = decimal.NewFromFloat(row.Money)
	}
	if row.PaymentProvider != PaymentProviderCreem {
		quota = quota.Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	}
	s.CreditedQuota, _ = common.WalletQuotaFromDecimalStrict(quota)
	s.Eligible = v.Round(2).GreaterThanOrEqual(decimal.NewFromFloat(.01))
	return s
}

func resolveInvoiceRedemption(row Redemption, cfg InvoiceConfig) InvoiceSource {
	s := InvoiceSource{ID: fmt.Sprintf("redeem:%d", row.Id), Kind: "redeem", SourceID: row.Id, UserID: row.UsedUserId, Reference: row.KeyPrefix + "••••", CreditedQuota: row.Quota, CreatedAt: row.RedeemedTime}
	if row.Status != common.RedemptionCodeStatusUsed || row.UsedUserId <= 0 || row.Quota <= 0 {
		s.Reason = "Only used positive balance codes are eligible"
		return s
	}
	if row.InvoiceSourceType != "" && row.InvoiceSourceType != "balance" {
		s.Reason = "This funding source is not eligible for an invoice"
		return s
	}
	for _, raw := range []string{row.Key, row.KeyPrefix, row.InvoiceSourceRef} {
		s := strings.ToLower(strings.TrimSpace(raw))
		if s == "cryp" || strings.HasPrefix(s, "pay-") || strings.HasPrefix(s, "crypto-") || strings.HasPrefix(s, "crypto:") || strings.HasPrefix(s, "crypto_deposit:") || strings.HasPrefix(s, "payment:") || strings.HasPrefix(s, "payment_order:") || strings.HasPrefix(s, "invoice_fee:") || strings.HasPrefix(s, "invoice_fee_refund:") {
			return InvoiceSource{ID: fmt.Sprintf("redeem:%d", row.Id), Kind: "redeem", SourceID: row.Id, UserID: row.UsedUserId, Reason: "Payment and crypto shadow records are excluded"}
		}
	}
	value, ok := invoiceAmount(row.InvoiceAmountCNY)
	if row.InvoiceAmountCNY != "" && !ok {
		s.Reason = "A valid invoice amount is required for this funding code"
		return s
	}
	if !ok {
		rate, valid := invoiceAmount(cfg.CNYToBalanceRate)
		if !valid || common.QuotaPerUnit <= 0 {
			s.Reason = "An invoice conversion rate is required"
			return s
		}
		value = decimal.NewFromInt(int64(row.Quota)).Div(decimal.NewFromFloat(common.QuotaPerUnit)).Div(rate)
	}
	s.AmountCNY = value.Round(2).StringFixed(2)
	s.Eligible = value.Round(2).GreaterThanOrEqual(decimal.NewFromFloat(.01))
	return s
}

type InvoiceSourceCursor struct {
	TopupBefore  int
	RedeemBefore int
}

type InvoiceSourcePage struct {
	Items      []InvoiceSource `json:"items"`
	NextTopup  int             `json:"next_topup"`
	NextRedeem int             `json:"next_redeem"`
}

func invoiceSourcesTx(tx *gorm.DB, userID int, cfg InvoiceConfig, ids []string, cursor *InvoiceSourceCursor) ([]InvoiceSource, error) {
	var user User
	if err := tx.Select("id", "subsite_id").First(&user, userID).Error; err != nil {
		return nil, err
	}
	if user.SubsiteID != 0 {
		return nil, ErrInvoiceDisabled
	}
	rows := []InvoiceSource{}
	if ids == nil {
		var topups []TopUp
		if cursor == nil || cursor.TopupBefore >= 0 {
			query := tx.Where("user_id = ? AND status = ?", userID, common.TopUpStatusSuccess).Order("id DESC").Limit(100)
			if cursor != nil && cursor.TopupBefore > 0 {
				query = query.Where("id < ?", cursor.TopupBefore)
			}
			if err := query.Find(&topups).Error; err != nil {
				return nil, err
			}
		}
		for _, r := range topups {
			rows = append(rows, resolveInvoiceTopup(r))
		}
		var codes []Redemption
		if cursor == nil || cursor.RedeemBefore >= 0 {
			query := tx.Unscoped().Where("used_user_id = ? AND status = ?", userID, common.RedemptionCodeStatusUsed).Order("id DESC").Limit(100)
			if cursor != nil && cursor.RedeemBefore > 0 {
				query = query.Where("id < ?", cursor.RedeemBefore)
			}
			if err := query.Find(&codes).Error; err != nil {
				return nil, err
			}
		}
		for _, r := range codes {
			rows = append(rows, resolveInvoiceRedemption(r, cfg))
		}
	} else {
		for _, key := range ids {
			kind, raw, _ := strings.Cut(key, ":")
			id, _ := strconv.Atoi(raw)
			if kind == "topup" {
				var r TopUp
				if err := lockForUpdate(tx).Where("user_id = ?", userID).First(&r, id).Error; err != nil {
					return nil, ErrInvoiceInput
				}
				rows = append(rows, resolveInvoiceTopup(r))
			} else {
				var r Redemption
				if err := lockForUpdate(tx).Unscoped().Where("used_user_id = ?", userID).First(&r, id).Error; err != nil {
					return nil, ErrInvoiceInput
				}
				rows = append(rows, resolveInvoiceRedemption(r, cfg))
			}
		}
	}
	keys := make([]string, 0, len(rows))
	topupReferences := make([]string, 0, len(rows))
	for _, r := range rows {
		keys = append(keys, r.ID)
		if r.Kind == "topup" {
			topupReferences = append(topupReferences, r.Reference)
		}
	}
	if len(keys) > 0 {
		refunds := map[string]bool{}
		if ids != nil {
			for _, row := range rows {
				active, err := HasActivePaymentRefundTx(tx, row.Kind, row.SourceID)
				if err != nil {
					return nil, err
				}
				refunds[row.ID] = active
			}
		} else {
			var holds []PaymentRefundSourceLock
			if err := tx.Where("source_key IN ? AND active_refund_id <> 0", keys).Find(&holds).Error; err != nil {
				return nil, err
			}
			for _, hold := range holds {
				refunds[hold.SourceKey] = true
			}
		}
		subscriptionShadows := map[string]bool{}
		if len(topupReferences) > 0 {
			var orders []SubscriptionOrder
			if err := tx.Select("trade_no").Where("trade_no IN ?", topupReferences).Find(&orders).Error; err != nil {
				return nil, err
			}
			for _, order := range orders {
				subscriptionShadows[order.TradeNo] = true
			}
		}
		var reservations []InvoiceSource
		if err := tx.Where("id IN ?", keys).Find(&reservations).Error; err != nil {
			return nil, err
		}
		active := map[string]int{}
		for _, r := range reservations {
			active[r.ID] = r.ActiveInvoiceID
		}
		for i := range rows {
			rows[i].ActiveInvoiceID = active[rows[i].ID]
			if refunds[rows[i].ID] {
				rows[i].Eligible = false
				rows[i].Reason = "This source belongs to an active refund"
			}
			if rows[i].Kind == "topup" && subscriptionShadows[rows[i].Reference] {
				rows[i].Eligible = false
				rows[i].Reason = "Subscription shadow records are excluded"
			}
			if rows[i].ActiveInvoiceID > 0 {
				rows[i].Eligible = false
				rows[i].Reason = "This source already belongs to an active invoice"
			}
		}
	}
	return rows, nil
}

func ReadInvoiceSources(ctx context.Context, userID int, cfg InvoiceConfig, ids []string) ([]InvoiceSource, error) {
	return invoiceSourcesTx(DB.WithContext(ctx), userID, cfg, ids, nil)
}

func ReadInvoiceSourcesPage(ctx context.Context, userID int, cfg InvoiceConfig, cursor InvoiceSourceCursor) (InvoiceSourcePage, error) {
	page := InvoiceSourcePage{Items: []InvoiceSource{}, NextTopup: -1, NextRedeem: -1}
	if cursor.TopupBefore < -1 || cursor.RedeemBefore < -1 {
		return page, ErrInvoiceInput
	}
	rows, err := invoiceSourcesTx(DB.WithContext(ctx), userID, cfg, nil, &cursor)
	if err != nil {
		return page, err
	}
	page.Items = rows
	counts := map[string]int{}
	last := map[string]int{}
	for _, row := range rows {
		counts[row.Kind]++
		last[row.Kind] = row.SourceID
	}
	if counts["topup"] == 100 {
		page.NextTopup = last["topup"]
	}
	if counts["redeem"] == 100 {
		page.NextRedeem = last["redeem"]
	}
	return page, nil
}

// InvoiceSourceRefundGuardTx serializes a refund with invoice reservation. Call
// it in the refund transaction before locking its source row or changing quota;
// the user -> source -> reservation order matches CreateInvoiceRequest. Keep
// the authoritative refunded amount update in that same transaction. Future
// invoices read that net amount directly, so no cached amount is overwritten.
func InvoiceSourceRefundGuardTx(tx *gorm.DB, userID int, kind string, sourceID int) error {
	if userID <= 0 || sourceID <= 0 || (kind != "topup" && kind != "redeem") {
		return ErrInvoiceInput
	}
	var user User
	if err := lockForUpdate(tx).Select("id", "subsite_id").First(&user, userID).Error; err != nil {
		return err
	}
	if user.SubsiteID != 0 {
		return ErrInvoiceDisabled
	}
	if kind == "topup" {
		var source TopUp
		if err := lockForUpdate(tx).Select("id").Where("user_id = ?", userID).First(&source, sourceID).Error; err != nil {
			return err
		}
	} else {
		var source Redemption
		if err := lockForUpdate(tx).Unscoped().Select("id").Where("used_user_id = ?", userID).First(&source, sourceID).Error; err != nil {
			return err
		}
	}
	var reservation InvoiceSource
	err := lockForUpdate(tx).Where("id = ?", fmt.Sprintf("%s:%d", kind, sourceID)).First(&reservation).Error
	if errorsIsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if reservation.UserID != userID || reservation.ActiveInvoiceID != 0 {
		return ErrInvoiceConflict
	}
	return nil
}

type InvoiceCreateInput struct {
	Request       InvoiceRequest
	SourceIDs     []string
	ConfigVersion int64
	UserFeeRate   decimal.Decimal
}

// CreateInvoiceRequest locks current source rows and the user's spendable quota
// in one transaction. A replay compares the exact normalized payload hash.
func CreateInvoiceRequest(ctx context.Context, input InvoiceCreateInput) (InvoiceRequest, bool, error) {
	row := input.Request
	replay := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		cfg, err := LockInvoiceConfig(tx)
		if err != nil {
			return err
		}
		if !cfg.Enabled || cfg.Version != input.ConfigVersion {
			return ErrInvoiceConflict
		}
		var user User
		if err := lockForUpdate(tx).Select("id", "subsite_id").First(&user, row.UserID).Error; err != nil {
			return err
		}
		if user.SubsiteID != 0 {
			return ErrInvoiceDisabled
		}
		var previous InvoiceRequest
		if err := tx.Where("user_id = ? AND idempotency_key = ?", row.UserID, row.IdempotencyKey).First(&previous).Error; err == nil {
			if previous.PayloadHash != row.PayloadHash {
				return ErrInvoiceConflict
			}
			row = previous
			replay = true
			return nil
		} else if !errorsIsNotFound(err) {
			return err
		}
		sources, err := invoiceSourcesTx(tx, row.UserID, cfg, input.SourceIDs, nil)
		if err != nil {
			return err
		}
		total := decimal.Zero
		for _, source := range sources {
			if !source.Eligible {
				return ErrInvoiceConflict
			}
			amount, ok := invoiceAmount(source.AmountCNY)
			if !ok {
				return ErrInvoiceInput
			}
			total = total.Add(amount)
		}
		minimum, ok := invoiceAmount(cfg.MinAmountCNY)
		if !ok || total.LessThan(minimum) || total.GreaterThan(decimal.RequireFromString(InvoiceMaximumAmountCNY)) {
			return ErrInvoiceInput
		}
		fee := total.Mul(input.UserFeeRate).Div(decimal.NewFromInt(100)).Round(2)
		rate, ok := invoiceAmount(cfg.CNYToBalanceRate)
		if !ok {
			return ErrInvoiceInput
		}
		quota, err := common.WalletQuotaFromDecimalStrict(fee.Mul(rate).Mul(decimal.NewFromFloat(common.QuotaPerUnit)).Ceil())
		if err != nil {
			return err
		}
		row.InvoiceAmountCNY, row.FeeAmountCNY, row.FeeQuota = total.StringFixed(2), fee.StringFixed(2), quota
		row.Status, row.Version, row.RedFlushStatus = InvoicePendingReview, 1, "NONE"
		row.CreatedAt, row.UpdatedAt = time.Now().Unix(), time.Now().Unix()
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		for _, source := range sources {
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&source).Error; err != nil {
				return err
			}
			result := tx.Model(&InvoiceSource{}).Where("id = ? AND active_invoice_id = 0", source.ID).Updates(map[string]any{"active_invoice_id": row.ID, "amount_cny": source.AmountCNY, "credited_quota": source.CreditedQuota})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrInvoiceConflict
			}
			source.ActiveInvoiceID = row.ID
			raw, err := common.Marshal(source)
			if err != nil {
				return err
			}
			if err := tx.Create(&InvoiceRequestSource{InvoiceID: row.ID, SourceKey: source.ID, Snapshot: string(raw)}).Error; err != nil {
				return err
			}
		}
		return InvoiceFeeDeltaTx(tx, &row, "debit", -row.FeeQuota)
	})
	if err == nil && !replay {
		SyncCommittedUserWalletDelta(row.UserID, -row.FeeQuota, "invoice_fee")
	}
	return row, replay, err
}

func errorsIsNotFound(err error) bool { return err == gorm.ErrRecordNotFound }
