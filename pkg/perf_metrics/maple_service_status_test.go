package perfmetrics

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServiceStatusRejectsUnknownRanges(t *testing.T) {
	for _, rangeKey := range []string{"", "1h", "24H", "90m "} {
		_, err := QueryServiceStatus(rangeKey, []string{"a"})
		assert.ErrorIs(t, err, ErrInvalidServiceStatusRange, "range %q", rangeKey)
	}
}

// TEST_PERF_MYSQL_DSN / TEST_PERF_POSTGRES_DSN optionally run the report
// against isolated real MySQL/PostgreSQL databases.
func TestServiceStatusReport(t *testing.T) {
	for _, dialect := range []struct{ name, env string }{
		{"sqlite", ""}, {"mysql", "TEST_PERF_MYSQL_DSN"}, {"postgres", "TEST_PERF_POSTGRES_DSN"},
	} {
		t.Run(dialect.name, func(t *testing.T) {
			dsn := ""
			if dialect.env != "" {
				dsn = os.Getenv(dialect.env)
				if dsn == "" {
					t.Skip("isolated test database DSN is not configured")
				}
			}
			t.Setenv("SQL_DSN", dsn)
			oldDB, oldPath, oldMaster, oldRedis := model.DB, common.SQLitePath, common.IsMasterNode, common.RedisEnabled
			oldType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
			common.SQLitePath, common.IsMasterNode, common.RedisEnabled = filepath.Join(t.TempDir(), "status.db"), true, false
			hotBuckets.Clear()
			t.Cleanup(func() {
				model.DB, common.SQLitePath, common.IsMasterNode, common.RedisEnabled = oldDB, oldPath, oldMaster, oldRedis
				common.SetDatabaseTypes(oldType, oldLogType)
				hotBuckets.Clear()
			})
			require.NoError(t, model.InitDB())
			db := model.DB
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
			require.NoError(t, db.Migrator().DropTable(&model.PerfMetric{}))
			require.NoError(t, db.AutoMigrate(&model.PerfMetric{}))

			now := time.Date(2026, 9, 14, 12, 37, 0, 0, time.UTC)
			at := func(day, hour, minute int) int64 {
				return time.Date(2026, 9, day, hour, minute, 0, 0, time.UTC).Unix()
			}
			for _, row := range []model.PerfMetric{
				{ModelName: "m1", Group: "a", BucketTs: at(14, 11, 10), RequestCount: 10, SuccessCount: 9, TotalLatencyMs: 10000, TtftSumMs: 2000, TtftCount: 4},
				{ModelName: "m2", Group: "a", BucketTs: at(14, 11, 10), RequestCount: 10, SuccessCount: 10, TotalLatencyMs: 30000},
				{ModelName: "m1", Group: "a", BucketTs: at(14, 11, 5), RequestCount: 5, SuccessCount: 5, TotalLatencyMs: 5000},
				{ModelName: "m1", Group: "hidden", BucketTs: at(14, 11, 10), RequestCount: 100},
				{ModelName: "m1", Group: "auto", BucketTs: at(14, 11, 10), RequestCount: 7},
			} {
				require.NoError(t, model.UpsertPerfMetric(&row))
			}
			for key, sample := range map[bucketKey]Sample{
				{model: "m1", group: "a", bucketTs: at(14, 12, 35)}:      {LatencyMs: 500},
				{model: "m1", group: "b", bucketTs: at(14, 12, 30)}:      {Success: true, LatencyMs: 800, HasTtft: true, TtftMs: 300},
				{model: "m1", group: "hidden", bucketTs: at(14, 12, 35)}: {Success: true},
				{model: "m1", group: "a", bucketTs: at(14, 12, 40)}:      {Success: true},
			} {
				bucket := &atomicBucket{}
				bucket.add(sample)
				hotBuckets.Store(key, bucket)
			}

			t.Run("fixed bucket count per range, aligned to the step", func(t *testing.T) {
				for _, tc := range []struct {
					rangeKey string
					storage  int64
					step     int64
					count    int
					start    int64
				}{
					{"90m", 300, 300, 18, at(14, 11, 10)},
					{"90m", 60, 300, 18, at(14, 11, 10)},
					{"90m", 3600, 3600, 2, at(14, 11, 0)},
					{"24h", 300, 3600, 24, at(13, 13, 0)},
					{"7d", 3600, 6 * 3600, 28, at(7, 18, 0)},
					{"30d", 3600, 24 * 3600, 30, time.Date(2026, 8, 16, 0, 0, 0, 0, time.UTC).Unix()},
				} {
					status, err := buildServiceStatus(tc.rangeKey, []string{"idle"}, now, tc.storage)
					require.NoError(t, err)
					assert.Equal(t, tc.step, status.StepSeconds, tc.rangeKey)
					assert.Equal(t, tc.storage, status.BucketSeconds, tc.rangeKey)
					assert.Equal(t, tc.start, status.WindowStart, tc.rangeKey)
					assert.Equal(t, now.Unix(), status.WindowEnd, tc.rangeKey)
					require.Len(t, status.Groups, 1)
					buckets := status.Groups[0].Buckets
					require.Len(t, buckets, tc.count, tc.rangeKey)
					assert.Equal(t, tc.start, buckets[0].Start, tc.rangeKey)
					assert.Equal(t, tc.start+int64(tc.count-1)*tc.step, buckets[tc.count-1].Start, tc.rangeKey)
					assert.LessOrEqual(t, buckets[tc.count-1].Start, now.Unix(), tc.rangeKey)
				}
			})

			t.Run("only usable groups are reported, merging stored and hot counters", func(t *testing.T) {
				status, err := buildServiceStatus("90m", []string{"b", "a", "auto", "a"}, now, 300)
				require.NoError(t, err)
				require.Len(t, status.Groups, 2)
				a, b := status.Groups[0], status.Groups[1]
				assert.Equal(t, "a", a.Group)
				assert.Equal(t, "b", b.Group)

				require.Len(t, a.Buckets, 18)
				assert.Equal(t, ServiceStatusBucket{Start: at(14, 11, 10), ServiceStatusStats: ServiceStatusStats{
					RequestCount: 20, SuccessCount: 19, AvgLatencyMs: new(int64(2000)), AvgTtftMs: new(int64(500)),
				}}, a.Buckets[0])
				assert.Equal(t, ServiceStatusBucket{Start: at(14, 12, 35), ServiceStatusStats: ServiceStatusStats{
					RequestCount: 1, AvgLatencyMs: new(int64(500)),
				}}, a.Buckets[17])
				for _, bucket := range a.Buckets[1:17] {
					assert.Equal(t, ServiceStatusStats{}, bucket.ServiceStatusStats, "bucket %d", bucket.Start)
				}
				assert.Equal(t, ServiceStatusStats{RequestCount: 21, SuccessCount: 19, AvgLatencyMs: new(int64(1928)), AvgTtftMs: new(int64(500))}, a.ServiceStatusStats)
				assert.Equal(t, ServiceStatusStats{RequestCount: 1, SuccessCount: 1, AvgLatencyMs: new(int64(800)), AvgTtftMs: new(int64(300))}, b.ServiceStatusStats)
				assert.Equal(t, ServiceStatusStats{RequestCount: 22, SuccessCount: 20, AvgLatencyMs: new(int64(1877)), AvgTtftMs: new(int64(460))}, status.Overall)

				encoded, err := common.Marshal(status)
				require.NoError(t, err)
				assert.Contains(t, string(encoded), `"start":`)
				assert.Contains(t, string(encoded), `"avg_ttft_ms":null`)
				assert.NotContains(t, string(encoded), "hidden")
				assert.NotContains(t, string(encoded), "auto")
				assert.NotContains(t, string(encoded), "channel")
			})

			t.Run("stored buckets inside one step are merged", func(t *testing.T) {
				status, err := buildServiceStatus("24h", []string{"a"}, now, 300)
				require.NoError(t, err)
				buckets := status.Groups[0].Buckets
				require.Len(t, buckets, 24)
				assert.Equal(t, at(14, 11, 0), buckets[22].Start)
				assert.Equal(t, int64(25), buckets[22].RequestCount)
				assert.Equal(t, int64(24), buckets[22].SuccessCount)
				assert.Equal(t, int64(1), buckets[23].RequestCount)
			})

			t.Run("no traffic is reported as empty, not as zero availability", func(t *testing.T) {
				idle, err := buildServiceStatus("7d", []string{"idle"}, now, 3600)
				require.NoError(t, err)
				require.Len(t, idle.Groups, 1)
				assert.Equal(t, ServiceStatusStats{}, idle.Groups[0].ServiceStatusStats)
				assert.Equal(t, ServiceStatusStats{}, idle.Overall)

				for _, groups := range [][]string{nil, {}, {"auto"}} {
					none, err := buildServiceStatus("24h", groups, now, 3600)
					require.NoError(t, err)
					assert.Empty(t, none.Groups)
					assert.NotNil(t, none.Groups)
					assert.Equal(t, ServiceStatusStats{}, none.Overall)
				}
			})
		})
	}
}
