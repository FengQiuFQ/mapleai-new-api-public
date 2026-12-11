package router

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	sqlmysql "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type appSyncTestFixture struct {
	db       *gorm.DB
	router   *gin.Engine
	nextUser int
}

type appSyncTestClient struct {
	router *gin.Engine
	user   model.User
	auth   *service.AuthBundle
}

type appSyncTestResponse struct {
	Success bool              `json:"success"`
	Code    string            `json:"code"`
	Data    common.RawMessage `json:"data"`
}

func appSyncDatabaseFixture(t *testing.T, dialect string) *appSyncTestFixture {
	t.Helper()
	var driver gorm.Dialector
	config := &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)}
	name := fmt.Sprintf("app_sync_%d", time.Now().UnixNano())
	if dialect == "sqlite" {
		// Deliberately use deferred transactions: the production state INSERT
		// must acquire the writer lock before a concurrent snapshot is read.
		driver = sqlite.Open(t.TempDir() + "/sync.db?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)")
	} else {
		dsn := os.Getenv("TEST_MYSQL_DSN")
		if dialect == "postgres" {
			dsn = os.Getenv("TEST_POSTGRES_DSN")
		}
		if dsn == "" {
			t.Skip("isolated " + dialect + " fixture is not configured")
		}
		var adminDriver gorm.Dialector
		if dialect == "mysql" {
			adminDriver = mysql.Open(dsn)
		} else {
			adminDriver = postgres.Open(dsn)
		}
		admin, err := gorm.Open(adminDriver, config)
		require.NoError(t, err)
		adminSQL, err := admin.DB()
		require.NoError(t, err)
		if dialect == "mysql" {
			require.NoError(t, admin.Exec("CREATE DATABASE "+name).Error)
			dsnConfig, err := sqlmysql.ParseDSN(dsn)
			require.NoError(t, err)
			dsnConfig.DBName = name
			driver = mysql.Open(dsnConfig.FormatDSN())
			t.Cleanup(func() {
				require.NoError(t, admin.Exec("DROP DATABASE "+name).Error)
				require.NoError(t, adminSQL.Close())
			})
		} else {
			require.NoError(t, admin.Exec("CREATE SCHEMA "+name).Error)
			parsed, err := url.Parse(dsn)
			require.NoError(t, err)
			query := parsed.Query()
			query.Set("search_path", name)
			parsed.RawQuery = query.Encode()
			driver = postgres.Open(parsed.String())
			t.Cleanup(func() {
				require.NoError(t, admin.Exec("DROP SCHEMA "+name+" CASCADE").Error)
				require.NoError(t, adminSQL.Close())
			})
		}
	}
	db, err := gorm.Open(driver, config)
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(8)
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis, previousMemory, previousSecret := common.RedisEnabled, common.MemoryCacheEnabled, common.SessionSecret
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
	common.RedisEnabled, common.MemoryCacheEnabled = false, false
	common.SessionSecret = "app-sync-session-fixture-secret"
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousType, previousLogType)
		common.RedisEnabled, common.MemoryCacheEnabled, common.SessionSecret = previousRedis, previousMemory, previousSecret
		require.NoError(t, sqlDB.Close())
	})
	var version string
	versionQuery := "SELECT version()"
	if dialect == "sqlite" {
		versionQuery = "SELECT sqlite_version()"
	}
	require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database: %s %s", dialect, version)

	// Upgrade an existing account database twice, preserving the account.
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}))
	existing := model.User{Username: "sync-existing", AffCode: "sync-existing", Email: "existing@example.test", Status: common.UserStatusEnabled, Role: common.RoleCommonUser, AuthVersion: 1}
	require.NoError(t, db.Create(&existing).Error)
	for range 2 {
		require.NoError(t, db.AutoMigrate(model.AppSyncMigrationModels()...))
		require.NoError(t, model.MigrateAppSyncQuota(db))
	}
	var preserved model.User
	require.NoError(t, db.First(&preserved, existing.Id).Error)
	assert.Equal(t, existing.Email, preserved.Email)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		tenantID, _ := strconv.Atoi(c.GetHeader("X-Sync-Test-Tenant"))
		if tenantID > 0 {
			c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: tenantID}))
		}
		c.Next()
	})
	RegisterAppSyncRoutes(router.Group("/api"))
	return &appSyncTestFixture{db: db, router: router}
}

func (f *appSyncTestFixture) client(t *testing.T, tenantID int) appSyncTestClient {
	t.Helper()
	f.nextUser++
	name := fmt.Sprintf("sync-user-%d", f.nextUser)
	user := model.User{Username: name, AffCode: name, SubsiteID: tenantID, Status: common.UserStatusEnabled, Role: common.RoleCommonUser, AuthVersion: 1}
	require.NoError(t, f.db.Create(&user).Error)
	auth, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "cloud-sync-contract")
	require.NoError(t, err)
	return appSyncTestClient{router: f.router, user: user, auth: auth}
}

func (client appSyncTestClient) request(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/app/sync"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Sync-Test-Tenant", strconv.Itoa(client.user.SubsiteID))
	if client.auth != nil {
		req.Header.Set("Authorization", "Bearer "+client.auth.AccessToken)
		req.Header.Set("New-Api-User", strconv.Itoa(client.user.Id))
		req.Header.Set("X-Auth-Session", client.auth.Session.SID)
	}
	rec := httptest.NewRecorder()
	client.router.ServeHTTP(rec, req)
	return rec
}

func (client appSyncTestClient) call(t *testing.T, status int, method, path string, input any) appSyncTestResponse {
	t.Helper()
	var body []byte
	var err error
	if input != nil {
		body, err = common.Marshal(input)
		require.NoError(t, err)
	}
	rec := client.request(method, path, string(body))
	require.Equal(t, status, rec.Code, "response: %.256s", rec.Body.String())
	var result appSyncTestResponse
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &result))
	assert.Equal(t, status == http.StatusOK, result.Success)
	return result
}

func appSyncResponseData[T any](t *testing.T, response appSyncTestResponse) T {
	t.Helper()
	var data T
	require.NoError(t, common.Unmarshal(response.Data, &data))
	return data
}

func (client appSyncTestClient) enable(t *testing.T) {
	t.Helper()
	client.call(t, http.StatusOK, http.MethodPut, "/key-check", map[string]any{"key_check": base64.StdEncoding.EncodeToString([]byte("key-check"))})
}

func (client appSyncTestClient) put(t *testing.T, status int, kind, id string, baseRev int64, blob string, deleted bool) model.AppSyncItem {
	t.Helper()
	result := client.call(t, status, http.MethodPut, "/items/"+kind+"/"+id, map[string]any{"base_rev": baseRev, "blob": blob, "deleted": deleted})
	if status != http.StatusOK && result.Code != "sync_conflict" {
		return model.AppSyncItem{}
	}
	return appSyncResponseData[model.AppSyncItem](t, result)
}

func TestAppSyncDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := appSyncDatabaseFixture(t, dialect)
			t.Run("state_keys_kinds_and_identity", func(t *testing.T) {
				client := f.client(t, 0)
				anonymous := client
				anonymous.auth = nil
				anonymous.call(t, http.StatusUnauthorized, http.MethodGet, "/state", nil)
				initial := appSyncResponseData[model.AppSyncState](t, client.call(t, http.StatusOK, http.MethodGet, "/state", nil))
				assert.False(t, initial.Enabled)
				assert.Equal(t, int64(8<<20), initial.QuotaBytes)
				assert.Zero(t, initial.UsedBytes)
				assert.Empty(t, initial.KeyCheck)
				client.put(t, http.StatusConflict, "settings", "shared", 0, "YWJj", false)
				client.enable(t)
				first := appSyncResponseData[model.AppSyncState](t, client.call(t, http.StatusOK, http.MethodGet, "/state", nil))
				client.enable(t)
				repeated := appSyncResponseData[model.AppSyncState](t, client.call(t, http.StatusOK, http.MethodGet, "/state", nil))
				assert.Equal(t, first, repeated)
				assert.Equal(t, int64(9), first.UsedBytes)
				assert.Equal(t, "a2V5LWNoZWNr", string(first.KeyCheck))
				client.call(t, http.StatusConflict, http.MethodPut, "/key-check", map[string]any{"key_check": "b3RoZXI="})
				for _, kind := range []string{"settings", "provider", "character", "memory", "conversation", "scheduled_task"} {
					item := client.put(t, http.StatusOK, kind, "shared", 0, "AAEC/w==", false)
					assert.Equal(t, kind, item.Kind)
					assert.Equal(t, "AAEC/w==", string(item.Blob))
				}
				client.put(t, http.StatusOK, "settings", "Case", 0, "YWJj", false)
				client.put(t, http.StatusOK, "settings", "case", 0, "eHl6", false)
				page := appSyncResponseData[model.AppSyncPage](t, client.call(t, http.StatusOK, http.MethodGet, "/items", nil))
				require.Len(t, page.Items, 8)
				assert.False(t, page.HasMore)
				assert.Equal(t, "AAEC/w==", string(page.Items[0].Blob), "metadata query must not omit ciphertext on the full read")
				require.NoError(t, f.db.AutoMigrate(model.AppSyncMigrationModels()...))
				restarted := appSyncResponseData[model.AppSyncPage](t, client.call(t, http.StatusOK, http.MethodGet, "/items", nil))
				assert.Equal(t, page, restarted, "a repeated migration preserves ciphertext and revision order")
				other := f.client(t, 0)
				other.enable(t)
				otherPage := appSyncResponseData[model.AppSyncPage](t, other.call(t, http.StatusOK, http.MethodGet, "/items", nil))
				assert.Empty(t, otherPage.Items)
				other.call(t, http.StatusConflict, http.MethodGet, "/items?since="+page.Cursor, nil)
				tenant := f.client(t, 7)
				tenant.enable(t)
				tenant.put(t, http.StatusOK, "settings", "shared", 0, "dGVuYW50", false)
				tenantPage := appSyncResponseData[model.AppSyncPage](t, tenant.call(t, http.StatusOK, http.MethodGet, "/items", nil))
				require.Len(t, tenantPage.Items, 1)
				assert.Equal(t, "dGVuYW50", string(tenantPage.Items[0].Blob))
				wrongTenant := tenant
				wrongTenant.user.SubsiteID = 8
				wrongTenant.call(t, http.StatusUnauthorized, http.MethodGet, "/state", nil)
				mainAsTenant := client
				mainAsTenant.user.SubsiteID = 7
				mainAsTenant.call(t, http.StatusUnauthorized, http.MethodGet, "/state", nil)
				client.call(t, http.StatusOK, http.MethodPut, "/items/settings/owner", map[string]any{"base_rev": 0, "blob": "b3duZXI=", "user_id": other.user.Id, "subsite_id": 7})
				otherPage = appSyncResponseData[model.AppSyncPage](t, other.call(t, http.StatusOK, http.MethodGet, "/items", nil))
				assert.Empty(t, otherPage.Items, "body owner fields must not select another account")
			})
			t.Run("absent_delete_is_read_only", func(t *testing.T) {
				client := f.client(t, 0)
				client.enable(t)
				before := appSyncResponseData[model.AppSyncPage](t, client.call(t, http.StatusOK, http.MethodGet, "/items", nil))
				var original model.AppSyncState
				require.NoError(t, f.db.Where("user_id = ? AND subsite_id = ?", client.user.Id, 0).First(&original).Error)
				for _, id := range []string{"never-synced", "never-synced", "another-absent"} {
					item := client.put(t, http.StatusOK, "conversation", id, 0, "", true)
					assert.Equal(t, id, item.ItemID)
					assert.True(t, item.Deleted)
					assert.Zero(t, item.Rev)
				}
				client.put(t, http.StatusConflict, "conversation", "stale-absent", 1, "", true)
				var rows int64
				require.NoError(t, f.db.Model(&model.AppSyncItem{}).Where("user_id = ? AND subsite_id = ?", client.user.Id, 0).Count(&rows).Error)
				assert.Zero(t, rows)
				var unchanged model.AppSyncState
				require.NoError(t, f.db.Where("user_id = ? AND subsite_id = ?", client.user.Id, 0).First(&unchanged).Error)
				assert.Equal(t, original, unchanged)
				after := appSyncResponseData[model.AppSyncPage](t, client.call(t, http.StatusOK, http.MethodGet, "/items?since="+before.Cursor, nil))
				assert.Empty(t, after.Items)
				assert.Equal(t, before.Cursor, after.Cursor)
			})
			t.Run("revision_pagination_and_tombstone", func(t *testing.T) {
				client := f.client(t, 0)
				client.enable(t)
				a := client.put(t, http.StatusOK, "conversation", "a", 0, "YQ==", false)
				b := client.put(t, http.StatusOK, "conversation", "b", 0, "Yg==", false)
				cItem := client.put(t, http.StatusOK, "conversation", "c", 0, "Yw==", false)
				conflict := client.put(t, http.StatusConflict, "conversation", "a", 0, "c3RhbGU=", false)
				assert.Equal(t, a, conflict)
				body, err := common.Marshal(map[string]any{"base_rev": a.Rev, "blob": "d2lubmVy"})
				require.NoError(t, err)
				start := make(chan struct{})
				results := make(chan *httptest.ResponseRecorder, 2)
				var workers sync.WaitGroup
				for range 2 {
					workers.Go(func() { <-start; results <- client.request(http.MethodPut, "/items/conversation/a", string(body)) })
				}
				close(start)
				workers.Wait()
				close(results)
				statuses := map[int]int{}
				for result := range results {
					statuses[result.Code]++
					if result.Code != 200 && result.Code != 409 {
						t.Errorf("unexpected response: %.256s", result.Body.String())
					}
				}
				assert.Equal(t, map[int]int{200: 1, 409: 1}, statuses)
				first := appSyncResponseData[model.AppSyncPage](t, client.call(t, http.StatusOK, http.MethodGet, "/items?kind=conversation&limit=1", nil))
				require.Len(t, first.Items, 1)
				assert.True(t, first.HasMore)
				assert.Equal(t, "b", first.Items[0].ItemID)
				// Updating the next row and deleting the already returned row both
				// remain visible beyond the previous cursor without skipping either.
				client.put(t, http.StatusOK, "conversation", "c", cItem.Rev, "dXBkYXRlZA==", false)
				deleted := client.put(t, http.StatusOK, "conversation", "b", b.Rev, "", true)
				assert.True(t, deleted.Deleted)
				assert.Zero(t, deleted.Size)
				assert.Empty(t, deleted.Blob)
				client.put(t, http.StatusConflict, "conversation", "b", b.Rev, "cmV2aXZl", false)
				replayed := client.put(t, http.StatusConflict, "conversation", "b", b.Rev, "", true)
				assert.Equal(t, deleted, replayed, "a saved tombstone still rejects an earlier revision")
				next := appSyncResponseData[model.AppSyncPage](t, client.call(t, http.StatusOK, http.MethodGet, "/items?kind=conversation&since="+first.Cursor+"&limit=200", nil))
				require.Len(t, next.Items, 3)
				assert.Equal(t, "a", next.Items[0].ItemID)
				assert.Equal(t, "c", next.Items[1].ItemID)
				assert.Equal(t, "dXBkYXRlZA==", string(next.Items[1].Blob))
				assert.True(t, next.Items[2].Deleted)
				assert.False(t, next.HasMore)
				empty := appSyncResponseData[model.AppSyncPage](t, client.call(t, http.StatusOK, http.MethodGet, "/items?kind=conversation&since="+next.Cursor, nil))
				assert.Empty(t, empty.Items)
				assert.False(t, empty.HasMore)
				client.call(t, http.StatusConflict, http.MethodGet, "/items?kind=settings&since="+next.Cursor, nil)
			})
			t.Run("ciphertext_and_page_size", func(t *testing.T) {
				client := f.client(t, 0)
				client.enable(t)
				blob := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 4<<20)))
				secondBlob := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("y", (4<<20)-9)))
				client.put(t, http.StatusOK, "memory", "large-a", 0, blob, false)
				client.put(t, http.StatusOK, "memory", "large-b", 0, secondBlob, false)
				rec := client.request(http.MethodGet, "/items?limit=200", "")
				require.Equal(t, http.StatusOK, rec.Code)
				assert.LessOrEqual(t, rec.Body.Len(), 8<<20)
				var response appSyncTestResponse
				require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
				first := appSyncResponseData[model.AppSyncPage](t, response)
				require.Len(t, first.Items, 1)
				assert.True(t, blob == string(first.Items[0].Blob), "maximum-sized ciphertext must return byte-for-byte")
				assert.Equal(t, int64(4<<20), first.Items[0].Size)
				assert.True(t, first.HasMore)
				second := appSyncResponseData[model.AppSyncPage](t, client.call(t, http.StatusOK, http.MethodGet, "/items?since="+first.Cursor, nil))
				require.Len(t, second.Items, 1)
				assert.Equal(t, "large-b", second.Items[0].ItemID)
				assert.True(t, secondBlob == string(second.Items[0].Blob), "continuation must return the full ciphertext")
				assert.False(t, second.HasMore)
				tooLarge := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", (4<<20)+1)))
				client.put(t, http.StatusRequestEntityTooLarge, "memory", "too-large", 0, tooLarge, false)
				state := appSyncResponseData[model.AppSyncState](t, client.call(t, http.StatusOK, http.MethodGet, "/state", nil))
				assert.Equal(t, int64(8<<20), state.UsedBytes)
				client.put(t, http.StatusForbidden, "memory", "over-quota", 0, "YQ==", false)
			})
			t.Run("concurrent_quota_and_release", func(t *testing.T) {
				client := f.client(t, 0)
				client.enable(t)
				client.put(t, http.StatusOK, "settings", "reserve-a", 0, base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 4<<20))), false)
				client.put(t, http.StatusOK, "settings", "reserve-b", 0, base64.StdEncoding.EncodeToString([]byte(strings.Repeat("y", (4<<20)-14))), false)
				start := make(chan struct{})
				results := make(chan *httptest.ResponseRecorder, 2)
				var workers sync.WaitGroup
				for _, id := range []string{"a", "b"} {
					workers.Go(func() {
						<-start
						results <- client.request(http.MethodPut, "/items/memory/"+id, `{"base_rev":0,"blob":"MTIzNDU="}`)
					})
				}
				close(start)
				workers.Wait()
				close(results)
				statuses := map[int]int{}
				for result := range results {
					statuses[result.Code]++
					if result.Code != 200 && result.Code != 403 {
						t.Errorf("unexpected response: %.256s", result.Body.String())
					}
				}
				assert.Equal(t, map[int]int{200: 1, 403: 1}, statuses)
				page := appSyncResponseData[model.AppSyncPage](t, client.call(t, http.StatusOK, http.MethodGet, "/items?kind=memory", nil))
				require.Len(t, page.Items, 1)
				state := appSyncResponseData[model.AppSyncState](t, client.call(t, http.StatusOK, http.MethodGet, "/state", nil))
				assert.Equal(t, int64(8<<20), state.UsedBytes)
				item := client.put(t, http.StatusOK, "memory", page.Items[0].ItemID, page.Items[0].Rev, "MQ==", false)
				state = appSyncResponseData[model.AppSyncState](t, client.call(t, http.StatusOK, http.MethodGet, "/state", nil))
				assert.Equal(t, int64((8<<20)-4), state.UsedBytes)
				client.put(t, http.StatusOK, "memory", item.ItemID, item.Rev, "", true)
				state = appSyncResponseData[model.AppSyncState](t, client.call(t, http.StatusOK, http.MethodGet, "/state", nil))
				assert.Equal(t, int64((8<<20)-5), state.UsedBytes)
			})
			t.Run("legacy_over_quota_preserves_data_and_allows_reduction", func(t *testing.T) {
				client := f.client(t, 7)
				client.enable(t)
				blob := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 3<<20)))
				for i, id := range []string{"a", "b", "c"} {
					digest := sha256.Sum256([]byte("memory\x00" + id))
					item := model.AppSyncItem{UserID: client.user.Id, SubsiteID: 7, ItemKey: fmt.Sprintf("%x", digest), Kind: "memory", ItemID: id, Rev: int64(i + 2), Size: 3 << 20, Blob: model.LongText(blob)}
					require.NoError(t, f.db.Create(&item).Error)
				}
				legacyUsed := int64((9 << 20) + 9)
				require.NoError(t, f.db.Model(&model.AppSyncState{}).Where("user_id = ? AND subsite_id = ?", client.user.Id, 7).
					Updates(map[string]any{"quota_bytes": int64(100 << 20), "used_bytes": legacyUsed, "revision": int64(4)}).Error)
				for range 2 {
					require.NoError(t, f.db.AutoMigrate(model.AppSyncMigrationModels()...))
					require.NoError(t, model.MigrateAppSyncQuota(f.db))
				}
				var migrated model.AppSyncState
				require.NoError(t, f.db.Where("user_id = ? AND subsite_id = ?", client.user.Id, 7).First(&migrated).Error)
				assert.Equal(t, int64(8<<20), migrated.QuotaBytes)
				assert.Equal(t, legacyUsed, migrated.UsedBytes)
				assert.Equal(t, int64(4), migrated.Revision)
				var count int64
				require.NoError(t, f.db.Model(&model.AppSyncItem{}).Where("user_id = ? AND subsite_id = ?", client.user.Id, 7).Count(&count).Error)
				assert.Equal(t, int64(3), count, "migration must not delete over-quota content")
				// An older node can still create a legacy allowance during rollout.
				require.NoError(t, f.db.Model(&model.AppSyncState{}).Where("user_id = ? AND subsite_id = ?", client.user.Id, 7).Update("quota_bytes", int64(100<<20)).Error)
				state := appSyncResponseData[model.AppSyncState](t, client.call(t, http.StatusOK, http.MethodGet, "/state", nil))
				assert.Equal(t, int64(8<<20), state.QuotaBytes)
				assert.Equal(t, legacyUsed, state.UsedBytes)
				assert.Equal(t, "a2V5LWNoZWNr", string(state.KeyCheck))
				var stored model.AppSyncState
				require.NoError(t, f.db.Where("user_id = ? AND subsite_id = ?", client.user.Id, 7).First(&stored).Error)
				assert.Equal(t, int64(8<<20), stored.QuotaBytes)
				assert.Equal(t, int64(4), stored.Revision, "quota normalization must not alter sync revision")
				client.enable(t)
				client.put(t, http.StatusForbidden, "memory", "new", 0, "YQ==", false)
				client.put(t, http.StatusForbidden, "memory", "a", 2, base64.StdEncoding.EncodeToString([]byte(strings.Repeat("y", (3<<20)+1))), false)
				equal := client.put(t, http.StatusOK, "memory", "a", 2, base64.StdEncoding.EncodeToString([]byte(strings.Repeat("y", 3<<20))), false)
				smaller := client.put(t, http.StatusOK, "memory", "a", equal.Rev, base64.StdEncoding.EncodeToString([]byte(strings.Repeat("z", (3<<20)-1))), false)
				assert.Equal(t, int64((3<<20)-1), smaller.Size)
				state = appSyncResponseData[model.AppSyncState](t, client.call(t, http.StatusOK, http.MethodGet, "/state", nil))
				assert.Equal(t, legacyUsed-1, state.UsedBytes, "a reduction is allowed even when the account remains over quota")
				client.put(t, http.StatusOK, "memory", "b", 3, "", true)
				state = appSyncResponseData[model.AppSyncState](t, client.call(t, http.StatusOK, http.MethodGet, "/state", nil))
				assert.Equal(t, legacyUsed-1-(3<<20), state.UsedBytes)
				var unchanged model.AppSyncItem
				require.NoError(t, f.db.Where("user_id = ? AND subsite_id = ? AND item_id = ?", client.user.Id, 7, "c").First(&unchanged).Error)
				assert.True(t, blob == string(unchanged.Blob), "unrelated legacy ciphertext is preserved")
			})
			t.Run("clear_and_invalid_request_atomicity", func(t *testing.T) {
				client := f.client(t, 0)
				client.enable(t)
				client.put(t, http.StatusOK, "settings", "saved", 0, "ZGF0YQ==", false)
				page := appSyncResponseData[model.AppSyncPage](t, client.call(t, http.StatusOK, http.MethodGet, "/items", nil))
				for _, test := range []struct {
					method, path, body string
					status             int
				}{
					{http.MethodPut, "/items/settings/bad", `{"base_rev":0,"blob":"%%%="}`, 400},
					{http.MethodPut, "/items/settings/bad", `{"base_rev":0,"blob":"YR=="}`, 400},
					{http.MethodPut, "/items/settings/bad", `{"base_rev":0,"blob":"YQ==
"}`, 400},
					{http.MethodPut, "/items/settings/bad", `{"blob":"YQ=="}`, 400},
					{http.MethodPut, "/items/unknown/bad", `{"base_rev":0,"blob":"YQ=="}`, 400},
					{http.MethodPut, "/items/settings/bad", `{"base_rev":-1,"blob":"YQ=="}`, 400},
					{http.MethodPut, "/items/settings/bad", `{"base_rev":0,"blob":"YQ==","deleted":true}`, 400},
					{http.MethodPut, "/items/settings/bad", `{"base_rev":0,"blob":"YQ=="} {}`, 400},
					{http.MethodGet, "/items?limit=0", "", 400},
					{http.MethodGet, "/items?limit=201", "", 400},
					{http.MethodGet, "/items?limit=no", "", 400},
					{http.MethodGet, "/items?kind=unknown", "", 400},
					{http.MethodGet, "/items?since=!!!", "", 400},
				} {
					result := client.request(test.method, test.path, test.body)
					assert.Equal(t, test.status, result.Code, "path=%s response=%.256s", test.path, result.Body.String())
				}
				after := appSyncResponseData[model.AppSyncPage](t, client.call(t, http.StatusOK, http.MethodGet, "/items", nil))
				assert.Equal(t, page, after, "invalid requests must not mutate revisions or items")
				cleared := appSyncResponseData[model.AppSyncState](t, client.call(t, http.StatusOK, http.MethodDelete, "", nil))
				assert.False(t, cleared.Enabled)
				assert.Empty(t, cleared.KeyCheck)
				assert.Zero(t, cleared.UsedBytes)
				var count int64
				require.NoError(t, f.db.Model(&model.AppSyncItem{}).Where("user_id = ?", client.user.Id).Count(&count).Error)
				assert.Zero(t, count)
				expired := client.call(t, http.StatusConflict, http.MethodGet, "/items?since="+page.Cursor, nil)
				assert.Equal(t, "sync_cursor_expired", expired.Code)
				assert.Equal(t, map[string]bool{"reset_required": true}, appSyncResponseData[map[string]bool](t, expired))
				empty := appSyncResponseData[model.AppSyncPage](t, client.call(t, http.StatusOK, http.MethodGet, "/items", nil))
				assert.Empty(t, empty.Items)
				assert.NotEmpty(t, empty.Cursor)
				client.call(t, http.StatusOK, http.MethodPut, "/key-check", map[string]any{"key_check": "bmV3LWtleQ=="})
				recreated := client.put(t, http.StatusOK, "settings", "saved", 0, "bmV3", false)
				assert.Greater(t, recreated.Rev, page.Items[0].Rev)
			})
		})
	}
}
