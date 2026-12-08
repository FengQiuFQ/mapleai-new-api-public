package service

import (
	"math"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// Capture provider facts before settlement estimates or price adjustments.
// OpenAI/Gemini input includes cache reads; Anthropic input excludes cache
// reads and writes unless the canonical snapshot supplies InputTokens total.
func capturePerformanceCacheUsage(info *relaycommon.RelayInfo, usage *dto.Usage, localEstimate bool) {
	if info == nil {
		return
	}
	info.PerformanceCacheReadTokens, info.PerformanceCacheTotalTokens = 0, 0
	if usage == nil || localEstimate || (usage.BillingUsage != nil && usage.BillingUsage.Estimated) {
		return
	}
	read := int64(max(usage.PromptTokensDetails.CachedTokens, usage.PromptCacheHitTokens, 0))
	if usage.InputTokensDetails != nil {
		read = max(read, int64(usage.InputTokensDetails.CachedTokens))
	}
	total := int64(max(usage.PromptTokens, 0))
	if usage.UsageSource != "" && usage.InputTokens > 0 {
		total = int64(usage.InputTokens)
	} else if usageSemanticFromUsage(info, usage) == dto.BillingUsageSemanticAnthropic {
		creation := int64(max(usage.PromptTokensDetails.CacheCreationTokensTotal(), usage.ClaudeCacheCreation5mTokens+usage.ClaudeCacheCreation1hTokens, 0))
		if read > math.MaxInt64-total || creation > math.MaxInt64-total-read {
			return
		}
		total += read + creation
	} else if total == 0 {
		total = int64(max(usage.InputTokens, 0))
	}
	if total <= 0 || read > total {
		return
	}
	info.PerformanceCacheReadTokens, info.PerformanceCacheTotalTokens = read, total
}
