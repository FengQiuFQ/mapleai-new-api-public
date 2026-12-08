package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSmallRequestRequiresMainBrowserRoot(t *testing.T) {
	for _, handler := range []struct {
		name string
		call gin.HandlerFunc
	}{
		{"prepare", PrepareSmallRequestAction}, {"config", GetSmallRequestConfig}, {"configure", SetSmallRequestConfig}, {"stats", GetSmallRequestStats}, {"list", ListSmallRequests}, {"detail", GetSmallRequestDetail}, {"clear", ClearSmallRequests},
	} {
		for _, mode := range []string{"pat", "no-session", "subsite", "admin"} {
			t.Run(handler.name+"/"+mode, func(t *testing.T) {
				writer := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(writer)
				c.Request = httptest.NewRequest(http.MethodPost, "/api/ops-center/small/prepare?action=configure", strings.NewReader(`{"enabled":true}`))
				c.Set("id", 1)
				c.Set("role", common.RoleRootUser)
				c.Set("session_id", "fixture-session")
				c.Set("auth_version", int64(1))
				c.Set("session_version", int64(1))
				switch mode {
				case "pat":
					c.Set("use_access_token", true)
				case "no-session":
					c.Set("session_id", "")
				case "subsite":
					c.Set("user_subsite_id", 7)
				case "admin":
					c.Set("role", common.RoleAdminUser)
				}
				handler.call(c)
				require.Equal(t, http.StatusForbidden, writer.Code)
				require.Equal(t, "no-store", writer.Header().Get("Cache-Control"))
			})
		}
	}
}
func TestSmallRequestPrepareReturnsDigestNotPayload(t *testing.T) {
	writer := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(writer)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/ops-center/small/prepare?action=configure", strings.NewReader(`{"enabled":true,"private_prompt":"fixture-private-content"}`))
	c.Set("id", 1)
	c.Set("role", common.RoleRootUser)
	c.Set("session_id", "fixture-session")
	c.Set("auth_version", int64(1))
	c.Set("session_version", int64(1))
	PrepareSmallRequestAction(c)
	require.Equal(t, http.StatusOK, writer.Code)
	require.Contains(t, writer.Body.String(), `"scope":"ops.small"`)
	require.Contains(t, writer.Body.String(), `"digest":`)
	require.NotContains(t, writer.Body.String(), "fixture-private-content")
	require.Equal(t, "no-store", writer.Header().Get("Cache-Control"))
}
