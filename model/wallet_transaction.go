package model

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

var (
	ErrWalletInsufficient = errors.New("insufficient wallet balance")
	ErrWalletConflict     = errors.New("wallet balance changed concurrently")
)

// ApplyUserWalletDeltaTx changes the personal wallet inside a domain transaction.
// The caller owns its durable reference/idempotency record in the same transaction
// and calls SyncCommittedUserWalletDelta only after a new effect commits.
func ApplyUserWalletDeltaTx(tx *gorm.DB, userID int, delta int) (before, after int, err error) {
	if tx == nil || userID <= 0 || delta > common.MaxWalletQuota || delta < -common.MaxWalletQuota {
		return 0, 0, ErrInvalidUserQuotaAdjustment
	}
	var user User
	if err := lockForUpdate(tx).Select("id", "quota").First(&user, userID).Error; err != nil {
		return 0, 0, err
	}
	if delta < 0 && user.Quota < -delta {
		return 0, 0, ErrWalletInsufficient
	}
	after, err = common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(int64(user.Quota)).Add(decimal.NewFromInt(int64(delta))))
	if err != nil {
		return 0, 0, ErrWalletQuotaLimitExceeded
	}
	if delta == 0 {
		return user.Quota, user.Quota, nil
	}
	result := tx.Model(&User{}).Where("id = ? AND quota = ?", userID, user.Quota).Update("quota", after)
	if result.Error != nil {
		return 0, 0, result.Error
	}
	if result.RowsAffected != 1 {
		return 0, 0, ErrWalletConflict
	}
	return user.Quota, after, nil
}

// SyncCommittedUserWalletDelta preserves outstanding reservations by applying
// only the committed difference. Never call it from inside an open transaction.
func SyncCommittedUserWalletDelta(userID int, delta int, operation string) {
	if delta == 0 {
		return
	}
	if err := cacheIncrUserQuota(userID, int64(delta)); err != nil {
		common.SysError(common.LogText("failed to sync wallet transaction for user %d operation=%s: %s", userID, operation, err))
	}
}
