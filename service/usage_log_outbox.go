package service

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

type usageLogOutboxHandler struct{}

func (usageLogOutboxHandler) Type() string            { return "usage_log_outbox" }
func (usageLogOutboxHandler) Enabled() bool           { return true }
func (usageLogOutboxHandler) Interval() time.Duration { return 15 * time.Second }
func (usageLogOutboxHandler) NewPayload() any         { return nil }
func (usageLogOutboxHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return
	}
	defer release()
	delivered := 0
	for {
		count, err := model.DeliverUsageLogOutbox(ctx, runnerID, 100)
		if err != nil {
			failSystemTask(task, runnerID, err)
			return
		}
		delivered += count
		if count < 100 {
			break
		}
		if err := model.UpdateSystemTaskState(task.TaskID, runnerID, map[string]any{"delivered": delivered}); err != nil {
			logSystemTaskLockError(ctx, task, err)
			return
		}
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, map[string]any{"delivered": delivered}, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}
func init() { RegisterSystemTaskHandler(usageLogOutboxHandler{}) }
