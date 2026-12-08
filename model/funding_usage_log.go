package model

import (
	"fmt"

	"gorm.io/gorm"
)

// Usage facts are frozen before the financial intent. A nil log records that
// logging was disabled for this event, rather than re-reading that option on
// recovery. JSON retains the private tenant identifier through the outbox codec.
func prepareFundingUsageSnapshot(previous string, log *Log, event string, userID, tokenID, siteID int) (string, error) {
	if log == nil {
		if previous != "" && previous != "null" {
			return "", ErrUsageLogConflict
		}
		return "null", nil
	}
	if log.UserId != userID || log.TokenId != tokenID || log.SubsiteID != siteID {
		return "", ErrUsageLogConflict
	}
	copy := *log
	if previous != "" && previous != "null" {
		old, err := decodeUsageLogIntent([]byte(previous))
		if err != nil {
			return "", err
		}
		// A retry reuses the original event time; all other immutable facts
		// must still match the already prepared financial event.
		copy.CreatedAt = old.CreatedAt
		copy.quotaData = old.quotaData
	}
	_, _, encoded, err := usageLogIdentity(event, &copy)
	if err != nil {
		return "", err
	}
	if previous != "" && previous != string(encoded) {
		return "", ErrUsageLogConflict
	}
	return string(encoded), nil
}

func enqueueFundingUsageTx(tx *gorm.DB, event, snapshot string, quota int) error {
	if snapshot == "" || snapshot == "null" {
		return nil
	}
	log, err := decodeUsageLogIntent([]byte(snapshot))
	if err != nil {
		return err
	}
	log.Quota = quota
	return EnqueueUsageLogWithTx(tx, event, log)
}

func teamUsageEvent(teamID int, requestID, phase string) string {
	return fmt.Sprintf("team:%d:%s:%s", teamID, requestID, phase)
}
func walletUsageEvent(requestID, phase string) string {
	return walletRequestCommissionRef(requestID) + ":" + phase
}
func subscriptionUsageEvent(requestID, phase string) string {
	return "subscription:" + requestID + ":" + phase
}

func PrepareTeamRequestConsumeLog(teamID, userID, tokenID int, requestID string, log *Log) error {
	return prepareTeamUsageLog(teamID, userID, tokenID, requestID, 0, log)
}

func prepareTeamUsageLog(teamID, userID, tokenID int, requestID string, taskID int64, log *Log) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var row TeamRequestBilling
		if err := lockForUpdate(tx).Where("team_id = ? AND request_id = ?", teamID, requestID).First(&row).Error; err != nil {
			return err
		}
		if row.UserID != userID || row.TokenID != tokenID || taskID != 0 && row.TaskID != taskID {
			return ErrTeamConflict
		}
		if taskID != 0 && row.State == "done" {
			return nil
		}
		phase, column, previous := "consume", "consume_log_snapshot", row.ConsumeLogSnapshot
		if taskID != 0 {
			phase, column, previous = "terminal", "terminal_log_snapshot", row.TerminalLogSnapshot
		}
		if row.State == "done" && previous == "" {
			return ErrTeamConflict
		}
		var user User
		if err := tx.Select("id", "subsite_id").First(&user, userID).Error; err != nil {
			return err
		}
		siteID := user.SubsiteID
		if row.Snapshot != nil && row.Snapshot.SiteID != siteID {
			return ErrTeamConflict
		}
		encoded, err := prepareFundingUsageSnapshot(previous, log, teamUsageEvent(teamID, requestID, phase), userID, tokenID, siteID)
		if err != nil {
			return err
		}
		return tx.Model(&row).Update(column, encoded).Error
	})
}

func PrepareWalletRequestConsumeLog(identity WalletRequestIdentity, log *Log) error {
	return prepareWalletUsageLog(identity, 0, log)
}

func prepareWalletUsageLog(identity WalletRequestIdentity, taskID int64, log *Log) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		row, _, err := lockWalletRequestTx(tx, identity, false)
		if err != nil {
			return err
		}
		if taskID != 0 && row.TaskID != taskID {
			return ErrWalletRequestConflict
		}
		if taskID != 0 && (row.Status == WalletRequestSettled || row.Status == WalletRequestRefunded) {
			return nil
		}
		phase, column, previous := "consume", "consume_log_snapshot", row.ConsumeLogSnapshot
		if taskID != 0 {
			phase, column, previous = "terminal", "terminal_log_snapshot", row.TerminalLogSnapshot
		}
		if row.Status != WalletRequestReserved && row.Status != WalletRequestPending && previous == "" {
			return ErrWalletRequestConflict
		}
		encoded, err := prepareFundingUsageSnapshot(previous, log, walletUsageEvent(row.RequestID, phase), row.UserID, row.TokenID, row.SubsiteID)
		if err != nil {
			return err
		}
		return tx.Model(row).Update(column, encoded).Error
	})
}

func PrepareSubscriptionRequestConsumeLog(identity SubscriptionRequestIdentity, log *Log) error {
	return prepareSubscriptionUsageLog(identity, 0, log)
}

func prepareSubscriptionUsageLog(identity SubscriptionRequestIdentity, taskID int64, log *Log) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var row SubscriptionPreConsumeRecord
		if err := lockForUpdate(tx).Where("request_id = ?", identity.RequestID).First(&row).Error; err != nil {
			return err
		}
		if !subscriptionRequestMatches(&row, identity) || taskID != 0 && row.TaskId != taskID {
			return ErrSubscriptionRequestConflict
		}
		if taskID != 0 && (row.Status == "settled" || row.Status == "refunded") {
			return nil
		}
		phase, column, previous := "consume", "consume_log_snapshot", row.ConsumeLogSnapshot
		if taskID != 0 {
			phase, column, previous = "terminal", "terminal_log_snapshot", row.TerminalLogSnapshot
		}
		if row.Status != "consumed" && row.Status != "pending" && previous == "" {
			return ErrSubscriptionRequestConflict
		}
		var user User
		if err := tx.Select("id", "subsite_id").First(&user, row.UserId).Error; err != nil {
			return err
		}
		encoded, err := prepareFundingUsageSnapshot(previous, log, subscriptionUsageEvent(row.RequestId, phase), row.UserId, row.TokenId, user.SubsiteID)
		if err != nil {
			return err
		}
		return tx.Model(&row).Update(column, encoded).Error
	})
}

func PrepareTeamTaskTerminalLog(task *Task, log *Log) error {
	if task == nil || task.ID <= 0 {
		return ErrTeamInput
	}
	return prepareTeamUsageLog(task.PrivateData.TeamID, task.UserId, task.PrivateData.TokenId, task.PrivateData.TeamRequestID, task.ID, log)
}

func PrepareWalletTaskTerminalLog(task *Task, log *Log) error {
	if task == nil || task.ID <= 0 {
		return ErrWalletRequestInput
	}
	return prepareWalletUsageLog(walletTaskIdentity(task), task.ID, log)
}

func PrepareSubscriptionTaskTerminalLog(task *Task, log *Log) error {
	if task == nil || task.ID <= 0 {
		return ErrSubscriptionRequestConflict
	}
	var row SubscriptionPreConsumeRecord
	if err := DB.Where("request_id = ? AND task_id = ?", task.PrivateData.SubscriptionRequestID, task.ID).First(&row).Error; err != nil {
		return err
	}
	return prepareSubscriptionUsageLog(SubscriptionRequestIdentity{RequestID: row.RequestId, UserID: task.UserId, TokenID: task.PrivateData.TokenId, Group: row.GroupName, Model: row.ModelName}, task.ID, log)
}

func terminalUsageQuota(delta int) int {
	if delta < 0 {
		return -delta
	}
	return delta
}

func enqueueTerminalFundingUsageTx(tx *gorm.DB, event, snapshot string, delta int) error {
	if snapshot == "" || snapshot == "null" || delta == 0 {
		return nil
	}
	log, err := decodeUsageLogIntent([]byte(snapshot))
	if err != nil {
		return err
	}
	if delta < 0 && log.Type != LogTypeRefund || delta > 0 && log.Type != LogTypeConsume {
		return ErrUsageLogConflict
	}
	return enqueueFundingUsageTx(tx, event, snapshot, terminalUsageQuota(delta))
}

// SetTaskInitialUsageLog stages facts only in this in-memory task. Task.Insert
// freezes them with the receipt and outbox in its existing single transaction.
func SetTaskInitialUsageLog(task *Task, log *Log) error {
	if task == nil {
		return ErrUsageLogConflict
	}
	if log == nil {
		task.PrivateData.InitialUsageLogSnapshot = "null"
		return nil
	}
	if log.UserId != task.UserId || log.TokenId != task.PrivateData.TokenId {
		return ErrUsageLogConflict
	}
	_, _, payload, err := usageLogIdentity("task:initial", log)
	if err != nil {
		return err
	}
	task.PrivateData.InitialUsageLogSnapshot = string(payload)
	return nil
}

func prepareTaskFundingUsage(previous string, task *Task, event string, userID, tokenID, siteID int) (string, error) {
	staged := task.PrivateData.InitialUsageLogSnapshot
	if staged == "" {
		return previous, nil
	} // Legacy task or direct model caller.
	var log *Log
	if staged != "null" {
		var err error
		log, err = decodeUsageLogIntent([]byte(staged))
		if err != nil {
			return "", err
		}
	}
	return prepareFundingUsageSnapshot(previous, log, event, userID, tokenID, siteID)
}
