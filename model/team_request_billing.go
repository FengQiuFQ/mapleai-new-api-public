package model

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// TeamRequestBilling stores the durable completion intent and task link. Money
// and usage remain in TeamReservation; this row only coordinates crash recovery.
type TeamRequestBilling struct {
	ID                  int    `json:"id"`
	TeamID              int    `gorm:"uniqueIndex:idx_team_billing_request;index"`
	RequestID           string `gorm:"type:varchar(128);uniqueIndex:idx_team_billing_request"`
	UserID              int
	TokenID             int
	TaskID              int64  `gorm:"index"`
	State               string `gorm:"type:varchar(16);index"`
	Actual              int
	Refund              bool
	Usage               TeamUsage               `gorm:"serializer:json;type:text"`
	Snapshot            *SubsiteBillingSnapshot `gorm:"serializer:json;type:text"`
	ConsumeLogSnapshot  string                  `json:"-" gorm:"type:text"`
	TerminalLogSnapshot string                  `json:"-" gorm:"type:text"`
}

var ErrTeamTokenQuota = errors.New("team token quota is insufficient")

// ReserveTeamRequestQuota reserves shared money and the key's quota in the same
// database transaction. A failed key hold leaves no shared-wallet reservation.
func ReserveTeamRequestQuota(teamID, userID, tokenID int, requestID string, target int) (*TeamReservation, error) {
	var record *TeamReservation
	var tokenKey string
	err := DB.Transaction(func(tx *gorm.DB) error {
		var old int
		var err error
		record, old, err = reserveTeamQuotaTx(tx, teamID, userID, tokenID, requestID, target)
		if err != nil {
			return err
		}
		var control TeamRequestBilling
		findErr := lockForUpdate(tx).Where("team_id = ? AND request_id = ?", teamID, requestID).First(&control).Error
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			if old != 0 {
				return ErrTeamConflict
			}
			control = TeamRequestBilling{TeamID: teamID, RequestID: requestID, UserID: userID, TokenID: tokenID, State: "reserved"}
			if err := tx.Create(&control).Error; err != nil {
				return err
			}
		} else if findErr != nil {
			return findErr
		} else if control.UserID != userID || control.TokenID != tokenID || control.State != "reserved" {
			return ErrTeamConflict
		}
		delta := record.Reserved - old
		if delta == 0 {
			return nil
		}
		var token Token
		if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", tokenID, userID).First(&token).Error; err != nil {
			return err
		}
		if !token.UnlimitedQuota && token.RemainQuota < delta {
			return ErrTeamTokenQuota
		}
		tokenKey = token.Key
		return tx.Model(&token).Updates(map[string]any{"remain_quota": gorm.Expr("remain_quota - ?", delta), "used_quota": gorm.Expr("used_quota + ?", delta), "accessed_time": common.GetTimestamp()}).Error
	})
	if err == nil {
		invalidateTeamBillingToken(tokenKey)
	}
	return record, err
}

func invalidateTeamBillingToken(key string) {
	if key != "" && common.RedisEnabled {
		if err := invalidateTokenCacheForMutation(key); err != nil {
			common.SysError(common.LogText("failed to invalidate token after team request billing: %s", err))
		}
	}
}

func ReleaseTeamRequestReservation(teamID, userID, tokenID int, requestID string, amount int) error {
	if !teamQuotaValid(amount) {
		return ErrTeamInput
	}
	var tokenKey string
	err := DB.Transaction(func(tx *gorm.DB) error {
		var team Team
		if err := lockForUpdate(tx).First(&team, teamID).Error; err != nil {
			return err
		}
		var record TeamReservation
		if err := lockForUpdate(tx).Where("team_id = ? AND request_id = ?", teamID, requestID).First(&record).Error; err != nil {
			return err
		}
		var control TeamRequestBilling
		if err := lockForUpdate(tx).Where("team_id = ? AND request_id = ?", teamID, requestID).First(&control).Error; err != nil {
			return err
		}
		if record.UserID != userID || record.TokenID != tokenID || record.Status != "reserved" || record.Reserved < amount || control.State != "reserved" {
			return ErrTeamConflict
		}
		var member TeamMember
		if err := lockForUpdate(tx).Where("team_id = ? AND user_id = ?", teamID, userID).First(&member).Error; err != nil {
			return err
		}
		if member.ReservedQuota < amount || team.ReservedQuota < amount || team.Quota > common.MaxWalletQuota-amount {
			return ErrTeamQuota
		}
		if err := tx.Model(&team).Updates(map[string]any{"quota": team.Quota + amount, "reserved_quota": team.ReservedQuota - amount}).Error; err != nil {
			return err
		}
		if err := tx.Model(&member).Update("reserved_quota", member.ReservedQuota-amount).Error; err != nil {
			return err
		}
		if err := tx.Model(&record).Update("reserved", record.Reserved-amount).Error; err != nil {
			return err
		}
		var token Token
		if err := tx.Unscoped().Where("id = ? AND user_id = ?", tokenID, userID).First(&token).Error; err != nil {
			return err
		}
		tokenKey = token.Key
		return tx.Unscoped().Model(&token).Updates(map[string]any{"remain_quota": gorm.Expr("remain_quota + ?", amount), "used_quota": gorm.Expr("used_quota - ?", amount)}).Error
	})
	if err == nil {
		invalidateTeamBillingToken(tokenKey)
	}
	return err
}

func queueTeamBillingIntent(teamID, userID, tokenID int, requestID string, actual int, usage TeamUsage, refund bool, snapshot *SubsiteBillingSnapshot, taskID int64, logs ...*Log) error {
	if !teamQuotaValid(actual) || usage.InputTokens < 0 || usage.OutputTokens < 0 || usage.CacheTokens < 0 || refund && (actual != 0 || usage != (TeamUsage{})) {
		return ErrTeamInput
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var team Team
		if err := lockForUpdate(tx).First(&team, teamID).Error; err != nil {
			return err
		}
		var control TeamRequestBilling
		if err := lockForUpdate(tx).Where("team_id = ? AND request_id = ?", teamID, requestID).First(&control).Error; err != nil {
			return err
		}
		if control.UserID != userID || control.TokenID != tokenID {
			return ErrTeamForbidden
		}
		if taskID != 0 && control.TaskID != 0 && control.TaskID != taskID {
			return ErrTeamConflict
		}
		if len(logs) > 0 {
			if control.State == "done" && control.ConsumeLogSnapshot == "" {
				return ErrTeamConflict
			}
			siteID := 0
			if snapshot != nil {
				siteID = snapshot.SiteID
			}
			encoded, err := prepareFundingUsageSnapshot(control.ConsumeLogSnapshot, logs[0], teamUsageEvent(teamID, requestID, "consume"), userID, tokenID, siteID)
			if err != nil {
				return err
			}
			control.ConsumeLogSnapshot = encoded
		}
		if control.State != "reserved" {
			if control.Actual != actual || control.Usage != usage || control.Refund != refund || !reflect.DeepEqual(control.Snapshot, snapshot) {
				return ErrTeamConflict
			}
			return nil
		}
		control.State, control.Actual, control.Usage, control.Refund, control.Snapshot = "pending", actual, usage, refund, snapshot
		if taskID != 0 {
			control.TaskID = taskID
		}
		return tx.Save(&control).Error
	})
}

// FinishTeamRequestQuota first durably records the terminal intent, then applies
// money, key quota and commission together. The pending intent survives failure.
func FinishTeamRequestQuota(teamID, userID, tokenID int, requestID string, actual int, usage TeamUsage, refund bool, snapshot *SubsiteBillingSnapshot, logs ...*Log) (bool, error) {
	if err := queueTeamBillingIntent(teamID, userID, tokenID, requestID, actual, usage, refund, snapshot, 0, logs...); err != nil {
		return false, err
	}
	return applyTeamBillingIntent(teamID, requestID, nil)
}

func applyTeamBillingIntent(teamID int, requestID string, task *Task) (replay bool, err error) {
	var tokenKey string
	err = DB.Transaction(func(tx *gorm.DB) error {
		var team Team
		if err := lockForUpdate(tx).First(&team, teamID).Error; err != nil {
			return err
		}
		var control TeamRequestBilling
		if err := lockForUpdate(tx).Where("team_id = ? AND request_id = ?", teamID, requestID).First(&control).Error; err != nil {
			return err
		}
		if control.State == "done" {
			replay = true
			return nil
		}
		if control.State != "pending" {
			return ErrTeamConflict
		}
		var record TeamReservation
		if err := lockForUpdate(tx).Where("team_id = ? AND request_id = ?", teamID, requestID).First(&record).Error; err != nil {
			return err
		}
		if terminalReplay, err := finishTeamQuotaTx(tx, teamID, control.UserID, control.TokenID, requestID, control.Actual, control.Usage, control.Refund, control.Snapshot); err != nil {
			return err
		} else if terminalReplay {
			// Atomic requests finish their control and money receipt together.
			// A receipt completed through the legacy money-only API has no
			// evidence of its token effect, so never infer another adjustment.
			return ErrTeamConflict
		}
		var token Token
		findErr := tx.Unscoped().Where("id = ? AND user_id = ?", control.TokenID, control.UserID).First(&token).Error
		if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}
		delta := control.Actual - record.Reserved
		if token.Id > 0 && delta != 0 {
			if err := tx.Unscoped().Model(&token).Updates(map[string]any{"remain_quota": gorm.Expr("remain_quota - ?", delta), "used_quota": gorm.Expr("used_quota + ?", delta), "accessed_time": common.GetTimestamp()}).Error; err != nil {
				return err
			}
			tokenKey = token.Key
		}
		if err := RecordTokenAdmissionCharge(tx, control.TokenID, int64(control.Actual), fmt.Sprintf("team:%d:%s:settle", teamID, requestID)); err != nil {
			return err
		}
		if task != nil {
			var stored Task
			if err := lockForUpdate(tx).First(&stored, task.ID).Error; err != nil {
				return err
			}
			if stored.UserId != control.UserID || stored.PrivateData.TeamID != teamID || stored.PrivateData.TeamRequestID != requestID || stored.PrivateData.TokenId != control.TokenID || control.TaskID != 0 && control.TaskID != task.ID {
				return ErrTeamConflict
			}
			if err := tx.Model(&stored).Update("quota", control.Actual).Error; err != nil {
				return err
			}
			control.TaskID = task.ID
		}
		control.State = "done"
		if control.TaskID != 0 {
			if err := enqueueTerminalFundingUsageTx(tx, teamUsageEvent(teamID, requestID, "terminal"), control.TerminalLogSnapshot, control.Actual-record.Reserved); err != nil {
				return err
			}
		} else if !control.Refund {
			if err := enqueueFundingUsageTx(tx, teamUsageEvent(teamID, requestID, "consume"), control.ConsumeLogSnapshot, control.Actual); err != nil {
				return err
			}
		}
		return tx.Save(&control).Error
	})
	if err == nil {
		invalidateTeamBillingToken(tokenKey)
	}
	return replay, err
}

// RecoverTeamRequestBilling retries only persisted completion intents. A held
// request with an unknown delivery outcome is never guessed to be refundable.
func RecoverTeamRequestBilling(ctx context.Context, limit int) error {
	var pending []TeamRequestBilling
	if err := DB.WithContext(ctx).Where("state = ?", "pending").Order("id").Limit(min(max(limit, 1), 1000)).Find(&pending).Error; err != nil {
		return err
	}
	var firstErr error
	for _, record := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		var task *Task
		if record.TaskID > 0 {
			task = &Task{}
			if err := DB.WithContext(ctx).First(task, record.TaskID).Error; err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
		}
		if _, err := applyTeamBillingIntent(record.TeamID, record.RequestID, task); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
