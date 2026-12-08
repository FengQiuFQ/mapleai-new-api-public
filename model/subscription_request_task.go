package model

import (
	"context"

	"gorm.io/gorm"
)

func PrepareSubscriptionTaskBillingTx(tx *gorm.DB, task *Task) error {
	if task == nil || task.PrivateData.SubscriptionRequestID == "" {
		return nil
	}
	var row SubscriptionPreConsumeRecord
	if err := lockForUpdate(tx).Where("request_id = ?", task.PrivateData.SubscriptionRequestID).First(&row).Error; err != nil {
		return err
	}
	if row.AccountingVersion != 1 || row.Status != "consumed" || row.UserId != task.UserId || row.TokenId != task.PrivateData.TokenId || row.UserSubscriptionId != task.PrivateData.SubscriptionId || row.TaskId != 0 && row.TaskId != task.ID || task.PrivateData.BillingSource != "subscription" {
		return ErrSubscriptionRequestConflict
	}
	return nil
}

func AttachSubscriptionTaskBillingTx(tx *gorm.DB, task *Task) error {
	if task == nil || task.PrivateData.SubscriptionRequestID == "" {
		return nil
	}
	if task.ID <= 0 {
		return ErrSubscriptionRequestConflict
	}
	if err := PrepareSubscriptionTaskBillingTx(tx, task); err != nil {
		return err
	}
	var row SubscriptionPreConsumeRecord
	if err := tx.Where("request_id = ?", task.PrivateData.SubscriptionRequestID).First(&row).Error; err != nil {
		return err
	}
	var user User
	if err := tx.Select("id", "subsite_id").First(&user, row.UserId).Error; err != nil {
		return err
	}
	encoded, err := prepareTaskFundingUsage(row.ConsumeLogSnapshot, task, subscriptionUsageEvent(row.RequestId, "consume"), row.UserId, row.TokenId, user.SubsiteID)
	if err != nil {
		return err
	}
	row.ConsumeLogSnapshot = encoded
	if err := enqueueFundingUsageTx(tx, subscriptionUsageEvent(row.RequestId, "consume"), row.ConsumeLogSnapshot, int(row.Charged)); err != nil {
		return err
	}
	return tx.Model(&SubscriptionPreConsumeRecord{}).Where("request_id = ?", task.PrivateData.SubscriptionRequestID).Updates(map[string]any{"task_id": task.ID, "consume_log_snapshot": row.ConsumeLogSnapshot}).Error
}

func ListSubscriptionTasksNeedingSettlement(ctx context.Context, limit int) ([]Task, error) {
	var tasks []Task
	ids := DB.Model(&SubscriptionPreConsumeRecord{}).Select("task_id").Where("accounting_version = ? AND status = ? AND task_id > 0", 1, "consumed")
	err := DB.WithContext(ctx).Where("id IN (?) AND status IN ?", ids, []TaskStatus{TaskStatusSuccess, TaskStatusFailure}).Order("id").Limit(min(max(limit, 1), 1000)).Find(&tasks).Error
	return tasks, err
}

func FinishSubscriptionTaskQuota(task *Task, actual int, refund bool) (delta int, replay bool, err error) {
	if task == nil || task.ID <= 0 || task.PrivateData.BillingSource != "subscription" || task.PrivateData.SubscriptionRequestID == "" {
		return 0, false, ErrSubscriptionRequestConflict
	}
	var record SubscriptionPreConsumeRecord
	if err := DB.Where("request_id = ? AND task_id = ? AND user_id = ? AND token_id = ?", task.PrivateData.SubscriptionRequestID, task.ID, task.UserId, task.PrivateData.TokenId).First(&record).Error; err != nil {
		return 0, false, err
	}
	identity := SubscriptionRequestIdentity{RequestID: record.RequestId, UserID: record.UserId, TokenID: record.TokenId, Group: record.GroupName, Model: record.ModelName}
	replay = record.Status == "settled" || record.Status == "refunded"
	before := task.Quota
	if err := FinishSubscriptionRequest(identity, int64(actual), refund); err != nil {
		return 0, false, err
	}
	task.Quota = actual
	return actual - before, replay, nil
}
