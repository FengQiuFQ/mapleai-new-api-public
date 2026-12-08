package model

// FinishTeamTaskQuota persists the exact terminal intent, then applies the
// shared money, token, task quota and commission in one database transaction.
func FinishTeamTaskQuota(task *Task, actual int, usage TeamUsage, refund bool) (delta int, replay bool, err error) {
	if task == nil || task.ID <= 0 || task.PrivateData.BillingSource != "team" || task.PrivateData.TeamID <= 0 || task.PrivateData.TeamRequestID == "" {
		return 0, false, ErrTeamInput
	}
	var stored Task
	if err := DB.First(&stored, task.ID).Error; err != nil {
		return 0, false, err
	}
	if stored.UserId != task.UserId || stored.PrivateData.TeamID != task.PrivateData.TeamID || stored.PrivateData.TeamRequestID != task.PrivateData.TeamRequestID || stored.PrivateData.TokenId != task.PrivateData.TokenId {
		return 0, false, ErrTeamConflict
	}
	if err := queueTeamBillingIntent(task.PrivateData.TeamID, task.UserId, task.PrivateData.TokenId, task.PrivateData.TeamRequestID, actual, usage, refund, task.PrivateData.SubsiteBilling, task.ID); err != nil {
		return 0, false, err
	}
	replay, err = applyTeamBillingIntent(task.PrivateData.TeamID, task.PrivateData.TeamRequestID, task)
	if err == nil {
		delta, task.Quota = actual-stored.Quota, actual
	}
	return delta, replay, err
}
