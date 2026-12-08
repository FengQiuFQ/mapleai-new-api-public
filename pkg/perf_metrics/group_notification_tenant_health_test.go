package perfmetrics

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestGroupNotificationTenantMinuteHealthSurvivesFlushAndRestart(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	previousDB, previousRedis := model.DB, common.RedisEnabled
	model.DB, common.RedisEnabled = db, false
	t.Cleanup(func() { model.DB, common.RedisEnabled = previousDB, previousRedis })
	require.NoError(t, db.AutoMigrate(&model.GroupNotificationHealthMetric{}))
	groupHealthMutex.Lock()
	previous := groupHealthMinutes
	groupHealthMinutes = map[groupHealthMinute]groupHealthCount{}
	groupHealthMutex.Unlock()
	statusSamples.Lock()
	previousHot := statusSamples.hot
	statusSamples.hot = map[statusSampleKey]model.ServiceStatusMetric{}
	statusSamples.Unlock()
	t.Cleanup(func() {
		groupHealthMutex.Lock()
		groupHealthMinutes = previous
		groupHealthMutex.Unlock()
		statusSamples.Lock()
		statusSamples.hot = previousHot
		statusSamples.Unlock()
	})
	settings := perf_metrics_setting.GetSetting()
	enabled := settings.Enabled
	settings.Enabled = true
	t.Cleanup(func() { settings.Enabled = enabled })
	now := time.Now().Unix()
	for range 5 {
		Record(Sample{SubsiteID: 7, Group: "same", Model: "tenant-model", Success: false})
		Record(Sample{SubsiteID: 8, Group: "same", Model: "tenant-model", Success: true})
	}
	for range 100 {
		recordGroupNotificationHealth(Sample{Group: "same", Success: true}, now)
	}
	assertScoped := func() {
		for _, expected := range []struct {
			siteID         int
			count, success int64
		}{{0, 100, 100}, {7, 5, 0}, {8, 5, 5}} {
			count, success, err := QueryGroupNotificationTenantHealth(context.Background(), expected.siteID, "same", time.Now().Unix())
			require.NoError(t, err)
			require.Equal(t, expected.count, count)
			require.Equal(t, expected.success, success)
		}
	}
	assertScoped()
	flushGroupNotificationHealth(now)
	flushGroupNotificationHealth(now)
	assertScoped()
	groupHealthMutex.Lock()
	groupHealthMinutes = map[groupHealthMinute]groupHealthCount{}
	groupHealthMutex.Unlock()
	assertScoped()
}
