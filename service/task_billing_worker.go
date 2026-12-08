package service

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

type durableTaskBillingRecoveryHandler struct{}

func (durableTaskBillingRecoveryHandler) Type() string            { return "durable_task_billing_recovery" }
func (durableTaskBillingRecoveryHandler) Enabled() bool           { return true }
func (durableTaskBillingRecoveryHandler) Interval() time.Duration { return time.Minute }
func (durableTaskBillingRecoveryHandler) NewPayload() any         { return nil }
func (durableTaskBillingRecoveryHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := model.RecoverTeamRequestBilling(ctx, 500); err != nil {
		failSystemTask(task, runnerID, err)
		return
	}
	if err := model.RecoverSubscriptionRequests(ctx, 500); err != nil {
		failSystemTask(task, runnerID, err)
		return
	}
	count, err := RecoverDurableTaskBilling(ctx, 500)
	if err != nil {
		failSystemTask(task, runnerID, err)
		return
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, map[string]int{"processed": count}, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}

func init() { RegisterSystemTaskHandler(durableTaskBillingRecoveryHandler{}) }
