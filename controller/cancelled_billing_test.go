package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// The real HTTP transport, cancellation finalizer, durable wallet, token and
// consume-log outbox are exercised together. No production endpoint is used.
func TestCancelledRequestBillingDatabaseMatrix(t *testing.T) {
	previousBatch, previousConsume := common.BatchUpdateEnabled, common.LogConsumeEnabled
	common.BatchUpdateEnabled, common.LogConsumeEnabled = false, true
	t.Cleanup(func() { common.BatchUpdateEnabled, common.LogConsumeEnabled = previousBatch, previousConsume })
	service.InitHttpClient()
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip(dialect.env + " is not configured")
			}
			db, _ := newAuditTestDatabase(t, dialect.kind, os.Getenv(dialect.env))
			connection, err := db.DB()
			require.NoError(t, err)
			connection.SetMaxOpenConns(1)
			previousDB, previousLog := model.DB, model.LOG_DB
			previousMain, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
			previousRedis, previousMemory := common.RedisEnabled, common.MemoryCacheEnabled
			model.DB, model.LOG_DB = db, db
			common.SetDatabaseTypes(common.DatabaseType(dialect.kind), common.DatabaseType(dialect.kind))
			common.RedisEnabled, common.MemoryCacheEnabled = false, false
			t.Cleanup(func() {
				model.DB, model.LOG_DB = previousDB, previousLog
				common.SetDatabaseTypes(previousMain, previousLogType)
				common.RedisEnabled, common.MemoryCacheEnabled = previousRedis, previousMemory
				require.NoError(t, connection.Close())
			})
			require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.TeamToken{}, &model.Channel{}, &model.Task{}, &model.QuotaData{}, &model.Log{}, &model.UsageLogReceipt{}))
			require.NoError(t, db.AutoMigrate(model.WalletRequestMigrationModels()...))
			require.NoError(t, db.AutoMigrate(model.TokenAdmissionMigrationModels()...))
			require.NoError(t, db.AutoMigrate(model.UsageLogOutboxMigrationModels()...))
			query := "SELECT version()"
			if dialect.kind == "sqlite" {
				query = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, db.Raw(query).Scan(&version).Error)
			t.Logf("database version: %s", version)
			for _, tc := range []struct {
				name                                                                                    string
				beforeDispatch, ordinaryFailure, usageResponse, settlementFailure, cancelAfterRejection bool
				usageKind                                                                               string
				reserved, usage, want                                                                   int
			}{
				{name: "cancel before first token", reserved: 100, want: 100},
				{name: "latest increased reservation", reserved: 150, want: 150},
				{name: "cancel before dispatch refunds", beforeDispatch: true, reserved: 100},
				{name: "ordinary upstream failure refunds", ordinaryFailure: true, reserved: 100},
				{name: "rejection followed by disconnect refunds", ordinaryFailure: true, cancelAfterRejection: true, reserved: 100},
				{name: "lower usage retains floor", usageResponse: true, reserved: 100, usage: 80, want: 100},
				{name: "later higher usage charges difference", usageResponse: true, reserved: 100, usage: 180, want: 180},
				{name: "zero text usage retains floor", usageResponse: true, reserved: 100, want: 100},
				{name: "lower audio usage retains floor", usageResponse: true, usageKind: "audio", reserved: 100, usage: 80, want: 100},
				{name: "higher audio usage charges difference", usageResponse: true, usageKind: "audio", reserved: 100, usage: 180, want: 180},
				{name: "zero audio usage retains floor", usageResponse: true, usageKind: "audio", reserved: 100, want: 100},
				{name: "lower realtime usage retains floor", usageResponse: true, usageKind: "realtime", reserved: 100, usage: 80, want: 100},
				{name: "higher realtime usage charges difference", usageResponse: true, usageKind: "realtime", reserved: 100, usage: 180, want: 180},
				{name: "zero realtime usage retains floor", usageResponse: true, usageKind: "realtime", reserved: 100, want: 100},
				{name: "zero actual reservation", reserved: 0, want: 0},
				{name: "failed settlement recovers without refund", settlementFailure: true, reserved: 100, want: 100},
			} {
				t.Run(tc.name, func(t *testing.T) {
					requestID := "cancelled-billing-" + common.GetUUID()
					user := model.User{Username: common.GetRandomString(12), AffCode: common.GetRandomString(8), Quota: 1000, Group: "default", Status: common.UserStatusEnabled}
					require.NoError(t, db.Create(&user).Error)
					token := model.Token{UserId: user.Id, Key: common.GetRandomString(48), Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 1000}
					require.NoError(t, db.Create(&token).Error)
					selected := model.Channel{Name: "cancelled-billing-fixture", Type: 14, Status: 1}
					require.NoError(t, db.Create(&selected).Error)
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx)
					c.Set(common.RequestIdKey, requestID)
					c.Set("token_quota", 1000)
					info := &relaycommon.RelayInfo{UserId: user.Id, UserQuota: 1000, TokenId: token.Id, TokenKey: token.Key, RequestId: requestID, OriginModelName: "cancelled-billing-model", UserGroup: "default", UsingGroup: "default", StartTime: time.Now(), ChannelMeta: &relaycommon.ChannelMeta{ChannelId: selected.Id}}
					info.UserSetting.BillingPreference = "wallet_only"
					info.UserSetting.QuotaWarningEnabled = new(bool)
					info.PriceData.ModelRatio = 1
					info.PriceData.CompletionRatio = 1
					info.PriceData.GroupRatioInfo.GroupRatio = 1
					require.Nil(t, service.PreConsumeBilling(c, min(tc.reserved, 100), info))
					if tc.reserved > 100 {
						require.NoError(t, info.Billing.ReserveBeforeSubmit(tc.reserved))
					}
					require.Equal(t, tc.reserved, info.Billing.GetPreConsumedQuota())

					seen := make(chan struct{})
					upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						_, _ = io.Copy(io.Discard, r.Body)
						close(seen)
						if tc.ordinaryFailure {
							w.WriteHeader(http.StatusServiceUnavailable)
							return
						}
						if tc.usageResponse {
							_, _ = io.WriteString(w, "usage received")
							return
						}
						<-r.Context().Done()
					}))
					defer upstream.Close()
					request, err := http.NewRequestWithContext(ctx, http.MethodPost, upstream.URL, strings.NewReader("{}"))
					require.NoError(t, err)
					if tc.beforeDispatch {
						cancel()
					}
					result := make(chan error, 1)
					go func() {
						response, err := channel.DoRequest(c, request, info)
						if response != nil {
							_, _ = io.Copy(io.Discard, response.Body)
							_ = response.Body.Close()
						}
						result <- err
					}()
					if !tc.beforeDispatch {
						select {
						case <-seen:
						case <-time.After(5 * time.Second):
							t.Fatal("upstream did not receive the request")
						}
						if !tc.ordinaryFailure && !tc.usageResponse {
							cancel()
						}
					}
					var transportErr error
					select {
					case transportErr = <-result:
					case <-time.After(5 * time.Second):
						t.Fatal("cancelled transport did not finish")
					}
					written, _ := c.Get(relaycommon.BillingUpstreamRequestSentKey)
					require.Equal(t, !tc.beforeDispatch, written.(*atomic.Bool).Load())
					if tc.usageResponse {
						require.NoError(t, transportErr)
						cancel()
						transportErr = context.Canceled
						usage := &dto.Usage{PromptTokens: tc.usage, TotalTokens: tc.usage, PromptTokensDetails: dto.InputTokenDetails{TextTokens: tc.usage}}
						switch tc.usageKind {
						case "audio":
							service.PostAudioConsumeQuota(c, info, usage, nil)
						case "realtime":
							service.PostWssConsumeQuota(c, info, info.OriginModelName, &dto.RealtimeUsage{InputTokens: tc.usage, TotalTokens: tc.usage, InputTokenDetails: dto.InputTokenDetails{TextTokens: tc.usage}}, nil)
						default:
							service.PostTextConsumeQuota(c, info, usage, nil)
						}
					}
					if tc.ordinaryFailure {
						transportErr = errors.New("fixture upstream rejected request")
						if tc.cancelAfterRejection {
							cancel()
						}
					}
					if tc.settlementFailure {
						require.NoError(t, db.Callback().Create().Before("gorm:create").Register("cancelled_billing_outbox_down", func(tx *gorm.DB) {
							if strings.HasSuffix(tx.Statement.Table, "usage_log_outboxes") {
								tx.AddError(errors.New("fixture outbox unavailable"))
							}
						}))
						t.Cleanup(func() { _ = db.Callback().Create().Remove("cancelled_billing_outbox_down") })
					}
					apiErr := types.NewError(transportErr, types.ErrorCodeDoRequestFailed)
					relay.RefundFailedRequestBilling(c, info, apiErr)
					if tc.settlementFailure {
						var pending model.WalletRequest
						require.NoError(t, db.Where("request_id = ?", requestID).First(&pending).Error)
						require.Equal(t, model.WalletRequestPending, pending.Status)
						require.False(t, pending.Refund)
						require.NoError(t, db.Callback().Create().Remove("cancelled_billing_outbox_down"))
						_, err := service.RecoverWalletRequests(context.Background(), 100)
						require.NoError(t, err)
					} else {
						relay.RefundFailedRequestBilling(c, info, apiErr)
					}
					var receipt model.WalletRequest
					require.NoError(t, db.Where("request_id = ?", requestID).First(&receipt).Error)
					require.Equal(t, tc.want, receipt.Charged)
					require.Equal(t, tc.beforeDispatch || tc.ordinaryFailure, receipt.Refund)
					require.NoError(t, db.First(&user, user.Id).Error)
					require.NoError(t, db.First(&token, token.Id).Error)
					require.Equal(t, 1000-tc.want, user.Quota)
					require.Equal(t, 1000-tc.want, token.RemainQuota)
					require.Equal(t, tc.want, token.UsedQuota)
					require.Equal(t, tc.want, user.UsedQuota)
					require.NoError(t, db.First(&selected, selected.Id).Error)
					require.EqualValues(t, tc.want, selected.UsedQuota)
					if tc.beforeDispatch || tc.ordinaryFailure {
						require.Zero(t, user.RequestCount)
					} else {
						require.Equal(t, 1, user.RequestCount)
					}
					for range 2 {
						_, err := model.DeliverUsageLogOutbox(context.Background(), fmt.Sprintf("cancelled-%d", user.Id), 100)
						require.NoError(t, err)
					}
					var logs []model.Log
					require.NoError(t, model.LOG_DB.Where("request_id = ? AND type = ?", requestID, model.LogTypeConsume).Find(&logs).Error)
					if tc.beforeDispatch || tc.ordinaryFailure {
						require.Empty(t, logs)
					} else {
						require.Len(t, logs, 1)
						require.Equal(t, tc.want, logs[0].Quota)
						require.NotContains(t, logs[0].Content, "nothing was charged")
					}
				})
			}
		})
	}
}
