package controller

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBackupRootBrowserBoundary(t *testing.T) {
	t.Setenv("BACKUP_ENABLED", "false")
	for _, mode := range []string{"root", "pat", "machine-session", "no-session", "subsite", "tenant", "admin"} {
		t.Run(mode, func(t *testing.T) {
			writer := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(writer)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/admin/backups/config", nil)
			c.Set("id", 1)
			c.Set("role", common.RoleRootUser)
			c.Set("session_id", "fixture-session")
			c.Set("auth_version", int64(1))
			c.Set("session_version", int64(1))
			switch mode {
			case "pat":
				c.Set("use_access_token", true)
			case "machine-session":
				c.Set("session_id", model.AccessTokenSessionID(1))
			case "no-session":
				c.Set("session_id", "")
			case "subsite":
				c.Set("user_subsite_id", 1)
			case "tenant":
				c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: 7}))
			case "admin":
				c.Set("role", common.RoleAdminUser)
			}
			GetBackupConfiguration(c)
			if mode == "root" {
				require.Equal(t, http.StatusOK, writer.Code)
				require.Contains(t, writer.Body.String(), `"enabled":false`)
			} else {
				require.Equal(t, http.StatusForbidden, writer.Code)
			}
			require.Equal(t, "no-store", writer.Header().Get("Cache-Control"))
		})
	}
}

func TestBackupRawBodyKeepsExactBytesAndBoundsInput(t *testing.T) {
	for _, input := range []string{" {\n\"bucket\":\"private\",\"secret_access_key\":\"fixture-secret\"}\n", "[]", "null", "{} {}", strings.Repeat(" ", 64<<10) + "{}"} {
		writer := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(writer)
		c.Request = httptest.NewRequest(http.MethodPost, "/fixture", strings.NewReader(input))
		body, ok := backupRaw(c)
		if strings.Contains(input, "fixture-secret") {
			require.True(t, ok)
			require.True(t, bytes.Equal([]byte(input), body))
		} else {
			require.False(t, ok)
			require.Equal(t, http.StatusBadRequest, writer.Code)
		}
		require.NotContains(t, writer.Body.String(), "fixture-secret")
	}
}

func TestBackupErrorsNeverReturnProviderSecrets(t *testing.T) {
	writer := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(writer)
	backupError(c, errors.New("provider token fixture-private-secret and /private/server/path"))
	require.Equal(t, http.StatusInternalServerError, writer.Code)
	require.JSONEq(t, `{"message":"Backup operation failed","success":false}`, writer.Body.String())
	writer = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(writer)
	backupError(c, invalidBackupRequest())
	require.Equal(t, http.StatusBadRequest, writer.Code)
}

func TestBackupDecodeRejectsUnknownFieldsAndWrongTypes(t *testing.T) {
	for _, input := range []string{`{"bucket":"private"}`, `{"bucket":"private","unknown":true}`, `{"bucket":true}`, `{"bucket":"private"} {}`} {
		var target struct {
			Bucket string `json:"bucket"`
		}
		err := backupDecode([]byte(input), &target)
		if input == `{"bucket":"private"}` {
			require.NoError(t, err)
			require.Equal(t, "private", target.Bucket)
		} else {
			require.Error(t, err)
		}
	}
}
