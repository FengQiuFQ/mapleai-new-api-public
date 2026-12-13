package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

const (
	BillingSourceWallet       = "wallet"
	BillingSourceSubscription = "subscription"
)

// PreConsumeBilling 根据用户计费偏好创建 BillingSession 并执行预扣费。
// 会话存储在 relayInfo.Billing 上，供后续 Settle / Refund 使用。
// 会话已存在时（任务重试换到另一个渠道）把预扣补到 preConsumedQuota，
// 和首次预扣一样必须由余额覆盖。
func PreConsumeBilling(c *gin.Context, preConsumedQuota int, relayInfo *relaycommon.RelayInfo) *types.NewAPIError {
	if relayInfo != nil && relayInfo.QuotaClamp != nil {
		return types.NewErrorWithStatusCode(
			relayInfo.QuotaClamp,
			types.ErrorCodeModelPriceError,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}
	if preConsumedQuota < 0 {
		return types.NewErrorWithStatusCode(
			fmt.Errorf("pre-consume quota cannot be negative: %d", preConsumedQuota),
			types.ErrorCodeModelPriceError,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}
	if relayInfo != nil && relayInfo.Billing != nil {
		if err := relayInfo.Billing.ReserveBeforeSubmit(preConsumedQuota); err != nil {
			var apiErr *types.NewAPIError
			if errors.As(err, &apiErr) {
				return apiErr
			}
			return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry())
		}
		return nil
	}
	session, apiErr := NewBillingSession(c, relayInfo, preConsumedQuota)
	if apiErr != nil {
		return apiErr
	}
	relayInfo.Billing = session
	return nil
}

// ---------------------------------------------------------------------------
// SettleBilling — 后结算辅助函数
// ---------------------------------------------------------------------------

// SettleBilling 执行计费结算。如果 RelayInfo 上有 BillingSession 则通过 session 结算，
// 否则回退到旧的 PostConsumeQuota 路径（兼容按次计费等场景）。
func SettleBilling(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, actualQuota int) error {
	_, err := settleBillingWithReceipt(ctx, relayInfo, actualQuota)
	return err
}

// IsCancelledBilledRequest excludes cancellations before upstream dispatch and
// deadlines/errors that are unrelated to the downstream request going away.
func IsCancelledBilledRequest(c *gin.Context, info *relaycommon.RelayInfo) bool {
	if c == nil || c.Request == nil || info == nil || info.Billing == nil {
		return false
	}
	value, _ := c.Get(relaycommon.BillingUpstreamRequestSentKey)
	sent, _ := value.(*atomic.Bool)
	if sent == nil || !sent.Load() {
		return false
	}
	if info.StreamStatus != nil {
		if info.StreamStatus.EndReason == relaycommon.StreamEndReasonClientGone {
			return true
		}
		if info.StreamStatus.IsNormalEnd() && info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCompleted) {
			return false
		}
	}
	return errors.Is(c.Request.Context().Err(), context.Canceled)
}

func cancelledRequestQuota(c *gin.Context, info *relaycommon.RelayInfo, quota int) int {
	if quota >= 0 && IsCancelledBilledRequest(c, info) {
		return max(quota, info.Billing.GetPreConsumedQuota())
	}
	return quota
}

// Cancelled requests use the same charged amount in the usage counters, even
// when no usage arrived. A repeated cancellation finalizer counts once.
func recordBilledRequestUsage(c *gin.Context, info *relaycommon.RelayInfo, quota int) {
	if IsCancelledBilledRequest(c, info) {
		quota = cancelledRequestQuota(c, info, quota)
		const recordedKey = "cancelled_request_usage_quota"
		previous, recorded := c.Get(recordedKey)
		if recorded {
			delta := quota - previous.(int)
			if delta <= 0 {
				return
			}
			c.Set(recordedKey, quota)
			model.UpdateUserUsedQuota(info.UserId, delta)
			model.UpdateChannelUsedQuota(info.ChannelId, delta)
			return
		}
		c.Set(recordedKey, quota)
	}
	model.UpdateUserUsedQuotaAndRequestCount(info.UserId, quota)
	model.UpdateChannelUsedQuota(info.ChannelId, quota)
}

// SettleCancelledRequestBilling converts the existing hold into a completed
// charge when cancellation ended the request before a usage response arrived.
// Usage already processed by a response handler settles through the same floor.
func SettleCancelledRequestBilling(c *gin.Context, info *relaycommon.RelayInfo) error {
	if !IsCancelledBilledRequest(c, info) || !info.Billing.NeedsRefund() {
		return nil
	}
	other := model.NewLogOther()
	other.SetPublic("group_ratio", info.PriceData.GroupRatioInfo.GroupRatio)
	appendRequestPath(c, info, other)
	AppendRelayLogAdminInfo(c, info, other)
	appendBillingInfo(info, other)
	appendRelayTiming(other, info, time.Now())
	seconds := 0
	if !info.StartTime.IsZero() {
		seconds = max(0, int(time.Since(info.StartTime)/time.Second))
	}
	recordBilledRequestUsage(c, info, 0)
	return SettleAndRecordConsumeLog(c, info, 0, model.RecordConsumeLogParams{
		ChannelId: info.ChannelId, ModelName: info.OriginModelName,
		TokenId: info.TokenId, TokenName: c.GetString("token_name"),
		UseTimeSeconds: seconds, IsStream: info.IsStream, Group: info.UsingGroup, Other: other,
	})
}

type billingSettlementReceipt struct {
	committed bool
	replay    bool
	charged   int
}

func settleBillingWithReceipt(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, actualQuota int) (billingSettlementReceipt, error) {
	actualQuota = cancelledRequestQuota(ctx, relayInfo, actualQuota)
	if relayInfo.Billing != nil {
		preConsumed := relayInfo.Billing.GetPreConsumedQuota()
		delta := actualQuota - preConsumed

		if delta > 0 {
			logger.LogInfo(ctx, common.LogText("charging the difference after pre-consume: %s (actual %s, pre-consumed %s)",
				logger.FormatQuota(delta),
				logger.FormatQuota(actualQuota),
				logger.FormatQuota(preConsumed),
			))
		} else if delta < 0 {
			logger.LogInfo(ctx, common.LogText("refunding the difference after pre-consume: %s (actual %s, pre-consumed %s)",
				logger.FormatQuota(-delta),
				logger.FormatQuota(actualQuota),
				logger.FormatQuota(preConsumed),
			))
		} else {
			logger.LogInfo(ctx, common.LogText("pre-consumed quota matches the actual quota, no adjustment: %s (per-request billing)",
				logger.FormatQuota(actualQuota),
			))
		}

		var receipt billingSettlementReceipt
		var err error
		if session, ok := relayInfo.Billing.(*BillingSession); ok {
			receipt, err = session.settleWithReceipt(actualQuota)
		} else {
			err = relayInfo.Billing.Settle(actualQuota)
		}
		if err != nil {
			return receipt, err
		}

		// 发送额度通知（订阅计费使用订阅剩余额度）
		if actualQuota != 0 {
			if relayInfo.BillingSource == BillingSourceSubscription {
				checkAndSendSubscriptionQuotaNotify(relayInfo)
			} else if relayInfo.BillingSource == BillingSourceWallet {
				checkAndSendQuotaNotify(relayInfo, actualQuota-preConsumed, preConsumed)
			}
		}
		return receipt, nil
	}

	// 回退：无 BillingSession 时使用旧路径
	quotaDelta := actualQuota - relayInfo.FinalPreConsumedQuota
	if quotaDelta != 0 {
		err := PostConsumeQuota(relayInfo, quotaDelta, relayInfo.FinalPreConsumedQuota, true)
		return billingSettlementReceipt{}, err
	}
	return billingSettlementReceipt{committed: actualQuota == 0}, nil
}

func setBillingUsage(info *relaycommon.RelayInfo, usage *dto.Usage) {
	if session, ok := info.Billing.(*BillingSession); ok {
		session.SetUsage(usage)
	}
}

// PreConsumeFreeBilling keeps zero-price team requests inside their immutable
// funding scope without imposing a personal-wallet balance check.
func PreConsumeFreeBilling(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	if info.Billing != nil || info.TokenId <= 0 {
		return nil
	}
	binding, err := model.AuthorizeTeamToken(info.TokenId)
	if err != nil {
		return teamBillingError(err)
	}
	var session *BillingSession
	var apiErr *types.NewAPIError
	if binding != nil {
		session, apiErr = newTeamBillingSession(c, info, 0, binding)
	} else {
		if info.RequestId == "" {
			info.RequestId = common.GetUUID()
		}
		session = &BillingSession{relayInfo: info, funding: NewWalletFunding(info.UserId, info.TokenId, info.RequestId, info.SubsiteBilling, info.IsPlayground)}
		apiErr = session.preConsume(c, 0)
	}
	if apiErr == nil {
		info.Billing = session
	}
	return apiErr
}
