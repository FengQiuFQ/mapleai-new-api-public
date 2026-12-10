package model

import (
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Each committed payment has one immutable rebate snapshot. Source keys also
// cover merchant crypto payments without treating gifts as paid top-ups.
type ReferralRebate struct {
	SourceKey       string `json:"-" gorm:"primaryKey;type:varchar(80)"`
	UserID          int    `json:"-" gorm:"index"`
	InviterID       int    `json:"-" gorm:"index"`
	SubsiteID       int    `json:"-" gorm:"index"`
	PaidAmount      string `json:"-" gorm:"type:varchar(80)"`
	Currency        string `json:"-" gorm:"type:varchar(8)"`
	RateBasisPoints int64  `json:"-"`
	RewardQuota     int    `json:"-" gorm:"type:bigint"`
	ReversedQuota   int    `json:"-" gorm:"type:bigint"`
	CreatedAt       int64  `json:"-"`
}

func accrueReferralRebateTx(tx *gorm.DB, sourceKey string, userID int, amountText, currency string, exponent int32) error {
	rate := common.ReferralRebateBasisPoints()
	if rate == 0 || !operation_setting.IsPaymentComplianceConfirmed() {
		return nil
	}
	var payer User
	if err := tx.Select("id", "inviter_id", "subsite_id").First(&payer, userID).Error; err != nil {
		return err
	}
	if payer.InviterId <= 0 || payer.InviterId == payer.Id {
		return nil
	}
	var inviter User
	err := lockForUpdate(tx).Select("id", "status", "subsite_id", "aff_quota", "aff_history").First(&inviter, payer.InviterId).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (inviter.Status != common.UserStatusEnabled || inviter.SubsiteID != payer.SubsiteID) {
		return nil
	}
	if err != nil {
		return err
	}
	paid, err := paymentRefundAmount(amountText)
	if err != nil {
		return ErrPaymentEventReceipt
	}
	if paid.IsZero() {
		return nil
	}
	base := paid.Shift(-exponent)
	switch currency {
	case "USD", "USDT":
	case "CNY":
		exchange := operation_setting.USDExchangeRate
		if math.IsNaN(exchange) || math.IsInf(exchange, 0) || exchange <= 0 {
			return ErrInvalidTopUpQuota
		}
		base = base.Div(decimal.NewFromFloat(exchange))
	default:
		// Do not invent an exchange rate for an unconfigured currency.
		common.SysError("Referral rebate skipped: no wallet exchange rate for " + currency)
		return nil
	}
	reward, err := common.WalletQuotaFromDecimalStrict(base.Mul(decimal.NewFromFloat(common.QuotaPerUnit)).Mul(decimal.NewFromInt(rate)).Div(decimal.NewFromInt(10000)))
	if err != nil || reward < 0 {
		return ErrInvalidTopUpQuota
	}
	if reward == 0 {
		return nil
	}
	row := ReferralRebate{SourceKey: sourceKey, UserID: userID, InviterID: inviter.Id, SubsiteID: payer.SubsiteID, PaidAmount: amountText, Currency: currency, RateBasisPoints: rate, RewardQuota: reward, CreatedAt: time.Now().Unix()}
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}
	result = tx.Model(&User{}).Where("id = ? AND aff_quota <= ? AND aff_history <= ?", inviter.Id, common.MaxWalletQuota-reward, common.MaxWalletQuota-reward).
		Updates(map[string]any{"aff_quota": gorm.Expr("aff_quota + ?", reward), "aff_history": gorm.Expr("aff_history + ?", reward)})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrWalletQuotaLimitExceeded
	}
	return nil
}

// Called only from paid-order transactions. A manual completion or a legacy
// callback without a signed payment receipt does not establish cash paid.
func creditPaidTopUpTx(tx *gorm.DB, topup *TopUp, quota int, updates map[string]any) error {
	if err := creditTopUpQuota(tx, topup.UserId, quota, updates); err != nil {
		return err
	}
	if topup.VerifiedEventReceipt == "" || common.ReferralRebateBasisPoints() == 0 {
		return nil
	}
	receipt, err := decodeStoredPaymentReceipt(topup.VerifiedEventReceipt)
	if err != nil || receipt.Provider != topup.PaymentProvider || receipt.OrderNo != topup.TradeNo {
		return ErrPaymentEventReceipt
	}
	exponent := int32(0)
	if receipt.Provider == PaymentProviderStripe || receipt.Provider == PaymentProviderCreem {
		exponent = common.PaymentCurrencyMinorUnit(receipt.Currency)
	}
	return accrueReferralRebateTx(tx, "topup:"+strconv.Itoa(topup.Id), topup.UserId, receipt.Amount, receipt.Currency, exponent)
}

// Refund against the original snapshot, independently of later rate changes.
// Cumulative rounding makes partial refunds equal one full reversal. Rewards
// already moved to the wallet are deducted there, so transferring cannot evade
// reversal. The caller synchronizes the committed wallet delta after commit.
func reverseReferralRebateTx(tx *gorm.DB, topupID int, refunded decimal.Decimal) (int, int, error) {
	var row ReferralRebate
	err := lockForUpdate(tx).Where("source_key = ?", "topup:"+strconv.Itoa(topupID)).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	paid, err := paymentRefundAmount(row.PaidAmount)
	if err != nil || !paid.IsPositive() || refunded.IsNegative() || refunded.GreaterThan(paid) {
		return 0, 0, ErrPaymentRefundConflict
	}
	target, err := common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(int64(row.RewardQuota)).Mul(refunded).Div(paid))
	if err != nil || target < row.ReversedQuota || target > row.RewardQuota {
		return 0, 0, ErrPaymentRefundConflict
	}
	delta := target - row.ReversedQuota
	if delta == 0 {
		return 0, 0, nil
	}
	var inviter User
	err = lockForUpdate(tx).Unscoped().Select("id", "quota", "aff_quota", "aff_history").First(&inviter, row.InviterID).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, 0, err
	}
	walletDelta := 0
	if err == nil {
		available := min(max(inviter.AffQuota, 0), delta)
		walletDelta = -(delta - available)
		if inviter.Quota < common.MinQuota-walletDelta || inviter.AffHistoryQuota < delta {
			return 0, 0, ErrWalletQuotaLimitExceeded
		}
		if err := tx.Unscoped().Model(&User{}).Where("id = ?", inviter.Id).
			Updates(map[string]any{"aff_quota": gorm.Expr("aff_quota - ?", available), "aff_history": gorm.Expr("aff_history - ?", delta), "quota": gorm.Expr("quota + ?", walletDelta)}).Error; err != nil {
			return 0, 0, err
		}
	}
	if err := tx.Model(&row).Update("reversed_quota", target).Error; err != nil {
		return 0, 0, err
	}
	return row.InviterID, walletDelta, nil
}
