package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

func preserveTaskBillingFacts(task *model.Task, result *relaycommon.TaskInfo) {
	if !taskHasDurableFunding(task) || result == nil {
		return
	}
	task.PrivateData.TerminalBillingFacts = &model.TaskBillingFacts{TotalTokens: result.TotalTokens, CompletionTokens: result.CompletionTokens, UsageFacts: result.UsageFacts}
}

// RecoverDurableTaskBilling uses only task results already persisted by the
// terminal CAS. Unknown running work retains its hold across restarts.
func RecoverDurableTaskBilling(ctx context.Context, limit int) (int, error) {
	wallet, err := model.ListWalletTasksNeedingSettlement(ctx, limit)
	if err != nil {
		return 0, err
	}
	team, err := model.ListTeamTasksNeedingSettlement(ctx, limit)
	if err != nil {
		return 0, err
	}
	subscription, err := model.ListSubscriptionTasksNeedingSettlement(ctx, limit)
	if err != nil {
		return 0, err
	}
	processed := 0
	var failures []error
	for _, task := range append(append(wallet, team...), subscription...) {
		if err := ctx.Err(); err != nil {
			return processed, errors.Join(append(failures, err)...)
		}
		if task.Status == model.TaskStatusFailure {
			if RefundTaskQuota(ctx, &task, task.FailReason) {
				processed++
			} else {
				failures = append(failures, fmt.Errorf("task %d refund remains unsettled", task.ID))
			}
			continue
		}
		// An adaptor may define final prices outside token/expression billing;
		// retain that source's own behavior when its factory is available.
		if GetTaskAdaptorFunc == nil {
			failures = append(failures, fmt.Errorf("task %d billing adaptor factory is missing", task.ID))
			continue
		}
		adaptor := GetTaskAdaptorFunc(task.Platform)
		if adaptor == nil {
			failures = append(failures, fmt.Errorf("task %d billing adaptor for %s is missing", task.ID, task.Platform))
			continue
		}
		adaptor.Init(&relaycommon.RelayInfo{UserId: task.UserId, UsingGroup: task.Group, OriginModelName: task.Properties.OriginModelName})
		result := &relaycommon.TaskInfo{Status: string(task.Status)}
		if facts := task.PrivateData.TerminalBillingFacts; facts != nil {
			result.TotalTokens, result.CompletionTokens, result.UsageFacts = facts.TotalTokens, facts.CompletionTokens, facts.UsageFacts
		}
		finalizeTerminalTask(ctx, adaptor, &task, result)
		complete, err := durableTaskBillingComplete(ctx, &task)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if !complete {
			failures = append(failures, fmt.Errorf("task %d terminal billing remains unsettled", task.ID))
			continue
		}
		processed++
	}
	return processed, errors.Join(failures...)
}

func durableTaskBillingComplete(ctx context.Context, task *model.Task) (bool, error) {
	var count int64
	var query = model.DB.WithContext(ctx)
	switch {
	case taskIsTeam(task):
		query = query.Model(&model.TeamRequestBilling{}).Where("team_id = ? AND request_id = ? AND state = ?", task.PrivateData.TeamID, task.PrivateData.TeamRequestID, "done")
	case taskIsDurableWallet(task):
		query = query.Model(&model.WalletRequest{}).Where("request_id = ? AND status IN ?", task.PrivateData.WalletRequestID, []string{model.WalletRequestSettled, model.WalletRequestRefunded})
	case taskIsDurableSubscription(task):
		query = query.Model(&model.SubscriptionPreConsumeRecord{}).Where("request_id = ? AND status IN ?", task.PrivateData.SubscriptionRequestID, []string{"settled", "refunded"})
	default:
		return false, errors.New("task has no durable funding receipt")
	}
	err := query.Count(&count).Error
	return count == 1, err
}
