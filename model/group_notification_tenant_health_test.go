package model

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGroupNotificationTenantHealthDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := groupNotificationMatrixFixture(t, dialect)
			for range 2 {
				require.NoError(t, db.AutoMigrate(&GroupNotificationHealthMetric{}))
			}
			for _, siteID := range []int{0, 7, 8} {
				row := GroupNotificationHealthMetric{SubsiteID: siteID, GroupName: "shared", MinuteTs: 120, SourceID: "same-process", RequestCount: int64(siteID + 1)}
				require.NoError(t, UpsertGroupNotificationHealthMetric(context.Background(), &row))
				require.NoError(t, UpsertGroupNotificationHealthMetric(context.Background(), &row))
				require.Equal(t, "same-process", row.SourceID, "retry inputs remain immutable")
			}
			var rows []GroupNotificationHealthMetric
			require.NoError(t, db.Order("subsite_id").Find(&rows).Error)
			require.Len(t, rows, 3)
			for i, siteID := range []int{0, 7, 8} {
				require.Equal(t, siteID, rows[i].SubsiteID)
				require.EqualValues(t, siteID+1, rows[i].RequestCount)
			}
		})
	}
}
