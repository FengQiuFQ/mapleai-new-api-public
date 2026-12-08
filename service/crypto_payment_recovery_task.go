package service

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/payment_setting"
)

const CryptoPaymentRecoveryTaskType = "crypto_payment_recovery"

type cryptoPaymentRecoveryTask struct{}

var _ ScheduledSystemTaskHandler = cryptoPaymentRecoveryTask{}

func init() { RegisterSystemTaskHandler(cryptoPaymentRecoveryTask{}) }

func (cryptoPaymentRecoveryTask) Type() string            { return CryptoPaymentRecoveryTaskType }
func (cryptoPaymentRecoveryTask) Interval() time.Duration { return time.Minute }
func (cryptoPaymentRecoveryTask) NewPayload() any         { return nil }

func (cryptoPaymentRecoveryTask) Enabled() bool {
	cfg, err := payment_setting.GetCryptoPaymentConfig()
	if err == nil && cfg.Enabled {
		return true
	}
	if model.DB == nil {
		return false
	}
	unfinished, err := model.HasUnfinishedCryptoPayments()
	// Persist a visible task failure on database errors rather than silently
	// disabling recovery. Turning off checkout never abandons paid orders.
	return err != nil || unfinished
}

func (cryptoPaymentRecoveryTask) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := RunCryptoPaymentRecoveryPass(ctx); err != nil {
		failSystemTask(task, runnerID, errors.New("Crypto payment recovery pass failed"))
		return
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, map[string]any{"checked_at": time.Now().Unix(), "progress": 100}, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}
