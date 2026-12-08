package service

import (
	"errors"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

func SettleTaskSubmission(c *gin.Context, info *relaycommon.RelayInfo, task *model.Task) error {
	if taskIsDurableSubscription(task) && task.Status != model.TaskStatusSuccess && task.Status != model.TaskStatusFailure {
		session, ok := info.Billing.(*BillingSession)
		if !ok {
			return errors.New("subscription task billing session is missing")
		}
		return session.HandoffSubscriptionTask(task.ID)
	}
	if info.BillingSource == BillingSourceTeam && task.Status != model.TaskStatusSuccess && task.Status != model.TaskStatusFailure {
		session, ok := info.Billing.(*BillingSession)
		if !ok || task.ID <= 0 {
			return errors.New("team task billing session is missing")
		}
		return session.HandoffTeamTask()
	}
	if taskIsDurableWallet(task) && task.Status != model.TaskStatusSuccess && task.Status != model.TaskStatusFailure {
		session, ok := info.Billing.(*BillingSession)
		if !ok || task.ID <= 0 {
			return errors.New("wallet task billing session is missing")
		}
		return session.HandoffWalletTask(task.ID)
	}
	return SettleBilling(c, info, task.Quota)
}

func taskIsTeam(task *model.Task) bool {
	return task != nil && task.PrivateData.BillingSource == BillingSourceTeam
}

func taskIsDurableWallet(task *model.Task) bool {
	return task != nil && task.PrivateData.WalletRequestID != "" && (task.PrivateData.BillingSource == BillingSourceWallet || task.PrivateData.BillingSource == BillingSourceBonus)
}

func taskHasDurableFunding(task *model.Task) bool {
	return taskIsTeam(task) || taskIsDurableWallet(task) || taskIsDurableSubscription(task)
}

func taskIsDurableSubscription(task *model.Task) bool {
	return task != nil && task.PrivateData.BillingSource == BillingSourceSubscription && task.PrivateData.SubscriptionRequestID != ""
}
