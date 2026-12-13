package model

import (
	"math"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type DashboardUsageDetails struct {
	StandardQuota    float64 `json:"standard_quota" gorm:"default:0"`
	StandardCount    int     `json:"standard_count" gorm:"default:0"`
	PromptTokens     int64   `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens int64   `json:"completion_tokens" gorm:"default:0"`
	TokenSplitCount  int     `json:"token_split_count" gorm:"default:0"`
	DetailsVersion   int     `json:"-" gorm:"default:0"`
}

// Standard is the actual charge normalized by the request's frozen rate. Never
// use current group prices to rewrite history or invent missing measurements.
func dashboardUsageDetails(log *Log) DashboardUsageDetails {
	data := DashboardUsageDetails{PromptTokens: int64(max(0, log.PromptTokens)), CompletionTokens: int64(max(0, log.CompletionTokens)), TokenSplitCount: 1, DetailsVersion: 1}
	var other struct {
		Rate     *float64 `json:"group_ratio"`
		Standard *float64 `json:"standard_quota"`
	}
	if common.Unmarshal([]byte(log.Other), &other) != nil {
		return data
	}
	if other.Standard != nil {
		data.StandardQuota = *other.Standard
	} else if other.Rate != nil && *other.Rate > 0 && !math.IsInf(*other.Rate, 0) {
		data.StandardQuota = float64(max(0, log.Quota)) / *other.Rate
	} else {
		return data
	}
	if data.StandardQuota < 0 || math.IsNaN(data.StandardQuota) || math.IsInf(data.StandardQuota, 0) {
		data.StandardQuota = 0
		return data
	}
	data.StandardCount = 1
	return data
}

// Backfill only existing aggregate rows from their own immutable outbox. Do not
// recreate deleted history, mutate financial intents or require a log-DB join.
func MigrateDashboardUsageDetails(db *gorm.DB) error {
	var rows []QuotaData
	return db.Where("details_version = 0").FindInBatches(&rows, 200, func(tx *gorm.DB, _ int) error {
		ids := make([]int, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.Id)
		}
		var receipts []UsageLogOutbox
		if err := tx.Where("quota_data_id IN ?", ids).Select("quota_data_id", "payload").Find(&receipts).Error; err != nil {
			return err
		}
		byRow := make(map[int]DashboardUsageDetails, len(receipts))
		for _, receipt := range receipts {
			log, err := decodeUsageLogIntent([]byte(receipt.Payload))
			if err != nil {
				return err
			}
			byRow[receipt.QuotaDataID] = dashboardUsageDetails(log)
		}
		for _, row := range rows {
			details := byRow[row.Id]
			details.DetailsVersion = 1
			if err := tx.Model(&QuotaData{}).Where("id = ? AND details_version = 0", row.Id).Updates(details).Error; err != nil {
				return err
			}
		}
		return nil
	}).Error
}
