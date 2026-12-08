package model

import (
	"cmp"
	"context"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Only aggregate facts are retained. Internal user IDs support cache-outlier
// weighting; public DTOs contain neither user nor upstream/channel identity.
type ServiceStatusMetric struct {
	ID                      int    `gorm:"primaryKey"`
	SubsiteID               int    `gorm:"uniqueIndex:ux_service_status_metric,priority:1;not null"`
	Group                   string `gorm:"column:group;size:64;uniqueIndex:ux_service_status_metric,priority:2;not null"`
	BucketTs                int64  `gorm:"uniqueIndex:ux_service_status_metric,priority:3;index:idx_service_status_retention;not null"`
	UserID                  int    `gorm:"uniqueIndex:ux_service_status_metric,priority:4;not null"`
	ModelName               string `gorm:"size:128;uniqueIndex:ux_service_status_metric,priority:5;not null"`
	PerformanceLatencySumMs int64
	PerformanceTtftSumMs    int64
	PerformanceTtftCount    int64
	OutputTokens            int64
	GenerationMs            int64
	RequestCount            int64
	SuccessCount            int64
	LatencySumMs            int64
	LatencyCount            int64
	TtftSumMs               int64
	TtftCount               int64
	LatencyHistogram        []int64 `gorm:"serializer:json;type:text"`
	TtftHistogram           []int64 `gorm:"serializer:json;type:text"`
	CacheReadTokens         int64
	CacheTotalTokens        int64
	FirstSampleAt           int64
	LastSampleAt            int64
}

type ServiceStatusFlushReceipt struct {
	ID        string `gorm:"primaryKey;size:64"`
	CreatedAt int64  `gorm:"index:idx_service_status_receipt_retention"`
}

func ServiceStatusMigrationModels() []any {
	return []any{&ServiceStatusMetric{}, &ServiceStatusFlushReceipt{}}
}

// A retry names the same immutable batch. A lost COMMIT acknowledgment cannot
// add its counters twice; the receipt and increments share one transaction.
func ApplyServiceStatusMetricBatch(ctx context.Context, id string, rows []ServiceStatusMetric) error {
	rows = slices.Clone(rows)
	slices.SortFunc(rows, func(a, b ServiceStatusMetric) int {
		if n := cmp.Compare(a.SubsiteID, b.SubsiteID); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Group, b.Group); n != 0 {
			return n
		}
		if n := cmp.Compare(a.BucketTs, b.BucketTs); n != 0 {
			return n
		}
		if n := cmp.Compare(a.UserID, b.UserID); n != 0 {
			return n
		}
		return cmp.Compare(a.ModelName, b.ModelName)
	})
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		receipt := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&ServiceStatusFlushReceipt{ID: id, CreatedAt: time.Now().Unix()})
		if receipt.Error != nil {
			return receipt.Error
		}
		if receipt.RowsAffected == 0 {
			return nil
		}
		for _, delta := range rows {
			key := ServiceStatusMetric{SubsiteID: delta.SubsiteID, Group: delta.Group, BucketTs: delta.BucketTs, UserID: delta.UserID, ModelName: delta.ModelName}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&key).Error; err != nil {
				return err
			}
			var stored ServiceStatusMetric
			if err := lockForUpdate(tx).Where(map[string]any{"subsite_id": delta.SubsiteID, "group": delta.Group, "bucket_ts": delta.BucketTs, "user_id": delta.UserID, "model_name": delta.ModelName}).First(&stored).Error; err != nil {
				return err
			}
			MergeServiceStatusMetric(&stored, delta)
			if err := tx.Save(&stored).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func MergeServiceStatusMetric(dst *ServiceStatusMetric, value ServiceStatusMetric) {
	dst.PerformanceLatencySumMs += value.PerformanceLatencySumMs
	dst.PerformanceTtftSumMs += value.PerformanceTtftSumMs
	dst.PerformanceTtftCount += value.PerformanceTtftCount
	dst.OutputTokens += value.OutputTokens
	dst.GenerationMs += value.GenerationMs
	dst.RequestCount += value.RequestCount
	dst.SuccessCount += value.SuccessCount
	dst.LatencySumMs += value.LatencySumMs
	dst.LatencyCount += value.LatencyCount
	dst.TtftSumMs += value.TtftSumMs
	dst.TtftCount += value.TtftCount
	dst.CacheReadTokens += value.CacheReadTokens
	dst.CacheTotalTokens += value.CacheTotalTokens
	merge := func(a *[]int64, b []int64) {
		if len(*a) < len(b) {
			*a = append(*a, make([]int64, len(b)-len(*a))...)
		}
		for i, n := range b {
			(*a)[i] += n
		}
	}
	merge(&dst.LatencyHistogram, value.LatencyHistogram)
	merge(&dst.TtftHistogram, value.TtftHistogram)
	if value.FirstSampleAt > 0 && (dst.FirstSampleAt == 0 || value.FirstSampleAt < dst.FirstSampleAt) {
		dst.FirstSampleAt = value.FirstSampleAt
	}
	dst.LastSampleAt = max(dst.LastSampleAt, value.LastSampleAt)
}

func ServiceStatusBatchCommitted(ctx context.Context, id string) (bool, error) {
	var count int64
	err := DB.WithContext(ctx).Model(&ServiceStatusFlushReceipt{}).Where("id = ?", id).Count(&count).Error
	return count > 0, err
}

func GetServiceStatusMetrics(ctx context.Context, siteID int, start, end int64, groups []string) ([]ServiceStatusMetric, error) {
	rows := []ServiceStatusMetric{}
	if len(groups) == 0 {
		return rows, nil
	}
	err := DB.WithContext(ctx).Where(map[string]any{"subsite_id": siteID, "group": groups}).Where("bucket_ts >= ? AND bucket_ts <= ?", start, end).Find(&rows).Error
	return rows, err
}

func CleanupServiceStatusMetrics(ctx context.Context, cutoff int64) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("bucket_ts < ?", cutoff).Delete(&ServiceStatusMetric{}).Error; err != nil {
			return err
		}
		return tx.Where("created_at < ?", cutoff).Delete(&ServiceStatusFlushReceipt{}).Error
	})
}
