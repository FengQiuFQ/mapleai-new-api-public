package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestDashboardUsageDetails(t *testing.T) {
	for _, tc := range []struct {
		name, other string
		quota       int
		standard    float64
		known       bool
	}{
		{"historical rate snapshot", `{"group_ratio":0.15}`, 30, 200, true},
		{"personal rate is already included", `{"group_ratio":0.13,"user_group_ratio":0.13}`, 26, 200, true},
		{"explicit base for free route", `{"group_ratio":0,"standard_quota":200}`, 0, 200, true},
		{"no history is not invented", `{}`, 30, 0, false},
		{"zero rate without a base is unknown", `{"group_ratio":0}`, 0, 0, false},
		{"negative rate is invalid", `{"group_ratio":-1}`, 30, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := dashboardUsageDetails(&Log{Quota: tc.quota, Other: tc.other, PromptTokens: 11, CompletionTokens: 3})
			require.Equal(t, tc.known, data.StandardCount == 1)
			require.Equal(t, tc.standard, data.StandardQuota)
			require.EqualValues(t, 11, data.PromptTokens)
			require.EqualValues(t, 3, data.CompletionTokens)
			require.Equal(t, 1, data.TokenSplitCount)
		})
	}
}

func TestDashboardUsageDetailsDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := tokenCreateVerificationFixture(t, dialect)
			legacySchema := struct {
				Id        int `gorm:"primaryKey"`
				UserID    int
				Count     int
				Quota     int
				TokenUsed int
				CreatedAt int64
			}{UserID: 9, Count: 1, Quota: 7, TokenUsed: 8, CreatedAt: 3600}
			require.NoError(t, db.Table("quota_data").Migrator().CreateTable(&legacySchema))
			require.NoError(t, db.Table("quota_data").Create(&legacySchema).Error)
			for range 2 {
				require.NoError(t, db.AutoMigrate(&QuotaData{}, &UsageLogOutbox{}))
			}
			legacy := QuotaData{UserID: 7, Count: 1, Quota: 30, TokenUsed: 14, CreatedAt: 3600}
			require.NoError(t, db.Create(&legacy).Error)
			log := &Log{UserId: 7, Type: LogTypeConsume, CreatedAt: 3661, Quota: 30, PromptTokens: 11, CompletionTokens: 3, Other: `{"group_ratio":0.15}`}
			key, hash, payload, err := usageLogIdentity("existing-details", log)
			require.NoError(t, err)
			receipt := UsageLogOutbox{EventKey: key, PayloadHash: hash, Payload: string(payload), QuotaDataID: legacy.Id, Status: "delivered"}
			require.NoError(t, db.Create(&receipt).Error)
			for range 2 {
				require.NoError(t, MigrateDashboardUsageDetails(db))
			}
			var updated QuotaData
			require.NoError(t, db.First(&updated, legacy.Id).Error)
			require.Equal(t, float64(200), updated.StandardQuota)
			require.Equal(t, 1, updated.StandardCount)
			require.EqualValues(t, 11, updated.PromptTokens)
			require.EqualValues(t, 3, updated.CompletionTokens)
			require.Equal(t, legacy.Quota, updated.Quota)
			require.Equal(t, legacy.CreatedAt, updated.CreatedAt)
			var unchanged UsageLogOutbox
			require.NoError(t, db.First(&unchanged, receipt.ID).Error)
			require.Equal(t, receipt.Payload, unchanged.Payload)
			require.Equal(t, receipt.PayloadHash, unchanged.PayloadHash)
			rows, err := GetQuotaDataByUserId(7, 0, 7200)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Equal(t, float64(200), rows[0].StandardQuota)
			require.EqualValues(t, 11, rows[0].PromptTokens)
			oldExport := common.DataExportEnabled
			common.DataExportEnabled = true
			t.Cleanup(func() { common.DataExportEnabled = oldExport })
			freezeQuotaData(log, "test-node")
			require.NoError(t, EnqueueUsageLogWithTx(db, "fresh-details", log))
			rows, err = GetQuotaDataByUserId(7, 0, 7200)
			require.NoError(t, err)
			require.Equal(t, float64(400), rows[0].StandardQuota)
			require.Equal(t, 2, rows[0].StandardCount)
			require.EqualValues(t, 22, rows[0].PromptTokens)
			// Receipt rows share a bucket, but one cache flush must add its
			// delta only once, without altering either immutable receipt row.
			LogQuotaData(QuotaDataLogParams{UserID: 7, CreatedAt: 3661, TokenUsed: 14, Details: dashboardUsageDetails(&Log{PromptTokens: 11, CompletionTokens: 3, Other: `{}`})})
			SaveQuotaDataCache()
			SaveQuotaDataCache()
			rows, err = GetQuotaDataByUserId(7, 0, 7200)
			require.NoError(t, err)
			require.EqualValues(t, 33, rows[0].PromptTokens)
			require.EqualValues(t, 9, rows[0].CompletionTokens)
			require.Equal(t, 3, rows[0].Count)
			require.Equal(t, 3, rows[0].TokenSplitCount)
			require.Equal(t, float64(400), rows[0].StandardQuota)
			require.NoError(t, db.First(&updated, legacy.Id).Error)
			require.Equal(t, 1, updated.Count, "cached usage must not mutate a receipt-owned row")
			var preserved QuotaData
			require.NoError(t, db.First(&preserved, legacySchema.Id).Error)
			require.Equal(t, legacySchema.Quota, preserved.Quota)
			require.Zero(t, preserved.StandardCount, "unknown historical pricing is not invented")
			require.Zero(t, preserved.TokenSplitCount, "unknown historical splits are not measured zero")
			// Retention may delete the aggregate while its receipt remains.
			require.NoError(t, db.Delete(&QuotaData{}, legacy.Id).Error)
			require.NoError(t, MigrateDashboardUsageDetails(db))
			var remaining int64
			require.NoError(t, db.Model(&QuotaData{}).Where("id = ?", legacy.Id).Count(&remaining).Error)
			require.Zero(t, remaining, "migration must not recreate deleted history")
		})
	}
}

func TestDashboardTaskBillingDetailsDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := tokenCreateVerificationFixture(t, dialect)
			require.NoError(t, db.AutoMigrate(&QuotaData{}))
			previousExport, previousCache := common.DataExportEnabled, CacheQuotaData
			common.DataExportEnabled, CacheQuotaData = true, make(map[string]*QuotaData)
			t.Cleanup(func() { common.DataExportEnabled, CacheQuotaData = previousExport, previousCache })
			log := &Log{UserId: 7, Type: LogTypeConsume, CreatedAt: 3661, Quota: 30, Other: `{"group_ratio":0.15}`}
			PublishPreparedTaskBillingLog(RecordTaskBillingLogParams{UserId: 7, LogType: LogTypeConsume, Quota: 30}, log)
			SaveQuotaDataCache()
			rows, err := GetQuotaDataByUserId(7, 0, 7200)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Equal(t, float64(200), rows[0].StandardQuota)
			require.Equal(t, 1, rows[0].StandardCount)
			require.Equal(t, 1, rows[0].TokenSplitCount)
			require.Zero(t, rows[0].PromptTokens)
			require.Zero(t, rows[0].CompletionTokens)
		})
	}
}
