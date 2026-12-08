package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrWalletRequestInput    = errors.New("invalid wallet request")
	ErrWalletRequestConflict = errors.New("wallet request conflicts with its durable receipt")
	ErrWalletTokenQuota      = errors.New("token quota insufficient")
)

const (
	WalletRequestReserved = "reserved"
	WalletRequestPending  = "pending"
	WalletRequestSettled  = "settled"
	WalletRequestRefunded = "refunded"
)

// WalletRequest durably records authorization and the exact finalization intent.
// Restart recovery retries a known result rather than guessing a refund.
type WalletRequest struct {
	ID                  int64      `json:"id"`
	RequestID           string     `json:"request_id" gorm:"type:varchar(128);uniqueIndex;not null"`
	UserID              int        `json:"user_id" gorm:"index;not null"`
	TokenID             int        `json:"token_id" gorm:"index"`
	SubsiteID           int        `json:"subsite_id" gorm:"index"`
	Source              string     `json:"source" gorm:"type:varchar(16)"`
	Snapshot            string     `json:"-" gorm:"type:text"`
	SnapshotHash        string     `json:"-" gorm:"type:varchar(64)"`
	Status              string     `json:"status" gorm:"type:varchar(16);index"`
	Reserved            int        `json:"reserved" gorm:"type:bigint"`
	Actual              int        `json:"actual" gorm:"type:bigint"`
	Charged             int        `json:"charged" gorm:"type:bigint"`
	Refund              bool       `json:"refund"`
	TaskID              int64      `json:"task_id" gorm:"index"`
	Version             int64      `json:"version"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at" gorm:"index"`
	CompletedAt         *time.Time `json:"completed_at,omitempty"`
	ConsumeLogSnapshot  string     `json:"-" gorm:"type:text"`
	TerminalLogSnapshot string     `json:"-" gorm:"type:text"`
}

type WalletRequestIdentity struct {
	UserID    int
	TokenID   int
	RequestID string
	Snapshot  *SubsiteBillingSnapshot
}

func WalletRequestMigrationModels() []any {
	return []any{&WalletRequest{}, &SubsiteBonusWallet{}, &SubsiteBonusLedger{}}
}

func walletRequestFacts(identity WalletRequestIdentity) (siteID int, source, snapshot, hash string, err error) {
	if identity.UserID <= 0 || identity.TokenID < 0 || strings.TrimSpace(identity.RequestID) == "" || len(identity.RequestID) > 128 || identity.RequestID != strings.TrimSpace(identity.RequestID) {
		err = ErrWalletRequestInput
		return
	}
	source = "personal"
	if identity.Snapshot != nil {
		s := identity.Snapshot
		if s.SiteID <= 0 || s.UserID != identity.UserID || s.FundingSource != "personal" && s.FundingSource != "bonus" {
			err = ErrWalletRequestInput
			return
		}
		siteID, source = s.SiteID, s.FundingSource
	}
	raw, encodeErr := common.Marshal(identity.Snapshot)
	if encodeErr != nil {
		err = encodeErr
		return
	}
	sum := sha256.Sum256(raw)
	return siteID, source, string(raw), hex.EncodeToString(sum[:]), nil
}

func walletRequestIdentity(row *WalletRequest) (WalletRequestIdentity, error) {
	identity := WalletRequestIdentity{UserID: row.UserID, TokenID: row.TokenID, RequestID: row.RequestID}
	if row.Snapshot != "null" && row.Snapshot != "" {
		var snapshot SubsiteBillingSnapshot
		if common.UnmarshalJsonStr(row.Snapshot, &snapshot) != nil {
			return identity, ErrWalletRequestConflict
		}
		identity.Snapshot = &snapshot
	}
	return identity, nil
}

// Lock order agrees with subsite transfers: site, user, request, bonus/token.
func lockWalletRequestTx(tx *gorm.DB, identity WalletRequestIdentity, create bool) (*WalletRequest, *User, error) {
	siteID, source, snapshot, digest, err := walletRequestFacts(identity)
	if err != nil {
		return nil, nil, err
	}
	if siteID > 0 {
		var site Subsite
		if err := lockForUpdate(tx).First(&site, siteID).Error; err != nil {
			return nil, nil, err
		}
		if create && site.Status != SubsiteActive {
			return nil, nil, ErrSubsiteInactive
		}
	}
	var user User
	if err := lockForUpdate(tx.Unscoped()).First(&user, identity.UserID).Error; err != nil {
		return nil, nil, err
	}
	if user.SubsiteID != siteID || create && (user.Status != common.UserStatusEnabled || user.DeletedAt.Valid) {
		return nil, nil, ErrWalletRequestConflict
	}
	if create {
		initial := WalletRequest{RequestID: identity.RequestID, UserID: identity.UserID, TokenID: identity.TokenID, SubsiteID: siteID, Source: source, Snapshot: snapshot, SnapshotHash: digest, Status: WalletRequestReserved}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&initial).Error; err != nil {
			return nil, nil, err
		}
	}
	var row WalletRequest
	if err := lockForUpdate(tx).Where("request_id = ?", identity.RequestID).First(&row).Error; err != nil {
		return nil, nil, err
	}
	if row.UserID != identity.UserID || row.TokenID != identity.TokenID || row.SubsiteID != siteID || row.Source != source || row.SnapshotHash != digest {
		return nil, nil, ErrWalletRequestConflict
	}
	return &row, &user, nil
}

func walletSignedDelta(before, delta int) (int, error) {
	if delta > common.MaxWalletQuota || delta < -common.MaxWalletQuota || delta > 0 && before > common.MaxWalletQuota-delta || delta < 0 && before < -common.MaxWalletQuota-delta {
		return 0, ErrWalletQuotaLimitExceeded
	}
	return before + delta, nil
}

func applyWalletRequestUserDeltaTx(tx *gorm.DB, user *User, delta int, reserve bool) error {
	if delta == 0 {
		return nil
	}
	if reserve && delta < 0 && user.Quota < -delta {
		return ErrWalletInsufficient
	}
	after, err := walletSignedDelta(user.Quota, delta)
	if err != nil {
		return err
	}
	result := tx.Unscoped().Model(&User{}).Where("id = ? AND quota = ?", user.Id, user.Quota).Update("quota", after)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrWalletConflict
	}
	user.Quota = after
	return nil
}

func applyWalletRequestTokenDeltaTx(tx *gorm.DB, row *WalletRequest, delta int, reserve bool) (string, error) {
	if row.TokenID == 0 || delta == 0 && !reserve {
		return "", nil
	}
	var token Token
	err := lockForUpdate(tx.Unscoped()).Where("id = ? AND user_id = ? AND subsite_id = ?", row.TokenID, row.UserID, row.SubsiteID).First(&token).Error
	if errors.Is(err, gorm.ErrRecordNotFound) && !reserve {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if reserve && (token.TeamID != 0 || token.DeletedAt.Valid || token.Status != common.TokenStatusEnabled || token.ExpiredTime != -1 && token.ExpiredTime < common.GetTimestamp() || !token.UnlimitedQuota && token.RemainQuota < delta) {
		return "", ErrWalletTokenQuota
	}
	remain, err := walletSignedDelta(token.RemainQuota, -delta)
	if err != nil {
		return "", err
	}
	used, err := walletSignedDelta(token.UsedQuota, delta)
	if err != nil {
		return "", err
	}
	if used < 0 {
		return "", ErrWalletRequestConflict
	}
	err = tx.Unscoped().Model(&Token{}).Where("id = ?", token.Id).Updates(map[string]any{"remain_quota": remain, "used_quota": used, "accessed_time": common.GetTimestamp()}).Error
	return token.Key, err
}

func syncWalletRequestEffects(row *WalletRequest, cashDelta int, tokenKey string) {
	if cashDelta != 0 {
		SyncCommittedUserWalletDelta(row.UserID, cashDelta, "wallet_request")
	}
	if tokenKey != "" && common.RedisEnabled {
		if err := invalidateTokenCacheForMutation(tokenKey); err != nil {
			common.SysError(common.LogText("failed to sync durable wallet token: %s", err))
		}
	}
}

func walletBonusMovementTx(tx *gorm.DB, row *WalletRequest, wallet *SubsiteBonusWallet, delta int, action string) error {
	after, err := walletSignedDelta(wallet.Balance, delta)
	if err != nil {
		return err
	}
	if after < 0 {
		return ErrWalletInsufficient
	}
	ref := fmt.Sprintf("wallet:%d:%d", row.ID, row.Version+1)
	entry := SubsiteBonusLedger{SubsiteID: row.SubsiteID, UserID: row.UserID, Reference: ref, Action: action, Delta: delta, BalanceBefore: wallet.Balance, BalanceAfter: after}
	if err := tx.Create(&entry).Error; err != nil {
		return err
	}
	wallet.Balance = after
	return tx.Model(wallet).Update("balance", after).Error
}

// ReserveWalletRequest takes a cumulative target. Reconstructing an adapter or
// replaying an authorization cannot debit the same hold twice.
func ReserveWalletRequest(identity WalletRequestIdentity, target int, allowDebt ...bool) (*WalletRequest, error) {
	if target < 0 || target > common.MaxWalletQuota {
		return nil, ErrWalletRequestInput
	}
	var receipt *WalletRequest
	var cashDelta int
	var tokenKey string
	err := DB.Transaction(func(tx *gorm.DB) error {
		row, user, err := lockWalletRequestTx(tx, identity, true)
		if err != nil {
			return err
		}
		receipt = row
		if row.Status != WalletRequestReserved || row.TaskID != 0 {
			return ErrWalletRequestConflict
		}
		if target <= row.Reserved {
			tokenKey, err = applyWalletRequestTokenDeltaTx(tx, row, 0, true)
			return err
		}
		if row.SubsiteID > 0 {
			var policy SubsiteUserPolicy
			policyErr := tx.Where("subsite_id = ? AND user_id = ?", row.SubsiteID, row.UserID).First(&policy).Error
			if policyErr != nil && !errors.Is(policyErr, gorm.ErrRecordNotFound) {
				return policyErr
			}
			if policy.BalanceDisabled {
				return ErrSubsiteForbidden
			}
		}
		delta := target - row.Reserved
		if row.Source == "bonus" {
			wallet, err := lockSubsiteBonusWallet(tx, row.SubsiteID, row.UserID)
			if err != nil {
				return err
			}
			if err := walletBonusMovementTx(tx, row, wallet, -delta, "reserve"); err != nil {
				return err
			}
		} else {
			debtAllowed := len(allowDebt) > 0 && allowDebt[0]
			if err := applyWalletRequestUserDeltaTx(tx, user, -delta, !debtAllowed); err != nil {
				return err
			}
			cashDelta = -delta
		}
		tokenKey, err = applyWalletRequestTokenDeltaTx(tx, row, delta, true)
		if err != nil {
			return err
		}
		row.Reserved, row.Version = target, row.Version+1
		return tx.Save(row).Error
	})
	if err == nil {
		syncWalletRequestEffects(receipt, cashDelta, tokenKey)
	}
	return receipt, err
}

func ReleaseWalletRequestReservation(identity WalletRequestIdentity, expected, amount int) error {
	if amount < 0 || expected < amount {
		return ErrWalletRequestInput
	}
	var receipt *WalletRequest
	var cashDelta int
	var tokenKey string
	err := DB.Transaction(func(tx *gorm.DB) error {
		row, user, err := lockWalletRequestTx(tx, identity, false)
		if err != nil {
			return err
		}
		receipt = row
		if row.Status != WalletRequestReserved || row.TaskID != 0 {
			return ErrWalletRequestConflict
		}
		if row.Reserved == expected-amount {
			return nil
		}
		if row.Reserved != expected {
			return ErrWalletRequestConflict
		}
		if row.Source == "bonus" {
			wallet, err := lockSubsiteBonusWallet(tx, row.SubsiteID, row.UserID)
			if err != nil {
				return err
			}
			if err := walletBonusMovementTx(tx, row, wallet, amount, "release"); err != nil {
				return err
			}
		} else {
			if err := applyWalletRequestUserDeltaTx(tx, user, amount, false); err != nil {
				return err
			}
			cashDelta = amount
		}
		tokenKey, err = applyWalletRequestTokenDeltaTx(tx, row, -amount, false)
		if err != nil {
			return err
		}
		row.Reserved, row.Version = expected-amount, row.Version+1
		return tx.Save(row).Error
	})
	if err == nil {
		syncWalletRequestEffects(receipt, cashDelta, tokenKey)
	}
	return err
}

func UpdateWalletRequestPricing(identity WalletRequestIdentity, snapshot *SubsiteBillingSnapshot) error {
	next := identity
	next.Snapshot = snapshot
	_, source, encoded, digest, err := walletRequestFacts(next)
	if err != nil {
		return err
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		row, _, err := lockWalletRequestTx(tx, identity, false)
		if err != nil {
			return err
		}
		if row.Status != WalletRequestReserved || row.TaskID != 0 || row.Source != source || snapshot == nil && row.SubsiteID != 0 || snapshot != nil && snapshot.SiteID != row.SubsiteID {
			return ErrWalletRequestConflict
		}
		return tx.Model(row).Updates(map[string]any{"snapshot": encoded, "snapshot_hash": digest}).Error
	})
}

// PrepareWalletRequestFinalization writes the exact outcome before applying it.
// A conflicting replay never overwrites the first durable intent.
func PrepareWalletRequestFinalization(identity WalletRequestIdentity, actual int, refund bool, logs ...*Log) error {
	if actual < 0 || actual > common.MaxWalletQuota || refund && actual != 0 {
		return ErrWalletRequestInput
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		row, _, err := lockWalletRequestTx(tx, identity, false)
		if err != nil {
			return err
		}
		encoded := row.ConsumeLogSnapshot
		if len(logs) > 0 {
			if row.Status != WalletRequestReserved && row.Status != WalletRequestPending && encoded == "" {
				return ErrWalletRequestConflict
			}
			encoded, err = prepareFundingUsageSnapshot(encoded, logs[0], walletUsageEvent(row.RequestID, "consume"), row.UserID, row.TokenID, row.SubsiteID)
			if err != nil {
				return err
			}
		}
		if row.Status != WalletRequestReserved {
			if row.Actual == actual && row.Refund == refund {
				return nil
			}
			return ErrWalletRequestConflict
		}
		return tx.Model(row).Updates(map[string]any{"status": WalletRequestPending, "actual": actual, "refund": refund, "consume_log_snapshot": encoded}).Error
	})
}

func walletRequestCommissionRef(requestID string) string {
	sum := sha256.Sum256([]byte(requestID))
	return "wallet:" + hex.EncodeToString(sum[:])
}

func ApplyWalletRequestFinalization(ctx context.Context, requestID string) (receipt *WalletRequest, replay bool, err error) {
	var observed WalletRequest
	if err = DB.WithContext(ctx).Where("request_id = ?", requestID).First(&observed).Error; err != nil {
		return nil, false, err
	}
	identity, err := walletRequestIdentity(&observed)
	if err != nil {
		return nil, false, err
	}
	var cashDelta int
	var tokenKey string
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, user, err := lockWalletRequestTx(tx, identity, false)
		if err != nil {
			return err
		}
		receipt = row
		if row.Status == WalletRequestSettled || row.Status == WalletRequestRefunded {
			replay = true
			return nil
		}
		if row.Status != WalletRequestPending {
			return ErrWalletRequestConflict
		}
		charged := row.Actual
		if row.Source == "bonus" {
			wallet, err := lockSubsiteBonusWallet(tx, row.SubsiteID, row.UserID)
			if err != nil {
				return err
			}
			charged = min(row.Actual, wallet.Balance+row.Reserved)
			if wallet.TotalConsumed > common.MaxWalletQuota-charged {
				return ErrWalletQuotaLimitExceeded
			}
			action := "consume"
			if row.Refund {
				action = "refund"
			} else if charged < row.Actual {
				action = "clamp_consume"
			}
			if err := walletBonusMovementTx(tx, row, wallet, row.Reserved-charged, action); err != nil {
				return err
			}
			if err := tx.Model(wallet).Update("total_consumed", wallet.TotalConsumed+charged).Error; err != nil {
				return err
			}
		} else {
			cashDelta = row.Reserved - charged
			if err := applyWalletRequestUserDeltaTx(tx, user, cashDelta, false); err != nil {
				return err
			}
		}
		tokenKey, err = applyWalletRequestTokenDeltaTx(tx, row, row.Actual-row.Reserved, false)
		if err != nil {
			return err
		}
		if err := RecordTokenAdmissionCharge(tx, row.TokenID, int64(row.Actual), walletRequestCommissionRef(row.RequestID)+":settle"); err != nil {
			return err
		}
		if row.TaskID != 0 {
			var task Task
			if err := lockForUpdate(tx).First(&task, row.TaskID).Error; err != nil {
				return err
			}
			if task.UserId != row.UserID || task.PrivateData.TokenId != row.TokenID || task.PrivateData.WalletRequestID != row.RequestID || task.PrivateData.BillingSource != "wallet" && task.PrivateData.BillingSource != "bonus" {
				return ErrWalletRequestConflict
			}
			if err := tx.Model(&task).Update("quota", row.Actual).Error; err != nil {
				return err
			}
		}
		if _, err := SettleSubsiteBilledCommissionTx(tx, identity.Snapshot, walletRequestCommissionRef(row.RequestID), row.Actual); err != nil {
			return err
		}
		row.Status, row.Charged, row.Version = WalletRequestSettled, charged, row.Version+1
		if row.Refund {
			row.Status = WalletRequestRefunded
		}
		now := time.Now().UTC()
		row.CompletedAt = &now
		if row.TaskID != 0 {
			if err := enqueueTerminalFundingUsageTx(tx, walletUsageEvent(row.RequestID, "terminal"), row.TerminalLogSnapshot, charged-row.Reserved); err != nil {
				return err
			}
		} else if !row.Refund {
			if err := enqueueFundingUsageTx(tx, walletUsageEvent(row.RequestID, "consume"), row.ConsumeLogSnapshot, charged); err != nil {
				return err
			}
		}
		return tx.Save(row).Error
	})
	if err == nil && !replay {
		syncWalletRequestEffects(receipt, cashDelta, tokenKey)
	}
	return receipt, replay, err
}

func FinalizeWalletRequest(identity WalletRequestIdentity, actual int, refund bool, logs ...*Log) (*WalletRequest, bool, error) {
	if err := PrepareWalletRequestFinalization(identity, actual, refund, logs...); err != nil {
		return nil, false, err
	}
	return ApplyWalletRequestFinalization(context.Background(), identity.RequestID)
}

func HandoffWalletRequestTask(identity WalletRequestIdentity, taskID int64) error {
	if taskID <= 0 {
		return ErrWalletRequestInput
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		row, _, err := lockWalletRequestTx(tx, identity, false)
		if err != nil {
			return err
		}
		if row.Status != WalletRequestReserved || row.TaskID != 0 && row.TaskID != taskID {
			return ErrWalletRequestConflict
		}
		var task Task
		if err := tx.First(&task, taskID).Error; err != nil {
			return err
		}
		if task.UserId != row.UserID || task.PrivateData.TokenId != row.TokenID || task.PrivateData.WalletRequestID != row.RequestID || task.PrivateData.BillingSource != "wallet" && task.PrivateData.BillingSource != "bonus" {
			return ErrWalletRequestConflict
		}
		return tx.Model(row).Update("task_id", taskID).Error
	})
}

func FinishWalletTaskQuota(task *Task, actual int, refund bool) (delta int, replay bool, err error) {
	if task == nil || task.ID <= 0 || task.PrivateData.WalletRequestID == "" {
		return 0, false, ErrWalletRequestInput
	}
	var row WalletRequest
	if err := DB.Where("request_id = ? AND task_id = ? AND user_id = ? AND token_id = ?", task.PrivateData.WalletRequestID, task.ID, task.UserId, task.PrivateData.TokenId).First(&row).Error; err != nil {
		return 0, false, err
	}
	identity, err := walletRequestIdentity(&row)
	if err != nil {
		return 0, false, err
	}
	var before Task
	if err := DB.First(&before, task.ID).Error; err != nil {
		return 0, false, err
	}
	_, replay, err = FinalizeWalletRequest(identity, actual, refund)
	if err == nil {
		if !replay {
			delta = actual - before.Quota
		}
		task.Quota = actual
	}
	return delta, replay, err
}
