package model

import (
	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// Export eligibility, node and token measurements are frozen with the financial
// intent. Recovery never reads another node's configuration or live counters.
func freezeQuotaData(log *Log, nodeName string) {
	if !common.DataExportEnabled || log.Type != LogTypeConsume {
		return
	}
	var other struct {
		CacheReadTokens     int64 `json:"cache_tokens"`
		CacheCreationTokens int64 `json:"cache_write_tokens"`
	}
	_ = common.Unmarshal([]byte(log.Other), &other)
	log.quotaData = &QuotaDataLogParams{
		NodeName: nodeName, CacheReadTokens: max(0, other.CacheReadTokens), CacheCreationTokens: max(0, other.CacheCreationTokens),
	}
}

func preparedQuotaData(log *Log) *QuotaDataLogParams {
	if log.quotaData == nil || log.Type != LogTypeConsume {
		return nil
	}
	data := *log.quotaData
	data.UserID, data.Username, data.ModelName = log.UserId, log.Username, log.ModelName
	data.CreatedAt, data.Quota = log.CreatedAt, log.Quota
	data.TokenUsed = log.PromptTokens + log.CompletionTokens
	data.UseGroup, data.TokenID, data.ChannelID = log.Group, log.TokenId, log.ChannelId
	return &data
}

// Each immutable usage event owns one additive quota_data row. Existing readers
// already SUM these dimensions, so no new global bucket lock or unique index is
// required. Receipt and row commit with the original financial transaction.
func applyUsageQuotaDataTx(tx *gorm.DB, receipt *UsageLogOutbox, log *Log) error {
	data := preparedQuotaData(log)
	if data == nil || receipt.QuotaDataID > 0 {
		return nil
	}
	row := QuotaData{
		DashboardUsageDetails: dashboardUsageDetails(log),
		UserID:                data.UserID, Username: data.Username, ModelName: data.ModelName,
		CreatedAt: data.CreatedAt - data.CreatedAt%3600,
		UseGroup:  data.UseGroup, TokenID: data.TokenID, ChannelID: data.ChannelID, NodeName: data.NodeName,
		Count: 1, Quota: data.Quota, TokenUsed: data.TokenUsed,
		CacheReadTokens: data.CacheReadTokens, CacheCreationTokens: data.CacheCreationTokens,
	}
	if err := tx.Create(&row).Error; err != nil {
		return err
	}
	result := tx.Model(&UsageLogOutbox{}).Where("id = ? AND quota_data_id = 0", receipt.ID).Update("quota_data_id", row.Id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrUsageLogConflict
	}
	return nil
}
