package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GroupNotificationHealthMetric contains only minute counters. A process source
// makes repeated/uncertain flushes idempotent while independent nodes aggregate.
type GroupNotificationHealthMetric struct {
	SubsiteID    int    `gorm:"index;not null;default:0"`
	GroupName    string `gorm:"type:varchar(128);primaryKey"`
	MinuteTs     int64  `gorm:"primaryKey;autoIncrement:false;index"`
	SourceID     string `gorm:"type:varchar(32);primaryKey"`
	RequestCount int64  `gorm:"not null"`
	SuccessCount int64  `gorm:"not null"`
}

// Preserve the existing primary key while independent tenant counters from the
// same process use distinct source receipts. Legacy rows remain main-site facts.
func GroupNotificationHealthSource(siteID int, source string) string {
	if siteID == 0 {
		return source
	}
	sum := sha256.Sum256([]byte(strconv.Itoa(siteID) + ":" + source))
	return hex.EncodeToString(sum[:16])
}

func UpsertGroupNotificationHealthMetric(ctx context.Context, row *GroupNotificationHealthMetric) error {
	if row == nil || row.RequestCount == 0 {
		return nil
	}
	stored := *row
	stored.SourceID = GroupNotificationHealthSource(row.SubsiteID, row.SourceID)
	return DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "group_name"}, {Name: "minute_ts"}, {Name: "source_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"request_count": gorm.Expr("CASE WHEN group_notification_health_metrics.request_count > ? THEN group_notification_health_metrics.request_count ELSE ? END", row.RequestCount, row.RequestCount),
			"success_count": gorm.Expr("CASE WHEN group_notification_health_metrics.success_count > ? THEN group_notification_health_metrics.success_count ELSE ? END", row.SuccessCount, row.SuccessCount),
		}),
	}).Create(&stored).Error
}
