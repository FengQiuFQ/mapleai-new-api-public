package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/payment_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestCryptoPaymentRecoveryTaskRegistryAndDisabledCheckout(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:crypto_recovery_task_fixture?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	oldDB := model.DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	model.DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.OptionMapRWMutex.Lock()
	oldOptions := common.OptionMap
	cfg := payment_setting.DefaultCryptoPaymentConfig()
	encoded, err := common.Marshal(cfg)
	require.NoError(t, err)
	common.OptionMap = map[string]string{payment_setting.CryptoPaymentOption: string(encoded)}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		model.DB = oldDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.OptionMapRWMutex.Lock()
		common.OptionMap = oldOptions
		common.OptionMapRWMutex.Unlock()
		assert.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.CryptoPaymentOrder{}, &model.CryptoPaymentReceipt{}, &model.SystemTask{}, &model.SystemTaskLock{}))
	handler := cryptoPaymentRecoveryTask{}
	var registered ScheduledSystemTaskHandler
	for _, candidate := range registeredSystemTaskHandlers() {
		if candidate.Type() == CryptoPaymentRecoveryTaskType {
			registered, _ = candidate.(ScheduledSystemTaskHandler)
		}
	}
	require.NotNil(t, registered)
	assert.Equal(t, time.Minute, registered.Interval())
	assert.False(t, handler.Enabled(), "unconfigured empty systems do not schedule payment recovery")
	order := model.CryptoPaymentOrder{ID: strings.Repeat("1", 32), RequestKey: strings.Repeat("1", 64), Provider: "epusdt", Status: model.CryptoPaymentCreating, CreatedAt: time.Now().Unix() - 180}
	require.NoError(t, db.Create(&order).Error)
	require.True(t, handler.Enabled(), "disabled checkout still coordinates unfinished orders")
	task, err := model.CreateSystemTask(handler.Type(), handler.NewPayload(), nil)
	require.NoError(t, err)
	claimed, ok, err := model.ClaimSystemTask(task.ID, handler.Type(), "crypto-test-runner", time.Now().Unix()+60)
	require.NoError(t, err)
	require.True(t, ok)
	handler.Run(context.Background(), claimed, "crypto-test-runner")
	finished, err := model.GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	assert.Equal(t, model.SystemTaskStatusSucceeded, finished.Status)
	saved, err := model.GetCryptoPaymentOrder(order.ID, 0)
	require.NoError(t, err)
	assert.Equal(t, model.CryptoPaymentReview, saved.Status, "crashed creation is surfaced without another provider call")
	require.NoError(t, model.CloseCryptoPaymentReview(order.ID))
	assert.False(t, handler.Enabled(), "terminal checkout without a receipt does not keep a worker alive")
}

func TestCryptoPaymentRecoveryHonorsCancelledLeaseBeforeMutation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// Cancellation is checked before any database lookup, so a retired runner
	// cannot claim or credit another payment after losing its task lease.
	require.ErrorIs(t, RunCryptoPaymentRecoveryPass(ctx), context.Canceled)
}
