package service

import (
	"errors"
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
)

// SettleMediaUsage moves funds through the ordinary BillingSession. Media
// quantities stay in usage_facts; zero token counts never stand in for units.
func SettleMediaUsage(c *gin.Context, info *relaycommon.RelayInfo, key string, units float64) error {
	if info.Billing == nil || info.BillingRequestInput == nil || info.TieredBillingSnapshot == nil || !info.TieredBillingSnapshot.TaskUsageBilling || units <= 0 || math.IsNaN(units) || math.IsInf(units, 0) {
		return errors.New("invalid measured media usage")
	}
	input := *info.BillingRequestInput
	input.Usage = map[string]any{key: units}
	measured, evaluationErr := billingexpr.ComputeTieredQuotaWithRequest(info.TieredBillingSnapshot, billingexpr.TokenParams{}, input)
	quota := info.Billing.GetPreConsumedQuota()
	var result *billingexpr.TieredResult
	if evaluationErr == nil {
		result = &measured
		quota = measured.ActualQuotaAfterGroup
		if measured.GroupRatioUsed != nil {
			info.PriceData.GroupRatioInfo.GroupRatio = *measured.GroupRatioUsed
			if info.PriceData.GroupRatioInfo.HasSpecialRatio {
				info.PriceData.GroupRatioInfo.GroupSpecialRatio = *measured.GroupRatioUsed
			}
		}
		noteQuotaClamp(info, measured.Clamp)
	} else {
		logger.LogError(c, common.LogText("error settling billing: %s", evaluationErr.Error()))
	}
	other := model.NewLogOther()
	other.SetPublic("request_path", c.Request.URL.Path)
	other.SetPublic("usage_facts", input.Usage)
	other.SetPublic("group_ratio", info.PriceData.GroupRatioInfo.GroupRatio)
	InjectTieredBillingInfo(other, info, result)
	attachQuotaSaturation(c, info, other)
	setBillingUsage(info, &dto.Usage{})
	settlementErr := SettleAndRecordConsumeLog(c, info, quota, model.RecordConsumeLogParams{
		ChannelId: info.ChannelId, ModelName: info.OriginModelName, TokenName: c.GetString("token_name"), TokenId: info.TokenId,
		Quota: quota, UseTimeSeconds: int(time.Since(info.StartTime).Seconds()), IsStream: info.IsStream, Group: info.UsingGroup,
		Content: []*common.Message{common.NewMessage("Action {{action}}", map[string]any{"action": c.Request.URL.Path})}, Other: other,
	})
	model.UpdateUserUsedQuotaAndRequestCount(info.UserId, quota)
	model.UpdateChannelUsedQuota(info.ChannelId, quota)
	return settlementErr
}
