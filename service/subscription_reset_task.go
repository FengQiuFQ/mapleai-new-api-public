package service

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
)

const (
	subscriptionResetTickInterval = 1 * time.Minute
	subscriptionResetBatchSize    = 300
	subscriptionCleanupInterval   = 30 * time.Minute
)

var (
	subscriptionResetWorker  workerLifecycle
	subscriptionResetRunning atomic.Bool
	subscriptionCleanupLast  atomic.Int64
)

func StartSubscriptionQuotaResetTask() { StartSubscriptionQuotaResetTaskContext(context.Background()) }

func StartSubscriptionQuotaResetTaskContext(ctx context.Context) {
	if common.IsMasterNode {
		subscriptionResetWorker.start(ctx, func(ctx context.Context) {
			common.RunMaintenanceWorker(ctx, subscriptionResetTickInterval, true, runSubscriptionQuotaResetOnceContext)
		})
	}
}

func StopSubscriptionQuotaResetTask(ctx context.Context) error {
	return subscriptionResetWorker.stop(ctx)
}

func runSubscriptionQuotaResetOnce() {
	operation, release, err := common.EnterMaintenanceOperation(context.Background())
	if err != nil {
		return
	}
	defer release()
	runSubscriptionQuotaResetOnceContext(operation)
}

func runSubscriptionQuotaResetOnceContext(ctx context.Context) {
	if !subscriptionResetRunning.CompareAndSwap(false, true) {
		return
	}
	defer subscriptionResetRunning.Store(false)

	totalReset := 0
	totalExpired := 0
	for ctx.Err() == nil {
		n, err := model.ExpireDueSubscriptions(subscriptionResetBatchSize)
		if err != nil {
			logger.LogWarn(ctx, common.LogText("subscription expire task failed: %v", err))
			return
		}
		if n == 0 {
			break
		}
		totalExpired += n
		if n < subscriptionResetBatchSize {
			break
		}
	}
	for ctx.Err() == nil {
		n, err := model.ResetDueSubscriptions(subscriptionResetBatchSize)
		if err != nil {
			logger.LogWarn(ctx, common.LogText("subscription quota reset task failed: %v", err))
			return
		}
		if n == 0 {
			break
		}
		totalReset += n
		if n < subscriptionResetBatchSize {
			break
		}
	}
	if ctx.Err() != nil {
		return
	}
	lastCleanup := time.Unix(subscriptionCleanupLast.Load(), 0)
	if time.Since(lastCleanup) >= subscriptionCleanupInterval {
		if _, err := model.CleanupSubscriptionPreConsumeRecords(7 * 24 * 3600); err == nil {
			subscriptionCleanupLast.Store(time.Now().Unix())
		}
	}
	if common.DebugEnabled && (totalReset > 0 || totalExpired > 0) {
		logger.LogDebug(ctx, "subscription maintenance: reset_count=%d, expired_count=%d", totalReset, totalExpired)
	}
}
