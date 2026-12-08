package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

func TestOpsIncidentLifecycleDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "ops_lifecycle_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			versionQuery := "SELECT VERSION()"
			if dialect == "sqlite" {
				versionQuery = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("database %s: %s", dialect, version)
			t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })
			if dialect == "postgres" {
				db = db.Begin()
				require.NoError(t, db.Error)
				t.Cleanup(func() { assert.NoError(t, db.Rollback().Error) })
				name := fmt.Sprintf("ops_lifecycle_%d", time.Now().UnixNano())
				require.NoError(t, db.Exec("CREATE SCHEMA ?", clause.Table{Name: name}).Error)
				require.NoError(t, db.Exec("SET LOCAL search_path TO ?", clause.Table{Name: name}).Error)
			} else {
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(&model.OpsIncidentAction{}, &model.OpsIncident{})) })
			}
			previousDB := model.DB
			model.DB = db
			t.Cleanup(func() { model.DB = previousDB })
			for range 2 {
				require.NoError(t, db.AutoMigrate(&model.OpsIncident{}, &model.OpsIncidentAction{}))
			}
			ctx := context.Background()
			logs := []*model.Log{
				{Id: 1, Type: model.LogTypeError, RequestId: "request_1", UpstreamRequestId: "upstream_%", ChannelId: 7, CreatedAt: 100, ModelName: "model", Group: "Claude", Other: `{"status_code":502,"error_code":"upstream_error"}`},
				{Id: 2, Type: model.LogTypeError, RequestId: "request_2", ChannelId: 7, CreatedAt: 101, Other: `{"status_code":529}`},
				{Id: 3, Type: model.LogTypeError, RequestId: "request_3", CreatedAt: 200, Other: `{"status_code":499}`},
			}
			for _, log := range logs {
				require.NoError(t, model.IndexOpsError(ctx, log))
				require.NoError(t, model.IndexOpsError(ctx, log), "reimporting the same source must be idempotent")
			}
			filter := model.OpsIncidentFilter{StartTime: 1, EndTime: 200}
			summary, err := model.GetOpsIncidentSummary(ctx, filter)
			require.NoError(t, err)
			assert.Equal(t, model.OpsIncidentSummary{Total: 3, Unresolved: 3, Server5xx: 1, RateLimit: 1, Disconnect: 1}, summary)
			filter.RequestID = "upstream_%"
			items, total, err := model.ListOpsIncidents(ctx, filter, 0, 25)
			require.NoError(t, err)
			require.Len(t, items, 1)
			assert.Equal(t, int64(1), total, "request IDs containing wildcard characters remain exact")
			incident := items[0]
			filter.EndTime = 99
			items, total, err = model.ListOpsIncidents(ctx, filter, 0, 25)
			require.NoError(t, err)
			assert.Empty(t, items, "upstream-ID OR must not bypass the time boundary")
			assert.Zero(t, total)
			require.NoError(t, db.Callback().Create().Before("gorm:create").Register("fail_ops_action", func(tx *gorm.DB) {
				if strings.HasSuffix(tx.Statement.Table, "ops_incident_actions") {
					tx.AddError(errors.New("temporary action persistence failure"))
				}
			}))
			_, err = model.SetOpsIncidentResolution(ctx, incident.ID, 1, true, 9)
			require.Error(t, err)
			require.NoError(t, db.Callback().Create().Remove("fail_ops_action"))
			current, history, err := model.GetOpsIncident(ctx, incident.ID)
			require.NoError(t, err)
			assert.False(t, current.Resolved, "action failure must roll back the resolution")
			assert.Equal(t, int64(1), current.Revision)
			assert.Empty(t, history)
			current, err = model.SetOpsIncidentResolution(ctx, incident.ID, 1, true, 9)
			require.NoError(t, err)
			assert.True(t, current.Resolved)
			assert.Equal(t, 9, current.ResolvedBy)
			_, err = model.SetOpsIncidentResolution(ctx, incident.ID, 1, false, 10)
			require.ErrorIs(t, err, model.ErrOpsIncidentChanged, "a stale operator tab must not overwrite a newer decision")
			require.NoError(t, model.IndexOpsError(ctx, logs[0]))
			current, history, err = model.GetOpsIncident(ctx, incident.ID)
			require.NoError(t, err)
			assert.True(t, current.Resolved, "source retry must preserve an operator resolution")
			require.Len(t, history, 1)
			assert.Equal(t, int64(2), history[0].Revision)
			deleted, err := model.DeleteOldOpsIncidentBatch(ctx, 200, 1)
			require.NoError(t, err)
			assert.Equal(t, int64(1), deleted)
			var actions int64
			require.NoError(t, db.Model(&model.OpsIncidentAction{}).Count(&actions).Error)
			assert.Zero(t, actions, "the same bounded transaction removes expired metadata and its local trail")
			deleted, err = model.DeleteOldOpsIncidentBatch(ctx, 200, 1)
			require.NoError(t, err)
			assert.Equal(t, int64(1), deleted)
			items, total, err = model.ListOpsIncidents(ctx, model.OpsIncidentFilter{StartTime: 1, EndTime: 200}, 0, 25)
			require.NoError(t, err)
			require.Len(t, items, 1)
			assert.Equal(t, int64(1), total)
			assert.Equal(t, int64(200), items[0].CreatedAt, "retention cutoff is exclusive")
			for _, eventID := range []string{"attempt-a", "attempt-b"} {
				row := &model.Log{Type: model.LogTypeError, RequestId: "same-clickhouse-request", CreatedAt: 201, ChannelId: 7, Other: fmt.Sprintf(`{"status_code":502,"root_info":{"ops_event_id":%q}}`, eventID)}
				require.NoError(t, model.IndexOpsError(ctx, row))
				require.NoError(t, model.IndexOpsError(ctx, row))
			}
			items, total, err = model.ListOpsIncidents(ctx, model.OpsIncidentFilter{StartTime: 201, EndTime: 201}, 0, 25)
			require.NoError(t, err)
			assert.Equal(t, int64(2), total, "distinct ClickHouse attempts without relational IDs must remain distinct")
			require.Len(t, items, 2)
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			_, _, err = model.ListOpsIncidents(canceled, model.OpsIncidentFilter{StartTime: 1, EndTime: 300}, 0, 25)
			require.ErrorIs(t, err, context.Canceled)
			_, err = model.DeleteOldOpsIncidentBatch(canceled, 300, 1)
			require.ErrorIs(t, err, context.Canceled)
		})
	}
}

func TestOpsCenterRootPermissionsAndRecordedErrorFlow(t *testing.T) {
	user, _ := setupAccessTokenAudit(t)
	require.NoError(t, model.DB.AutoMigrate(&model.OpsIncident{}, &model.OpsIncidentAction{}, &model.PerfMetric{}))
	router := gin.New()
	router.Use(middleware.RequestId())
	RegisterOpsCenterRoutes(router.Group("/api"))
	_, adminJWT := createAccessTokenTestSession(t, user.Id, "ops-admin")
	response := accessTokenRequest(router, http.MethodGet, "/api/ops-center/incidents", adminJWT, "", "")
	assert.Equal(t, http.StatusForbidden, response.Code)
	response = accessTokenRequest(router, http.MethodGet, "/api/ops-center/incidents", "", "", "")
	assert.Equal(t, http.StatusUnauthorized, response.Code)
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleRootUser).Error)
	require.NoError(t, model.PublishUserAuthCache(user.Id))
	_, rootJWT := createAccessTokenTestSession(t, user.Id, "ops-root")
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	canceled, cancel := context.WithCancel(request.Context())
	cancel()
	c.Request = request.WithContext(canceled)
	c.Set(common.RequestIdKey, "ops-request")
	c.Set("username", user.Username)
	other := model.NewLogOther()
	other.SetPublic("status_code", 499)
	model.RecordErrorLog(c, user.Id, 7, "model", "token", "private-provider.example TOKEN", 3, 1, true, "Claude", other)
	paid := model.Log{UserId: user.Id, Username: user.Username, Type: model.LogTypeConsume, RequestId: "ops-request", CreatedAt: common.GetTimestamp(), TokenId: 3, ChannelId: 7, Quota: 125000, PromptTokens: 10, CompletionTokens: 20, Other: "{}"}
	require.NoError(t, model.LOG_DB.Create(&paid).Error)
	response = accessTokenRequest(router, http.MethodGet, "/api/ops-center/incidents?request_id=ops-request", rootJWT, "", "")
	require.Equal(t, http.StatusOK, response.Code)
	assert.NotContains(t, response.Body.String(), "private-provider.example")
	assert.NotContains(t, response.Body.String(), "TOKEN")
	var list struct {
		Success bool `json:"success"`
		Data    struct {
			Items []model.OpsIncident `json:"items"`
			Total int64               `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &list))
	require.True(t, list.Success)
	require.Len(t, list.Data.Items, 1)
	assert.Equal(t, "client_disconnect", list.Data.Items[0].Category)
	path := "/api/ops-center/incidents/" + strconv.FormatInt(list.Data.Items[0].ID, 10) + "/resolution"
	response = accessTokenRequest(router, http.MethodPut, path, rootJWT, "", `{"resolved":true,"revision":1}`)
	require.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), `"resolved":true`)
	consumption, count, err := model.GetUserLogs(user.Id, model.LogFilter{Type: model.LogTypeConsume, RequestId: "ops-request"}, 0, 25)
	require.NoError(t, err)
	require.Len(t, consumption, 1)
	assert.Equal(t, int64(1), count)
	assert.Equal(t, 125000, consumption[0].Quota, "a related attempted error or operator resolution never changes recorded usage")
	assert.Equal(t, 10, consumption[0].PromptTokens)
	assert.Equal(t, 20, consumption[0].CompletionTokens)
	body, err := common.Marshal(consumption)
	require.NoError(t, err)
	assert.NotContains(t, string(body), "failure_status_code", "consumption reads never hydrate a nearby attempt into a delivery outcome")
	response = accessTokenRequest(router, http.MethodPut, path, rootJWT, "", `{"resolved":false,"revision":1}`)
	assert.Equal(t, http.StatusConflict, response.Code)
	response = accessTokenRequest(router, http.MethodPut, path, rootJWT, "", `{"revision":2}`)
	assert.Contains(t, response.Body.String(), `"success":false`, "missing resolved must not be interpreted as false")
	response = accessTokenRequest(router, http.MethodGet, "/api/ops-center/snapshot", rootJWT, "", "")
	require.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), `"client_disconnect":1`)
	assert.Contains(t, response.Body.String(), `"server_5xx":0`)
	require.NoError(t, model.DB.Create(&model.PerfMetric{ModelName: "model", Group: "Claude", BucketTs: common.GetTimestamp() - 60, RequestCount: 4, SuccessCount: 3, TotalLatencyMs: 10000, TtftSumMs: 750, TtftCount: 2}).Error)
	response = accessTokenRequest(router, http.MethodGet, "/api/ops-center/snapshot", rootJWT, "", "")
	assert.Contains(t, response.Body.String(), `"requests":4`)
	assert.Contains(t, response.Body.String(), `"total_latency_ms":10000`)
	assert.Contains(t, response.Body.String(), `"ttft_sum_ms":750`)
	assert.Contains(t, response.Body.String(), `"ttft_count":2`)
	common.OptionMapRWMutex.Lock()
	previous, existed := common.OptionMap[service.OpsCenterRetentionOption]
	delete(common.OptionMap, service.OpsCenterRetentionOption)
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		defer common.OptionMapRWMutex.Unlock()
		if existed {
			common.OptionMap[service.OpsCenterRetentionOption] = previous
		} else {
			delete(common.OptionMap, service.OpsCenterRetentionOption)
		}
	})
	response = accessTokenRequest(router, http.MethodGet, "/api/ops-center/settings", rootJWT, "", "")
	assert.Contains(t, response.Body.String(), `"retention_days":7`)
	response = accessTokenRequest(router, http.MethodPut, "/api/ops-center/settings", rootJWT, "", `{"retention_days":366}`)
	assert.Contains(t, response.Body.String(), `"success":false`)
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("fail_ops_setting", func(tx *gorm.DB) {
		if tx.Statement.Table == "options" {
			tx.AddError(errors.New("temporary settings failure"))
		}
	}))
	response = accessTokenRequest(router, http.MethodPut, "/api/ops-center/settings", rootJWT, "", `{"retention_days":1}`)
	assert.Contains(t, response.Body.String(), `"success":false`)
	require.NoError(t, model.DB.Callback().Create().Remove("fail_ops_setting"))
	response = accessTokenRequest(router, http.MethodGet, "/api/ops-center/settings", rootJWT, "", "")
	assert.Contains(t, response.Body.String(), `"retention_days":7`, "a failed persistence must not update the live setting")
}
