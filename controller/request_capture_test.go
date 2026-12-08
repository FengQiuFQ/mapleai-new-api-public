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

func TestRequestCapturePrepareDigestOnlyAndSessionBoundary(t *testing.T) {
	for _, mode := range []string{"root", "pat", "no-session", "subsite", "admin"} {
		t.Run(mode, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/ops-center/capture/prepare?action=configure", strings.NewReader(`{"enabled":true,"private_prompt":"fixture-private-content"}`))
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
				c.Set("user_subsite_id", 1)
			case "admin":
				c.Set("role", common.RoleAdminUser)
			}
			PrepareRequestCapture(c)
			if mode == "root" {
				require.Equal(t, http.StatusOK, w.Code)
				require.Contains(t, w.Body.String(), `"scope":"ops.capture"`)
				require.Contains(t, w.Body.String(), `"digest":`)
				require.NotContains(t, w.Body.String(), "fixture-private-content")
			} else {
				require.Equal(t, http.StatusForbidden, w.Code)
			}
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		})
	}
}
