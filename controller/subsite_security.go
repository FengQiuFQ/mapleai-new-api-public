package controller

import (
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func GetSubsiteSecurity(c *gin.Context) {
	data, err := service.GetSubsiteSecurity(c.Request.Context(), managedSubsite(c).ID)
	subsiteResult(c, data, err)
}

func UpdateSubsiteSecurity(c *gin.Context) {
	site := managedSubsite(c)
	var input service.SubsiteSecurityUpdate
	if !subsiteBind(c, &input) || !requireSubsiteProof(c, site.ID, "security_update", 0, input.Revision, input) {
		return
	}
	data, err := service.UpdateSubsiteSecurity(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), input)
	subsiteResult(c, data, err)
}

func GetAdminSubsiteSecurity(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	data, err := service.GetSubsiteSecurity(c.Request.Context(), id)
	subsiteResult(c, data, err)
}

func AdminSubsiteSecurity(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	var input struct {
		Revision int64  `json:"revision"`
		Scope    string `json:"scope"`
		Action   string `json:"action"`
		Reason   string `json:"reason"`
	}
	if !subsiteBind(c, &input) || !requireSubsiteProof(c, id, "security_update", 0, input.Revision, input) {
		return
	}
	data, err := service.AdminSubsiteSecurity(c.Request.Context(), id, c.GetInt("subsite_actor_id"), input.Revision, input.Scope, input.Action, input.Reason)
	subsiteResult(c, data, err)
}
