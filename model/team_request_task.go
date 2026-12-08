package model

import (
	"context"

	"gorm.io/gorm"
)

func PrepareTeamTaskBillingTx(tx *gorm.DB, task *Task) error {
	if task.PrivateData.BillingSource != "team" {
		return nil
	}
	var team Team
	if err := lockForUpdate(tx).First(&team, task.PrivateData.TeamID).Error; err != nil {
		return err
	}
	var control TeamRequestBilling
	if err := lockForUpdate(tx).Where("team_id = ? AND request_id = ?", team.ID, task.PrivateData.TeamRequestID).First(&control).Error; err != nil {
		return err
	}
	if control.State != "reserved" || control.UserID != task.UserId || control.TokenID != task.PrivateData.TokenId || control.TaskID != 0 {
		return ErrTeamConflict
	}
	return nil
}

func AttachTeamTaskBillingTx(tx *gorm.DB, task *Task) error {
	if task.PrivateData.BillingSource != "team" {
		return nil
	}
	var row TeamRequestBilling
	if err := tx.Where("team_id = ? AND request_id = ?", task.PrivateData.TeamID, task.PrivateData.TeamRequestID).First(&row).Error; err != nil {
		return err
	}
	var reservation TeamReservation
	if err := tx.Where("team_id = ? AND request_id = ?", task.PrivateData.TeamID, task.PrivateData.TeamRequestID).First(&reservation).Error; err != nil {
		return err
	}
	var user User
	if err := tx.Select("id", "subsite_id").First(&user, row.UserID).Error; err != nil {
		return err
	}
	encoded, err := prepareTaskFundingUsage(row.ConsumeLogSnapshot, task, teamUsageEvent(row.TeamID, row.RequestID, "consume"), row.UserID, row.TokenID, user.SubsiteID)
	if err != nil {
		return err
	}
	row.ConsumeLogSnapshot = encoded
	if err := enqueueFundingUsageTx(tx, teamUsageEvent(row.TeamID, row.RequestID, "consume"), row.ConsumeLogSnapshot, reservation.Reserved); err != nil {
		return err
	}
	return tx.Model(&TeamRequestBilling{}).Where("team_id = ? AND request_id = ? AND state = ? AND task_id = 0", task.PrivateData.TeamID, task.PrivateData.TeamRequestID, "reserved").Updates(map[string]any{"task_id": task.ID, "consume_log_snapshot": row.ConsumeLogSnapshot}).Error
}

func ListTeamTasksNeedingSettlement(ctx context.Context, limit int) ([]Task, error) {
	var tasks []Task
	ids := DB.Model(&TeamRequestBilling{}).Select("task_id").Where("state = ? AND task_id > 0", "reserved")
	err := DB.WithContext(ctx).Where("id IN (?)", ids).Where("status IN ?", []TaskStatus{TaskStatusSuccess, TaskStatusFailure}).Order("id").Limit(min(max(limit, 1), 1000)).Find(&tasks).Error
	return tasks, err
}
