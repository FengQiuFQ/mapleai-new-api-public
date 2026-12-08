package service

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const InvoiceRecoveryTaskType = "invoice_reconciliation"

type invoiceRecoveryTask struct{}

func init()                                         { RegisterSystemTaskHandler(invoiceRecoveryTask{}) }
func (invoiceRecoveryTask) Type() string            { return InvoiceRecoveryTaskType }
func (invoiceRecoveryTask) Interval() time.Duration { return 2 * time.Minute }
func (invoiceRecoveryTask) NewPayload() any         { return nil }
func (invoiceRecoveryTask) Enabled() bool {
	if model.DB == nil {
		return false
	}
	rows, err := model.ListRecoverableInvoices(context.Background())
	return err != nil || len(rows) > 0
}
func (invoiceRecoveryTask) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := RunInvoiceRecoveryPass(ctx); err != nil {
		failSystemTask(task, runnerID, errors.New("Invoice reconciliation pass failed"))
		return
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, map[string]any{"progress": 100}, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}

// Recovery never calls CreateInvoice. SUBMITTING left by a process crash and
// UNKNOWN network results are reconciled through the original invoice number.
func RunInvoiceRecoveryPass(ctx context.Context) error {
	rows, err := model.ListRecoverableInvoices(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := SyncInvoice(ctx, row.ID, 0); err != nil {
			_ = model.DB.WithContext(ctx).Model(&model.InvoiceRequest{}).Where("id = ? AND version = ?", row.ID, row.Version).Updates(map[string]any{"last_error": "Synchronization is pending; the original submission is retained", "updated_at": time.Now().Unix()}).Error
		}
	}
	return ctx.Err()
}
