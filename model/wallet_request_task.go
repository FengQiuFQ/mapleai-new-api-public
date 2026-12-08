package model

import (
	"context"

	"gorm.io/gorm"
)

func walletTaskIdentity(task *Task) WalletRequestIdentity {
	return WalletRequestIdentity{UserID: task.UserId, TokenID: task.PrivateData.TokenId, RequestID: task.PrivateData.WalletRequestID, Snapshot: task.PrivateData.SubsiteBilling}
}

// These two hooks run around Task.Create in the same transaction. Linking the
// hold cannot be lost between successful task persistence and session handoff.
func PrepareWalletTaskBillingTx(tx *gorm.DB, task *Task) error {
	if task == nil || task.PrivateData.WalletRequestID == "" {
		return nil
	}
	row, _, err := lockWalletRequestTx(tx, walletTaskIdentity(task), false)
	if err != nil {
		return err
	}
	if row.Status != WalletRequestReserved || row.TaskID != 0 && row.TaskID != task.ID || task.PrivateData.BillingSource != "wallet" && task.PrivateData.BillingSource != "bonus" {
		return ErrWalletRequestConflict
	}
	return nil
}

func AttachWalletTaskBillingTx(tx *gorm.DB, task *Task) error {
	if task == nil || task.PrivateData.WalletRequestID == "" {
		return nil
	}
	if task.ID <= 0 {
		return ErrWalletRequestInput
	}
	if err := PrepareWalletTaskBillingTx(tx, task); err != nil {
		return err
	}
	row, _, err := lockWalletRequestTx(tx, walletTaskIdentity(task), false)
	if err != nil {
		return err
	}
	row.ConsumeLogSnapshot, err = prepareTaskFundingUsage(row.ConsumeLogSnapshot, task, walletUsageEvent(row.RequestID, "consume"), row.UserID, row.TokenID, row.SubsiteID)
	if err != nil {
		return err
	}
	if err := enqueueFundingUsageTx(tx, walletUsageEvent(row.RequestID, "consume"), row.ConsumeLogSnapshot, row.Reserved); err != nil {
		return err
	}
	return tx.Model(&WalletRequest{}).Where("request_id = ?", task.PrivateData.WalletRequestID).Updates(map[string]any{"task_id": task.ID, "consume_log_snapshot": row.ConsumeLogSnapshot}).Error
}

func ListPendingWalletRequests(ctx context.Context, limit int) ([]WalletRequest, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	var rows []WalletRequest
	err := DB.WithContext(ctx).Where("status = ?", WalletRequestPending).Order("updated_at ASC, id ASC").Limit(limit).Find(&rows).Error
	return rows, err
}

func ListWalletTasksNeedingSettlement(ctx context.Context, limit int) ([]Task, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	var tasks []Task
	requests := DB.WithContext(ctx).Model(&WalletRequest{}).Select("task_id").Where("status = ? AND task_id > 0", WalletRequestReserved)
	err := DB.WithContext(ctx).Where("id IN (?) AND status IN ?", requests, []TaskStatus{TaskStatusSuccess, TaskStatusFailure}).Order("id ASC").Limit(limit).Find(&tasks).Error
	return tasks, err
}
