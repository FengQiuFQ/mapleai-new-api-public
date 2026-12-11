package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestReadinessDependencyFailuresAreBoundedAndPrivate(t *testing.T) {
	oldMain, oldLogs := model.DB, model.LOG_DB
	t.Cleanup(func() { model.DB, model.LOG_DB = oldMain, oldLogs; readinessCache.Store(nil) })
	pool := func(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
		db, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		orm, err := gorm.Open(postgres.New(postgres.Config{Conn: db}), &gorm.Config{DisableAutomaticPing: true})
		require.NoError(t, err)
		return orm, mock
	}
	request := func() *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(response)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/readyz", nil)
		GetReadiness(ctx)
		return response
	}

	t.Run("uninitialized database is unavailable", func(t *testing.T) {
		model.DB, model.LOG_DB = nil, nil
		readinessCache.Store(nil)
		response := request()
		assert.Equal(t, http.StatusServiceUnavailable, response.Code)
		assert.JSONEq(t, `{"success":false}`, response.Body.String())
		assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	})
	t.Run("main failure is private", func(t *testing.T) {
		main, mock := pool(t)
		model.DB, model.LOG_DB = main, main
		readinessCache.Store(nil)
		mock.ExpectPing().WillReturnError(errors.New("postgresql://private:password@database/internal"))
		response := request()
		assert.Equal(t, http.StatusServiceUnavailable, response.Code)
		assert.JSONEq(t, `{"success":false}`, response.Body.String())
		require.NoError(t, mock.ExpectationsWereMet())
	})
	t.Run("separate log failure is unavailable", func(t *testing.T) {
		main, mainMock := pool(t)
		logs, logMock := pool(t)
		model.DB, model.LOG_DB = main, logs
		readinessCache.Store(nil)
		mainMock.ExpectPing()
		logMock.ExpectPing().WillReturnError(errors.New("log database disconnected"))
		response := request()
		assert.Equal(t, http.StatusServiceUnavailable, response.Code)
		assert.JSONEq(t, `{"success":false}`, response.Body.String())
		require.NoError(t, mainMock.ExpectationsWereMet())
		require.NoError(t, logMock.ExpectationsWereMet())
	})
	t.Run("concurrent probes share checks and duplicate pools are not repinged", func(t *testing.T) {
		main, mock := pool(t)
		model.DB, model.LOG_DB = main, main
		readinessCache.Store(nil)
		mock.ExpectPing().WillDelayFor(20 * time.Millisecond)
		var workers sync.WaitGroup
		for range 12 {
			workers.Go(func() {
				response := request()
				assert.Equal(t, http.StatusOK, response.Code)
				assert.JSONEq(t, `{"success":true}`, response.Body.String())
			})
		}
		workers.Wait()
		require.NoError(t, mock.ExpectationsWereMet())
	})
	t.Run("driver exceeding total deadline is unavailable", func(t *testing.T) {
		main, mock := pool(t)
		model.DB, model.LOG_DB = main, main
		readinessCache.Store(nil)
		mock.ExpectPing().WillDelayFor(2 * time.Second)
		response := request()
		assert.Equal(t, http.StatusServiceUnavailable, response.Code)
		assert.JSONEq(t, `{"success":false}`, response.Body.String())
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestReadinessWithRealDatabasePools(t *testing.T) {
	oldMain, oldLogs := model.DB, model.LOG_DB
	t.Cleanup(func() { model.DB, model.LOG_DB = oldMain, oldLogs; readinessCache.Store(nil) })
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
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
			default:
				driver = sqlite.Open(filepath.Join(t.TempDir(), "readiness.sqlite"))
			}
			database, err := gorm.Open(driver, &gorm.Config{DisableAutomaticPing: true})
			require.NoError(t, err)
			pool, err := database.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = pool.Close() })
			model.DB, model.LOG_DB = database, database
			for _, closed := range []bool{false, true} {
				if closed {
					require.NoError(t, pool.Close())
				}
				readinessCache.Store(nil)
				response := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(response)
				ctx.Request = httptest.NewRequest(http.MethodGet, "/api/readyz", nil)
				GetReadiness(ctx)
				if closed {
					assert.Equal(t, http.StatusServiceUnavailable, response.Code)
					assert.JSONEq(t, `{"success":false}`, response.Body.String())
				} else {
					assert.Equal(t, http.StatusOK, response.Code)
					assert.JSONEq(t, `{"success":true}`, response.Body.String())
				}
			}
		})
	}
}
