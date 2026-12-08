package middleware

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestRequestCapturePreservesHTTPAndStreamingBytes(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "json", true: "sse"}[stream], func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			defer sqlDB.Close()
			require.NoError(t, db.AutoMigrate(model.RequestCaptureMigrationModels()...))
			dir := t.TempDir()
			store := &model.RequestCaptureStore{DB: db}
			m, err := requestcapture.New(store, dir, requestcapture.Config{Enabled: true, QuotaMiB: 10, RetentionDays: 1})
			require.NoError(t, err)
			t.Cleanup(m.Close)
			task, err := m.Create(context.Background(), requestcapture.CreateTask{TargetType: "user", TargetID: 1, DurationMinutes: 1}, "fixture")
			require.NoError(t, err)
			input := `{"model":"fixture","messages":[{"content":"hello"}],"api_key":"fixture-secret"}`
			output := `{"error":{"message":"fixture failure","api_key":"fixture-output-secret"}}`
			contentType := "application/json"
			if stream {
				contentType = "text/event-stream"
				output = "data: {\"type\":\"error\",\"error\":{\"message\":\"fixture failure\",\"api_key\":\"fixture-output-secret\"}}\n\n"
			}
			router := gin.New()
			router.Use(func(c *gin.Context) { c.Set("id", 1); c.Set(common.RequestIdKey, "fixture-request"); c.Next() }, RequestCapture(m))
			router.POST("/fixture", func(c *gin.Context) {
				raw, err := io.ReadAll(c.Request.Body)
				require.NoError(t, err)
				require.Equal(t, input, string(raw))
				c.Header("Content-Type", contentType)
				c.Status(502)
				_, _ = c.Writer.Write([]byte(output))
				if stream {
					c.Writer.Flush()
				}
			})
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/fixture", strings.NewReader(input))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer fixture-credential")
			router.ServeHTTP(w, req)
			require.Equal(t, 502, w.Code)
			require.Equal(t, output, w.Body.String())
			require.Eventually(t, func() bool {
				rows, err := store.Records(context.Background(), task.ID, "fixture-request", true, 25, 0)
				return err == nil && len(rows) == 1
			}, 3*time.Second, 10*time.Millisecond)
			records, err := store.Records(context.Background(), task.ID, "fixture-request", true, 25, 0)
			require.NoError(t, err)
			require.Len(t, records, 1)
			record, err := store.Record(context.Background(), task.ID, records[0].ID)
			require.NoError(t, err)
			require.NotEmpty(t, record.Parts)
			var collected strings.Builder
			for _, part := range record.Parts {
				if part.Bytes > 0 {
					raw, err := os.ReadFile(filepath.Join(dir, task.ID, record.ID, part.Name))
					require.NoError(t, err)
					collected.Write(raw)
				}
			}
			require.Contains(t, collected.String(), "fixture failure")
			require.NotContains(t, collected.String(), "fixture-secret")
			require.NotContains(t, collected.String(), "fixture-output-secret")
			require.NotContains(t, collected.String(), "fixture-credential")
		})
	}
}
