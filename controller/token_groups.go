package controller

import (
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func validateSubsiteTokenGroups(c *gin.Context, token *model.Token) bool {
	if service.SubsiteTenantID(c.Request.Context()) == 0 {
		return true
	}
	groups := []string{token.Group}
	if token.Group == "auto" {
		var err error
		groups, err = token.GetAutoGroups()
		if err != nil {
			writeSecurityOperationError(c, err)
			return false
		}
		if len(groups) == 0 {
			userGroup, err := getTokenRequestUserGroup(c)
			if err != nil {
				writeSecurityOperationError(c, err)
				return false
			}
			groups = service.GetRequestAutoGroups(c, userGroup)
		}
	}
	for _, group := range groups {
		if group == "" {
			var err error
			group, err = getTokenRequestUserGroup(c)
			if err != nil {
				writeSecurityOperationError(c, err)
				return false
			}
		}
		if _, err := service.AuthorizeSubsiteGroup(c.Request.Context(), c.GetInt("id"), group); err != nil {
			writeSecurityOperationError(c, err)
			return false
		}
	}
	return true
}
