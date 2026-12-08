package service

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestBillingWorkersRetainUnclaimedWorkDuringMaintenance(t *testing.T) {
	_, finish, err := common.BeginMaintenance(context.Background())
	require.NoError(t, err)
	defer finish(true)
	for _, handler := range []ScheduledSystemTaskHandler{
		walletRequestRecoveryHandler{}, durableTaskBillingRecoveryHandler{},
		usageLogOutboxHandler{}, paymentEventRecoveryTask{},
		paymentRefundRecoveryTask{}, cryptoPaymentRecoveryTask{}, invoiceRecoveryTask{},
		subsiteCommissionThawTask{},
	} {
		t.Run(handler.Type(), func(t *testing.T) {
			// A retired operation must return before dereferencing a task or
			// changing database state, including its old scheduler receipt.
			require.NotPanics(t, func() { handler.Run(context.Background(), nil, "retired-runner") })
		})
	}
}
