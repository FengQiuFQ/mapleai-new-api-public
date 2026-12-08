package service

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

func TestPerformanceCacheUsageUsesRealProtocolTotals(t *testing.T) {
	for _, tc := range []struct {
		name        string
		usage       *dto.Usage
		estimated   bool
		read, total int64
	}{
		{name: "missing usage"},
		{name: "openai inclusive", usage: &dto.Usage{PromptTokens: 1000, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 800}}, read: 800, total: 1000},
		{name: "anthropic separate", usage: &dto.Usage{PromptTokens: 100, UsageSemantic: "anthropic", PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 800, CachedCreationTokens: 100}}, read: 800, total: 1000},
		{name: "canonical anthropic total", usage: &dto.Usage{PromptTokens: 100, InputTokens: 1000, UsageSource: "claude_messages", UsageSemantic: "anthropic", PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 800, CachedCreationTokens: 100}}, read: 800, total: 1000},
		{name: "gemini inclusive", usage: &dto.Usage{PromptTokens: 1000, UsageSemantic: "gemini", PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 500}}, read: 500, total: 1000},
		{name: "local estimate", usage: &dto.Usage{PromptTokens: 1000}, estimated: true},
		{name: "provider estimated", usage: &dto.Usage{PromptTokens: 1000, BillingUsage: &dto.BillingUsage{Estimated: true}}},
		{name: "inconsistent cache", usage: &dto.Usage{PromptTokens: 10, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 100}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{PerformanceCacheReadTokens: 99, PerformanceCacheTotalTokens: 100}
			capturePerformanceCacheUsage(info, tc.usage, tc.estimated)
			require.Equal(t, tc.read, info.PerformanceCacheReadTokens)
			require.Equal(t, tc.total, info.PerformanceCacheTotalTokens)
		})
	}
}
