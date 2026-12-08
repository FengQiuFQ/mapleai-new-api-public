package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestDurableSmallFinalUsageCanonicalFacts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		usage    *dto.Usage
		local    bool
		writes   int
		expected int
		known    bool
	}{
		{name: "openai includes cache", usage: &dto.Usage{PromptTokens: 80, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 30}}, writes: 10, expected: 40, known: true},
		{name: "anthropic separates cache", usage: &dto.Usage{UsageSemantic: "anthropic", PromptTokens: 40, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 30, CachedCreationTokens: 10}}, writes: 10, expected: 40, known: true},
		{name: "overlapping prefix clamped", usage: &dto.Usage{PromptTokens: 40, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 30}}, writes: 20, expected: 0, known: true},
		{name: "absent upstream", usage: nil},
		{name: "local estimate", usage: &dto.Usage{PromptTokens: 80}, local: true},
		{name: "provider estimate", usage: &dto.Usage{PromptTokens: 80, BillingUsage: &dto.BillingUsage{Estimated: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{UserId: 11, TokenId: 12, RequestId: "measured-usage", OriginModelName: "client-model", ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 13, UpstreamModelName: "provider-model"}}
			capturePerformanceCacheUsage(info, tc.usage, tc.local)
			params := durableUsageParams(80)
			params.CompletionTokens = 4
			params.Other.SetPublic("cache_write_tokens", tc.writes)
			usage, known := smallConsumeLogUsage(info, 80, params, billingSettlementReceipt{committed: true, charged: 70})
			require.Equal(t, tc.known, known)
			if !known {
				return
			}
			require.Equal(t, tc.expected, usage.InputTokens)
			require.Equal(t, tc.writes, usage.CacheCreationTokens)
			require.Equal(t, 4, usage.OutputTokens)
			require.Equal(t, "client-model", usage.Model)
			require.Equal(t, "provider-model", usage.UpstreamModel)
			require.Equal(t, "settled", usage.Settlement)
			require.Equal(t, smallQuotaCost(70), usage.ActualCost)
			require.Equal(t, smallQuotaCost(80), usage.CalculatedCost)
			usage, known = smallConsumeLogUsage(info, 80, params, billingSettlementReceipt{})
			require.True(t, known)
			require.Equal(t, "unknown", usage.Settlement)
			require.Empty(t, usage.ActualCost)
			usage, known = smallConsumeLogUsage(info, 80, params, billingSettlementReceipt{committed: true, replay: true, charged: 70})
			require.True(t, known)
			require.Equal(t, "already_settled", usage.Settlement)
			require.Equal(t, smallQuotaCost(0), usage.ActualCost)
		})
	}
}

func TestDurableSmallFinalUsageEntryUsesCommittedReceipt(t *testing.T) {
	c, info, _ := durableUsageFixture(t)
	require.NoError(t, model.DB.AutoMigrate(model.SmallRequestMigrationModels()...))
	store := &model.SmallRequestStore{DB: model.DB}
	recorder := requestcapture.NewSmallRecorder(store, nil)
	t.Cleanup(recorder.Close)
	recorder.ApplyEnabled(true)
	require.Eventually(t, func() bool { return recorder.Enabled() && !recorder.QuotaFull() }, time.Second, 5*time.Millisecond)
	info.PerformanceCacheTotalTokens, info.PerformanceCacheReadTokens = 80, 30
	params := durableUsageParams(80)
	params.CompletionTokens = 4
	params.Other.SetPublic("cache_write_tokens", 10)
	for range 2 {
		handle := recorder.Begin("POST", "/v1/chat/completions", int64(info.UserId), int64(info.TokenId), 0)
		require.NotNil(t, handle)
		handle.ClientRequest([]byte(`{"model":"test-model","messages":[{"role":"user","content":"fixture"}]}`), http.Header{"Content-Type": {"application/json"}})
		handle.Response([]byte(`{"answer":"fixture"}`), http.Header{"Content-Type": {"application/json"}})
		c.Request = c.Request.WithContext(requestcapture.WithSmallHandle(context.Background(), handle))
		require.NoError(t, SettleAndRecordConsumeLog(c, info, 80, params))
		handle.Finish(http.StatusOK, nil, false)
	}
	var rows []requestcapture.SmallRecord
	require.Eventually(t, func() bool {
		var err error
		rows, err = store.List(context.Background(), requestcapture.SmallFilter{UserID: int64(info.UserId), Limit: 10})
		return err == nil && len(rows) == 1 && rows[0].RepeatCount == 2
	}, 2*time.Second, 5*time.Millisecond)
	require.Equal(t, 80, int(rows[0].InputTokens))
	require.Equal(t, 60, int(rows[0].CacheReadTokens))
	require.Equal(t, 20, int(rows[0].CacheCreationTokens))
	actual, err := decimal.NewFromString(rows[0].ActualCost)
	require.NoError(t, err)
	require.Equal(t, smallQuotaCost(80), actual.StringFixed(8))
	assertDurableUsageMoney(t, 920)
	detail, err := store.Detail(context.Background(), rows[0].ID)
	require.NoError(t, err)
	// Equal response bytes share their first sample even when a later
	// occurrence is a financial replay. Its zero charge is covered by the
	// two-occurrence aggregate above, without inventing a second body sample.
	require.Len(t, detail.Responses, 1)
	require.NotNil(t, detail.Responses[0].Data.Usage)
	require.Equal(t, "settled", detail.Responses[0].Data.Usage.Settlement)
	require.Equal(t, smallQuotaCost(80), detail.Responses[0].Data.Usage.ActualCost)
}
