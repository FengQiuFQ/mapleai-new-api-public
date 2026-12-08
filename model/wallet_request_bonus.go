package model

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SubsiteBonusWallet is non-cash credit. It never changes User.Quota or the
// commission liability and has no withdrawal or cash conversion path.
type SubsiteBonusWallet struct {
	SubsiteID     int       `json:"subsite_id" gorm:"primaryKey;autoIncrement:false"`
	UserID        int       `json:"user_id" gorm:"primaryKey;autoIncrement:false"`
	Balance       int       `json:"balance" gorm:"type:bigint"`
	TotalRedeemed int       `json:"total_redeemed" gorm:"type:bigint"`
	TotalConsumed int       `json:"total_consumed" gorm:"type:bigint"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type SubsiteBonusLedger struct {
	ID            int64     `json:"id"`
	SubsiteID     int       `json:"subsite_id" gorm:"uniqueIndex:ux_bonus_wallet_reference;index"`
	UserID        int       `json:"user_id" gorm:"uniqueIndex:ux_bonus_wallet_reference;index"`
	Reference     string    `json:"reference" gorm:"type:varchar(128);uniqueIndex:ux_bonus_wallet_reference"`
	Action        string    `json:"action" gorm:"type:varchar(24)"`
	Delta         int       `json:"delta" gorm:"type:bigint"`
	BalanceBefore int       `json:"balance_before" gorm:"type:bigint"`
	BalanceAfter  int       `json:"balance_after" gorm:"type:bigint"`
	CreatedAt     time.Time `json:"created_at" gorm:"index"`
}

func GetSubsiteBonusWallet(ctx context.Context, siteID, userID int) (*SubsiteBonusWallet, error) {
	if siteID <= 0 || userID <= 0 {
		return nil, ErrWalletRequestInput
	}
	var row SubsiteBonusWallet
	err := DB.WithContext(ctx).Where("subsite_id = ? AND user_id = ?", siteID, userID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &SubsiteBonusWallet{SubsiteID: siteID, UserID: userID}, nil
	}
	return &row, err
}

func lockSubsiteBonusWallet(tx *gorm.DB, siteID, userID int) (*SubsiteBonusWallet, error) {
	initial := SubsiteBonusWallet{SubsiteID: siteID, UserID: userID}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&initial).Error; err != nil {
		return nil, err
	}
	var row SubsiteBonusWallet
	if err := lockForUpdate(tx).Where("subsite_id = ? AND user_id = ?", siteID, userID).First(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// AdjustSubsiteBonusTx participates in the caller's redeem/clawback transaction.
// The caller owns administrator/code authorization; this seam enforces the
// immutable tenant/user identity, non-cash bounds and exact-reference replay.
func AdjustSubsiteBonusTx(tx *gorm.DB, siteID, userID int, ref, action string, delta int) (before, after int, replay bool, err error) {
	if tx == nil || siteID <= 0 || userID <= 0 || strings.TrimSpace(ref) == "" || len(ref) > 128 || delta > common.MaxWalletQuota || delta < -common.MaxWalletQuota {
		return 0, 0, false, ErrWalletRequestInput
	}
	if action != "redeem" && action != "adjust" && action != "clawback" || action == "redeem" && delta <= 0 || action == "clawback" && delta > 0 {
		return 0, 0, false, ErrWalletRequestInput
	}
	var site Subsite
	if err := lockForUpdate(tx).First(&site, siteID).Error; err != nil {
		return 0, 0, false, err
	}
	if _, err := RequireSubsiteUser(tx, siteID, userID); err != nil {
		return 0, 0, false, err
	}
	wallet, err := lockSubsiteBonusWallet(tx, siteID, userID)
	if err != nil {
		return 0, 0, false, err
	}
	var prior SubsiteBonusLedger
	err = tx.Where("subsite_id = ? AND user_id = ? AND reference = ?", siteID, userID, ref).First(&prior).Error
	if err == nil {
		if prior.Action != action || prior.Delta != delta {
			return 0, 0, false, ErrWalletRequestConflict
		}
		return prior.BalanceBefore, prior.BalanceAfter, true, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, 0, false, err
	}
	before, after = wallet.Balance, wallet.Balance+delta
	if after < 0 {
		return 0, 0, false, ErrWalletInsufficient
	}
	if after > common.MaxWalletQuota || action == "redeem" && wallet.TotalRedeemed > common.MaxWalletQuota-delta {
		return 0, 0, false, ErrWalletQuotaLimitExceeded
	}
	updates := map[string]any{"balance": after}
	if action == "redeem" {
		updates["total_redeemed"] = wallet.TotalRedeemed + delta
	}
	if err := tx.Model(wallet).Updates(updates).Error; err != nil {
		return 0, 0, false, err
	}
	err = tx.Create(&SubsiteBonusLedger{SubsiteID: siteID, UserID: userID, Reference: ref, Action: action, Delta: delta, BalanceBefore: before, BalanceAfter: after}).Error
	return before, after, false, err
}
