package service

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

const preparedTaskConsumptionKey = "durable_task_consume_log"

type preparedTaskConsumption struct {
	params model.RecordConsumeLogParams
}

type consumeLogPreparer interface {
	PrepareConsumeLog(*model.Log) error
}

// SettleAndRecordConsumeLog freezes the exact usage log before settlement.
// Durable funding enqueues that snapshot in its financial transaction; legacy
// funding keeps its existing direct log path.
func SettleAndRecordConsumeLog(c *gin.Context, info *relaycommon.RelayInfo, quota int, params model.RecordConsumeLogParams) error {
	if IsCancelledBilledRequest(c, info) {
		if params.Other == nil {
			params.Other = model.NewLogOther()
		}
		params.Other.SetAdmin("cancellation_charge", map[string]any{
			"policy": "preconsumed_minimum", "preconsumed_quota": info.Billing.GetPreConsumedQuota(), "observed_quota": quota,
		})
		quota = cancelledRequestQuota(c, info, quota)
		params.Quota = quota
	}
	preparer, durable := info.Billing.(consumeLogPreparer)
	if !durable {
		receipt, err := settleBillingWithReceipt(c, info, quota)
		observeSmallConsumeLog(c, info, quota, params, receipt)
		model.RecordConsumeLog(c, info.UserId, params)
		return err
	}
	if info.BillingSource == BillingSourceSubscription && params.Other != nil {
		projected := *info
		projected.SubscriptionPostDelta = int64(quota - info.Billing.GetPreConsumedQuota())
		appendBillingInfo(&projected, params.Other)
	}
	log, err := model.BuildConsumeLog(c, info.UserId, params)
	if err != nil {
		return err
	}
	if err := preparer.PrepareConsumeLog(log); err != nil {
		return err
	}
	receipt, err := settleBillingWithReceipt(c, info, quota)
	observeSmallConsumeLog(c, info, quota, params, receipt)
	common.SetContextKey(c, constant.ContextKeyConsumeLog, &params)
	return err
}

// PrepareTaskConsumption runs before Task.Insert, so the task's durable hold
// and its initial usage-log intent can be handed off in the same transaction.
func PrepareTaskConsumption(c *gin.Context, info *relaycommon.RelayInfo, task *model.Task) error {
	_, durable := info.Billing.(consumeLogPreparer)
	if !durable {
		return nil
	}
	params := taskConsumeLogParams(c, info, task)
	log, err := model.BuildConsumeLog(c, info.UserId, params)
	if err != nil {
		return err
	}
	if err := model.SetTaskInitialUsageLog(task, log); err != nil {
		return err
	}
	c.Set(preparedTaskConsumptionKey, &preparedTaskConsumption{params: params})
	return nil
}

func prepareDurableTaskBillingLog(task *model.Task, params model.RecordTaskBillingLogParams) (*model.Log, bool, error) {
	if !taskHasDurableFunding(task) {
		return nil, false, nil
	}
	var log *model.Log
	var err error
	if params.Quota != 0 {
		log, err = model.BuildTaskBillingLog(params)
		if err != nil {
			return nil, true, err
		}
	}
	if log != nil {
		// Persistent task timestamps and funding identity keep a recovery retry
		// identical to the original frozen terminal event.
		log.CreatedAt = task.FinishTime
		if log.CreatedAt <= 0 {
			log.CreatedAt = task.UpdatedAt
		}
		if log.CreatedAt <= 0 {
			log.CreatedAt = task.CreatedAt
		}
		if log.CreatedAt <= 0 {
			log.CreatedAt = common.GetTimestamp()
		}
		switch {
		case taskIsTeam(task):
			log.RequestId = task.PrivateData.TeamRequestID
		case taskIsDurableWallet(task):
			log.RequestId = task.PrivateData.WalletRequestID
		case taskIsDurableSubscription(task):
			log.RequestId = task.PrivateData.SubscriptionRequestID
		}
	}
	switch {
	case taskIsTeam(task):
		err = model.PrepareTeamTaskTerminalLog(task, log)
	case taskIsDurableWallet(task):
		err = model.PrepareWalletTaskTerminalLog(task, log)
	case taskIsDurableSubscription(task):
		err = model.PrepareSubscriptionTaskTerminalLog(task, log)
	}
	return log, true, err
}
