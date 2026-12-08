package service

import (
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

func observeSmallConsumeLog(c *gin.Context, info *relaycommon.RelayInfo, quota int, params model.RecordConsumeLogParams, receipt billingSettlementReceipt) {
	if c == nil || c.Request == nil || requestcapture.SmallFromContext(c.Request.Context()) == nil {
		return
	}
	if usage, ok := smallConsumeLogUsage(info, quota, params, receipt); ok {
		ObserveSmallFinalUsage(c.Request.Context(), usage)
	}
}

// Provider input totals are frozen before any estimation in the text billing
// path. No response parsing or request-token estimation belongs in retention.
func smallConsumeLogUsage(info *relaycommon.RelayInfo, quota int, params model.RecordConsumeLogParams, receipt billingSettlementReceipt) (requestcapture.SmallUsage, bool) {
	if info == nil || info.PerformanceCacheTotalTokens <= 0 || info.PerformanceCacheTotalTokens > int64(math.MaxInt) || info.PerformanceCacheReadTokens < 0 || info.PerformanceCacheReadTokens > info.PerformanceCacheTotalTokens {
		return requestcapture.SmallUsage{}, false
	}
	other := params.Other.Snapshot()
	writes, _ := other["cache_write_tokens"].(int)
	if writes < 0 || params.CompletionTokens < 0 {
		return requestcapture.SmallUsage{}, false
	}
	total, reads := int(info.PerformanceCacheTotalTokens), int(info.PerformanceCacheReadTokens)
	usage := requestcapture.SmallUsage{
		RequestID: info.RequestId, UserID: int64(info.UserId), APIKeyID: int64(info.TokenId),
		AccountID: int64(params.ChannelId), Platform: constant.GetChannelTypeName(info.GetChannelType()),
		Model: info.OriginModelName, UpstreamModel: info.GetUpstreamModelName(), Stream: params.IsStream,
		InputTokens: max(total-reads-writes, 0), OutputTokens: params.CompletionTokens,
		CacheReadTokens: reads, CacheCreationTokens: writes,
		CalculatedCost: smallQuotaCost(quota), Settlement: "unknown",
	}
	if !info.StartTime.IsZero() {
		usage.DurationMs = int(max(time.Since(info.StartTime).Milliseconds(), 0))
	}
	if receipt.committed {
		usage.Settlement, usage.ActualCost = "settled", smallQuotaCost(receipt.charged)
		if receipt.replay {
			usage.Settlement, usage.ActualCost = "already_settled", smallQuotaCost(0)
		}
	}
	return usage, true
}

func smallQuotaCost(quota int) string {
	return decimal.NewFromInt(int64(quota)).Div(decimal.NewFromFloat(common.QuotaPerUnit)).StringFixed(8)
}
