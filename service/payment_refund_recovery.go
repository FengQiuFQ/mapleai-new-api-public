package service

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

func RunPaymentRefundRecoveryPass(ctx context.Context) error {
	rows, err := model.ListRecoverablePaymentRefunds(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		provider, err := newPaymentRefundProvider(row.Provider)
		if err != nil {
			continue
		}
		claim, err := model.ClaimPaymentRefundRecovery(ctx, row.ID, row.Version, provider.Binding())
		if err != nil {
			continue
		}
		// Query is the only provider operation reachable from background work.
		receipt, err := provider.Query(ctx, claim)
		if err != nil {
			receipt = refundReceipt(claim, model.PaymentRefundUnknown)
		}
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), paymentRefundFinishTimeout)
		_, _ = model.FinishPaymentRefundAttempt(finishCtx, claim, receipt)
		cancel()
	}
	return ctx.Err()
}

const PaymentRefundRecoveryTaskType = "payment_refund_recovery"

type paymentRefundRecoveryTask struct{}

var _ ScheduledSystemTaskHandler = paymentRefundRecoveryTask{}

func init()                                               { RegisterSystemTaskHandler(paymentRefundRecoveryTask{}) }
func (paymentRefundRecoveryTask) Type() string            { return PaymentRefundRecoveryTaskType }
func (paymentRefundRecoveryTask) Interval() time.Duration { return time.Minute }
func (paymentRefundRecoveryTask) NewPayload() any         { return nil }
func (paymentRefundRecoveryTask) Enabled() bool {
	if model.DB == nil {
		return false
	}
	pending, err := model.HasRecoverablePaymentRefunds()
	return err != nil || pending
}
func (paymentRefundRecoveryTask) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := RunPaymentRefundRecoveryPass(ctx); err != nil {
		failSystemTask(task, runnerID, errors.New("Payment refund recovery pass failed"))
		return
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, map[string]any{"progress": 100}, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}
