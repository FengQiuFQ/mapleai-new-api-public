package service

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

type walletRequestRecoveryHandler struct {
	recover func(context.Context, int) (int, error)
}

func (walletRequestRecoveryHandler) Type() string            { return "wallet_request_recovery" }
func (walletRequestRecoveryHandler) Enabled() bool           { return true }
func (walletRequestRecoveryHandler) Interval() time.Duration { return time.Minute }
func (walletRequestRecoveryHandler) NewPayload() any         { return nil }
func (handler walletRequestRecoveryHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	recoverRequests := handler.recover
	if recoverRequests == nil {
		recoverRequests = RecoverWalletRequests
	}
	processed := 0
	for {
		if err := ctx.Err(); err != nil {
			failSystemTask(task, runnerID, err)
			return
		}
		count, err := recoverRequests(ctx, 500)
		processed += count
		if err != nil {
			failSystemTask(task, runnerID, err)
			return
		}
		if err := model.UpdateSystemTaskState(task.TaskID, runnerID, map[string]int{"processed": processed}); err != nil {
			logSystemTaskLockError(ctx, task, err)
			return
		}
		if count < 500 {
			break
		}
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, map[string]int{"processed": processed}, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}

func init() {
	RegisterSystemTaskHandler(walletRequestRecoveryHandler{})
}
