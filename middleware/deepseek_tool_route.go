package middleware

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Keep the existing configured route and price intact. A canonical channel is
// preferred only when explicitly configured for one of this Key's own groups.
func resolveDeepSeekToolRoutingModel(c *gin.Context, requested string) string {
	if _, ok := constant.CanonicalDeepSeekToolModel(requested); !ok {
		return requested
	}
	group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	groups := []string{group}
	if group == "auto" {
		groups = service.GetRequestAutoGroups(c, common.GetContextKeyString(c, constant.ContextKeyUserGroup))
	}
	for _, candidate := range constant.DeepSeekToolModelAliases(requested) {
		configured, err := model.IsModelConfiguredForGroupsContext(c.Request.Context(), groups, candidate, c.GetInt("user_subsite_id"))
		if err == nil && configured {
			return candidate
		}
	}
	return requested
}
