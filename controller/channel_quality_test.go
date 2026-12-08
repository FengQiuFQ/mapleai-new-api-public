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

func TestChannelQualityRequiresMainBrowserRoot(t *testing.T) {
	for _, handler := range []struct {
		name string
		call gin.HandlerFunc
	}{{"list", ListChannelQualityPlans}, {"save", SaveChannelQualityPlan}, {"run", RunChannelQualityPlanNow}, {"delete", DeleteChannelQualityPlan}, {"results", ListChannelQualityResults}} {
		for _, mode := range []string{"pat", "no-session", "subsite", "admin"} {
			t.Run(handler.name+"/"+mode, func(t *testing.T) {
				writer := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(writer)
				ctx.Request = httptest.NewRequest(http.MethodPost, "/api/ops-center/quality/plans", strings.NewReader(`{}`))
				ctx.Set("id", 1)
				ctx.Set("role", common.RoleRootUser)
				ctx.Set("session_id", "fixture-session")
				ctx.Set("auth_version", int64(1))
				ctx.Set("session_version", int64(1))
				switch mode {
				case "pat":
					ctx.Set("use_access_token", true)
				case "no-session":
					ctx.Set("session_id", "")
				case "subsite":
					ctx.Set("user_subsite_id", 7)
				case "admin":
					ctx.Set("role", common.RoleAdminUser)
				}
				handler.call(ctx)
				require.Equal(t, http.StatusForbidden, writer.Code)
				require.Equal(t, "no-store", writer.Header().Get("Cache-Control"))
			})
		}
	}
}
