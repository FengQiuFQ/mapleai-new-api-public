package service

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func durableUsageFixture(t *testing.T) (*gin.Context, *relaycommon.RelayInfo, *BillingSession) {
	t.Helper()
	mainDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	logDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	mainSQL, err := mainDB.DB()
	require.NoError(t, err)
	logSQL, err := logDB.DB()
	require.NoError(t, err)
	mainSQL.SetMaxOpenConns(1)
	logSQL.SetMaxOpenConns(1)
	oldMain, oldLog := model.DB, model.LOG_DB
	oldRedis, oldBatch, oldExport, oldConsume := common.RedisEnabled, common.BatchUpdateEnabled, common.DataExportEnabled, common.LogConsumeEnabled
	model.DB, model.LOG_DB = mainDB, logDB
	common.RedisEnabled, common.BatchUpdateEnabled, common.DataExportEnabled, common.LogConsumeEnabled = false, false, false, true
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldMain, oldLog
		common.RedisEnabled, common.BatchUpdateEnabled, common.DataExportEnabled, common.LogConsumeEnabled = oldRedis, oldBatch, oldExport, oldConsume
		require.NoError(t, mainSQL.Close())
		require.NoError(t, logSQL.Close())
	})
	require.NoError(t, mainDB.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.Task{}, &model.QuotaData{}))
	require.NoError(t, mainDB.AutoMigrate(model.WalletRequestMigrationModels()...))
	require.NoError(t, mainDB.AutoMigrate(model.TokenAdmissionMigrationModels()...))
	require.NoError(t, mainDB.AutoMigrate(model.UsageLogOutboxMigrationModels()...))
	require.NoError(t, logDB.AutoMigrate(&model.Log{}, &model.UsageLogReceipt{}))
	seedUser(t, 1, 1000)
	seedToken(t, 1, 1, "durable-usage-fixture-token", 1000)
	seedChannel(t, 1)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, "durable-usage-fixture-request")
	c.Set("username", "test_user")
	info := &relaycommon.RelayInfo{UserId: 1, TokenId: 1, TokenKey: "durable-usage-fixture-token", RequestId: "durable-usage-fixture-request", ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 1}, OriginModelName: "test-model", UsingGroup: "default", StartTime: time.Now()}
	info.TaskRelayInfo = &relaycommon.TaskRelayInfo{Action: "GENERATE"}
	funding := NewWalletFunding(1, 1, info.RequestId, nil, false)
	require.NoError(t, funding.PreConsume(100))
	session := &BillingSession{relayInfo: info, funding: funding, preConsumedQuota: 100, tokenConsumed: 100}
	info.Billing = session
	return c, info, session
}

func durableUsageParams(quota int) model.RecordConsumeLogParams {
	return model.RecordConsumeLogParams{TokenId: 1, ChannelId: 1, ModelName: "test-model", Quota: quota, Group: "default", Other: model.NewLogOther()}
}

func assertDurableUsageMoney(t *testing.T, quota int) {
	t.Helper()
	var user model.User
	var token model.Token
	require.NoError(t, model.DB.First(&user, 1).Error)
	require.NoError(t, model.DB.First(&token, 1).Error)
	require.Equal(t, quota, user.Quota)
	require.Equal(t, quota, token.RemainQuota)
}

func TestDurableFinalBillingReceiptAppliedReplayAndUnknown(t *testing.T) {
	c, info, session := durableUsageFixture(t)
	log, err := model.BuildConsumeLog(c, info.UserId, durableUsageParams(80))
	require.NoError(t, err)
	require.NoError(t, session.PrepareConsumeLog(log))
	const failure = "fixture_final_receipt_outbox"
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register(failure, func(tx *gorm.DB) {
		if strings.HasSuffix(tx.Statement.Table, "usage_log_outboxes") {
			tx.AddError(errors.New("fixture final receipt unavailable"))
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Create().Remove(failure) })
	receipt, err := settleBillingWithReceipt(c, info, 80)
	require.Error(t, err)
	require.False(t, receipt.committed)
	require.False(t, session.fundingSettled)
	assertDurableUsageMoney(t, 900)
	require.NoError(t, model.DB.Callback().Create().Remove(failure))
	receipt, err = settleBillingWithReceipt(c, info, 80)
	require.NoError(t, err)
	require.Equal(t, billingSettlementReceipt{committed: true, charged: 80}, receipt)
	receipt, err = settleBillingWithReceipt(c, info, 80)
	require.NoError(t, err)
	require.Equal(t, billingSettlementReceipt{committed: true, replay: true, charged: 80}, receipt)
	// Reconstructed funding obtains replay from the persisted transaction,
	// independently of the first BillingSession's in-memory completed flag.
	funding := NewWalletFunding(info.UserId, info.TokenId, info.RequestId, nil, false)
	info.Billing = &BillingSession{relayInfo: info, funding: funding}
	receipt, err = settleBillingWithReceipt(c, info, 80)
	require.NoError(t, err)
	require.Equal(t, billingSettlementReceipt{committed: true, replay: true, charged: 80}, receipt)
	assertDurableUsageMoney(t, 920)
}

type finalReceiptFundingFixture struct{ *WalletFunding }

func TestDurableFinalBillingReceiptRetainsCommittedFundingAfterTokenError(t *testing.T) {
	c, info, session := durableUsageFixture(t)
	// This extension still provides the actual WalletFunding receipt, while
	// exercising BillingSession's separately managed token adjustment path.
	session.funding = &finalReceiptFundingFixture{session.funding.(*WalletFunding)}
	injected := errors.New("fixture post-commit token failure")
	const failure = "fixture_final_receipt_token"
	updates := 0
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(failure, func(tx *gorm.DB) {
		if tx.Statement.Table == "tokens" {
			updates++
			if updates == 2 {
				tx.AddError(injected)
			}
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Update().Remove(failure) })
	receipt, err := settleBillingWithReceipt(c, info, 80)
	require.ErrorIs(t, err, injected)
	require.Equal(t, 2, updates)
	require.Equal(t, billingSettlementReceipt{committed: true, charged: 80}, receipt)
	require.False(t, session.NeedsRefund())
	assertDurableUsageMoney(t, 920)
}

func TestCancelledRequestBillingKeepsPreConsumedFloor(t *testing.T) {
	for _, tc := range []struct {
		name         string
		actual, want int
		endReason    relaycommon.StreamEndReason
		completed    bool
	}{
		{"no usage received", 0, 100, "", false},
		{"usage below reservation", 80, 100, "", false},
		{"later usage above reservation", 180, 180, "", false},
		{"scanner cancellation race", 80, 100, relaycommon.StreamEndReasonScannerErr, false},
		{"client gone during stream", 80, 100, relaycommon.StreamEndReasonClientGone, false},
		{"completed stream keeps actual price", 80, 80, relaycommon.StreamEndReasonDone, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, info, session := durableUsageFixture(t)
			ctx, cancel := context.WithCancel(c.Request.Context())
			c.Request = c.Request.WithContext(ctx)
			sent := &atomic.Bool{}
			sent.Store(true)
			c.Set(relaycommon.BillingUpstreamRequestSentKey, sent)
			cancel()
			if tc.endReason != "" {
				info.StreamStatus = relaycommon.NewStreamStatus()
				if tc.completed {
					info.StreamStatus.MarkCompleted()
				}
				info.StreamStatus.SetEndReason(tc.endReason, nil)
			}
			if tc.actual == 0 {
				info.PriceData.GroupRatioInfo.GroupRatio = 0.15
				require.NoError(t, SettleCancelledRequestBilling(c, info))
			} else {
				require.NoError(t, SettleAndRecordConsumeLog(c, info, tc.actual, durableUsageParams(tc.actual)))
			}
			require.NoError(t, session.Settle(tc.want))
			session.Refund(c)
			assertDurableUsageMoney(t, 1000-tc.want)
			var receipt model.WalletRequest
			require.NoError(t, model.DB.Where("request_id = ?", info.RequestId).First(&receipt).Error)
			require.Equal(t, model.WalletRequestSettled, receipt.Status)
			require.Equal(t, tc.want, receipt.Charged)
			require.False(t, receipt.Refund)
			for range 2 {
				_, err := model.DeliverUsageLogOutbox(context.Background(), "cancelled-request-recovery", 10)
				require.NoError(t, err)
			}
			var logs []model.Log
			require.NoError(t, model.LOG_DB.Find(&logs).Error)
			require.Len(t, logs, 1)
			require.Equal(t, tc.want, logs[0].Quota)
			if tc.actual == 0 {
				var other struct {
					GroupRatio float64 `json:"group_ratio"`
				}
				require.NoError(t, common.UnmarshalJsonStr(logs[0].Other, &other))
				require.Equal(t, 0.15, other.GroupRatio)
			}
		})
	}
}

func TestCancelledRequestBillingUsageCountersOnce(t *testing.T) {
	c, info, _ := durableUsageFixture(t)
	ctx, cancel := context.WithCancel(c.Request.Context())
	c.Request = c.Request.WithContext(ctx)
	sent := &atomic.Bool{}
	sent.Store(true)
	c.Set(relaycommon.BillingUpstreamRequestSentKey, sent)
	cancel()
	// A retry counts one request and adds only a higher observed cost.
	for _, quota := range []int{0, 80, 180, 180, 80} {
		recordBilledRequestUsage(c, info, quota)
	}
	var user model.User
	var channel model.Channel
	require.NoError(t, model.DB.First(&user, info.UserId).Error)
	require.NoError(t, model.DB.First(&channel, info.ChannelId).Error)
	require.Equal(t, 180, user.UsedQuota)
	require.Equal(t, 1, user.RequestCount)
	require.EqualValues(t, 180, channel.UsedQuota)
}

func TestDurableConsumeLogSurvivesSinkFailureWithoutDoubleCharge(t *testing.T) {
	c, info, _ := durableUsageFixture(t)
	require.NoError(t, SettleAndRecordConsumeLog(c, info, 80, durableUsageParams(80)))
	assertDurableUsageMoney(t, 920)
	require.NoError(t, model.LOG_DB.Callback().Create().Before("gorm:create").Register("fixture_log_down", func(tx *gorm.DB) {
		if tx.Statement.Table == "logs" {
			tx.AddError(errors.New("fixture sink unavailable"))
		}
	}))
	count, err := model.DeliverUsageLogOutbox(context.Background(), "before-restart", 10)
	require.Error(t, err)
	require.Zero(t, count)
	require.NoError(t, model.LOG_DB.Callback().Create().Remove("fixture_log_down"))
	require.NoError(t, model.DB.Model(&model.UsageLogOutbox{}).Where("status = ?", "pending").Update("next_attempt_at", 0).Error)
	count, err = model.DeliverUsageLogOutbox(context.Background(), "after-restart", 10)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.NoError(t, SettleAndRecordConsumeLog(c, info, 80, durableUsageParams(80)))
	count, err = model.DeliverUsageLogOutbox(context.Background(), "replay", 10)
	require.NoError(t, err)
	require.Zero(t, count)
	assertDurableUsageMoney(t, 920)
	var logs []model.Log
	require.NoError(t, model.LOG_DB.Find(&logs).Error)
	require.Len(t, logs, 1)
	require.Equal(t, 80, logs[0].Quota)
}

func TestDurableConsumeAggregateSharesFinancialCommitAndRecovery(t *testing.T) {
	c, info, _ := durableUsageFixture(t)
	common.DataExportEnabled = true
	const failure = "fixture_aggregate_unavailable"
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register(failure, func(tx *gorm.DB) {
		if strings.HasSuffix(tx.Statement.Table, "quota_data") {
			tx.AddError(errors.New("fixture aggregate unavailable"))
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Create().Remove(failure) })
	params := durableUsageParams(80)
	params.PromptTokens, params.CompletionTokens = 12, 3
	params.Other.SetPublic("cache_tokens", 4)
	params.Other.SetPublic("cache_write_tokens", 6)
	require.Error(t, SettleAndRecordConsumeLog(c, info, 80, params))
	assertDurableUsageMoney(t, 900)
	var count int64
	require.NoError(t, model.DB.Model(&model.QuotaData{}).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, model.DB.Callback().Create().Remove(failure))
	// Recovery uses the frozen export decision even after it changes locally.
	common.DataExportEnabled = false
	_, replay, err := model.ApplyWalletRequestFinalization(context.Background(), info.RequestId)
	require.NoError(t, err)
	require.False(t, replay)
	_, replay, err = model.ApplyWalletRequestFinalization(context.Background(), info.RequestId)
	require.NoError(t, err)
	require.True(t, replay)
	assertDurableUsageMoney(t, 920)
	var rows []model.QuotaData
	require.NoError(t, model.DB.Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, 80, rows[0].Quota)
	require.Equal(t, 15, rows[0].TokenUsed)
	require.EqualValues(t, 4, rows[0].CacheReadTokens)
	require.EqualValues(t, 6, rows[0].CacheCreationTokens)
}

func TestDurableConsumeLogOutboxFailureRecoversOriginalFinancialIntent(t *testing.T) {
	c, info, _ := durableUsageFixture(t)
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("fixture_outbox_down", func(tx *gorm.DB) {
		if strings.HasSuffix(tx.Statement.Table, "usage_log_outboxes") {
			tx.AddError(errors.New("fixture outbox unavailable"))
		}
	}))
	require.Error(t, SettleAndRecordConsumeLog(c, info, 80, durableUsageParams(80)))
	assertDurableUsageMoney(t, 900)
	var receipt model.WalletRequest
	require.NoError(t, model.DB.Where("request_id = ?", info.RequestId).First(&receipt).Error)
	require.Equal(t, model.WalletRequestPending, receipt.Status)
	require.Equal(t, 80, receipt.Actual)
	require.NotEmpty(t, receipt.ConsumeLogSnapshot)
	require.NoError(t, model.DB.Callback().Create().Remove("fixture_outbox_down"))
	_, replay, err := model.ApplyWalletRequestFinalization(context.Background(), info.RequestId)
	require.NoError(t, err)
	require.False(t, replay)
	assertDurableUsageMoney(t, 920)
	count, err := model.DeliverUsageLogOutbox(context.Background(), "recovery", 10)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	_, replay, err = model.ApplyWalletRequestFinalization(context.Background(), info.RequestId)
	require.NoError(t, err)
	require.True(t, replay)
}

func TestDurableTaskConsumeAndRefundKeepOneLogPerFinancialEvent(t *testing.T) {
	c, info, session := durableUsageFixture(t)
	common.DataExportEnabled = true
	info.PriceData.Quota = 100
	task := makeTask(1, 1, 100, 1, BillingSourceWallet, 0)
	task.PrivateData.WalletRequestID = info.RequestId
	require.NoError(t, PrepareTaskConsumption(c, info, task))
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("fixture_task_outbox_down", func(tx *gorm.DB) {
		if strings.HasSuffix(tx.Statement.Table, "usage_log_outboxes") {
			tx.AddError(errors.New("fixture task outbox unavailable"))
		}
	}))
	require.Error(t, task.Insert())
	var tasks int64
	require.NoError(t, model.DB.Model(&model.Task{}).Count(&tasks).Error)
	require.Zero(t, tasks)
	var receipt model.WalletRequest
	require.NoError(t, model.DB.Where("request_id = ?", info.RequestId).First(&receipt).Error)
	require.Zero(t, receipt.TaskID)
	require.Empty(t, receipt.ConsumeLogSnapshot)
	require.NoError(t, model.DB.Callback().Create().Remove("fixture_task_outbox_down"))
	task.ID = 0
	require.NoError(t, task.Insert())
	require.NoError(t, session.HandoffWalletTask(task.ID))
	LogTaskConsumption(c, info, task)
	task.Status, task.FinishTime = model.TaskStatusFailure, time.Now().Unix()
	require.True(t, RefundTaskQuota(context.Background(), task, "fixture task failed"))
	require.True(t, RefundTaskQuota(context.Background(), task, "fixture task failed"))
	assertDurableUsageMoney(t, 1000)
	count, err := model.DeliverUsageLogOutbox(context.Background(), "task-recovery", 10)
	require.NoError(t, err)
	require.Equal(t, 2, count)
	var logs []model.Log
	require.NoError(t, model.LOG_DB.Order("id").Find(&logs).Error)
	require.Len(t, logs, 2)
	require.Equal(t, model.LogTypeConsume, logs[0].Type)
	require.Equal(t, model.LogTypeRefund, logs[1].Type)
	require.Equal(t, 100, logs[0].Quota)
	require.Equal(t, 100, logs[1].Quota)
	var aggregates []model.QuotaData
	require.NoError(t, model.DB.Find(&aggregates).Error)
	require.Len(t, aggregates, 1)
	require.Equal(t, 100, aggregates[0].Quota)
	require.Equal(t, 1, aggregates[0].Count)
}

func TestDurableConsumeDisabledLogsRemainDisabledDuringRecovery(t *testing.T) {
	c, info, _ := durableUsageFixture(t)
	common.LogConsumeEnabled = false
	require.NoError(t, SettleAndRecordConsumeLog(c, info, 80, durableUsageParams(80)))
	assertDurableUsageMoney(t, 920)
	var receipt model.WalletRequest
	require.NoError(t, model.DB.Where("request_id = ?", info.RequestId).First(&receipt).Error)
	require.Equal(t, "null", receipt.ConsumeLogSnapshot)
	common.LogConsumeEnabled = true
	count, err := model.DeliverUsageLogOutbox(context.Background(), "logging-enabled-later", 10)
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestDurableTaskCompletionDisplaysActualBranchGroupRatio(t *testing.T) {
	for _, tc := range []struct {
		name, expression string
		facts            map[string]any
		wantRatio        float64
		wantQuota        int
	}{
		{"media", `tier("media", u("seconds") * 10)`, map[string]any{"seconds": float64(2)}, 2, 40},
		{"request", `tier("request", 10)`, map[string]any{"seconds": float64(0)}, 3, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			durableUsageFixture(t)
			task := makeTask(1, 1, 100, 1, BillingSourceWallet, 0)
			media, request := 2.0, 3.0
			task.Status = model.TaskStatusSuccess
			task.PrivateData.BillingContext.GroupRatio = 9
			task.PrivateData.BillingContext.TieredSnapshot = &billingexpr.BillingSnapshot{ExprString: tc.expression, ExprHash: billingexpr.ExprHashString(tc.expression), QuotaPerUnit: 1, GroupRatio: 9, MediaGroupRatio: &media, PerRequestGroupRatio: &request, TaskUsageBilling: true}
			require.True(t, settleTaskBillingOnComplete(context.Background(), &mockAdaptor{}, task, &relaycommon.TaskInfo{UsageFacts: tc.facts}))
			require.Equal(t, tc.wantQuota, task.Quota)
			require.Equal(t, tc.wantRatio, task.PrivateData.BillingContext.GroupRatio)
			log := getLastLog(t)
			require.NotNil(t, log)
			var other map[string]any
			require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
			require.Equal(t, tc.wantRatio, other["group_ratio"])
		})
	}
}
