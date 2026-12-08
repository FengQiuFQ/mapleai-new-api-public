package service

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func authorizeRequestSubsiteGroup(c *gin.Context, group string) error {
	if c == nil || c.Request == nil {
		return nil
	}
	_, err := AuthorizeSubsiteGroup(c.Request.Context(), common.GetContextKeyInt(c, constant.ContextKeyUserId), group)
	return err
}

func appendSubsiteOwnershipFilter(c *gin.Context) {
	siteID := 0
	if c != nil && c.Request != nil {
		if tenant, ok := SubsiteTenantFromContext(c.Request.Context()); ok {
			siteID = tenant.ID
		}
	}
	constraints := GetChannelConstraints(c)
	for _, filter := range constraints.Filters {
		if filter.Kind == dto.FilterSubsiteOwnership {
			return
		}
	}
	constraints.AddFilter(dto.ChannelFilter{Kind: dto.FilterSubsiteOwnership, SubsiteID: siteID})
}

// AuthorizeSelectedSubsiteChannel also covers a task endpoint's already selected
// candidate, which can enter the HTTP distributor without a new selection.
func AuthorizeSelectedSubsiteChannel(c *gin.Context, channel *model.Channel, group string) *ChannelSelectError {
	if c == nil || c.Request == nil {
		return nil
	}
	tenant, subsite := SubsiteTenantFromContext(c.Request.Context())
	if !subsite && channel.SubsiteID == 0 {
		return nil
	}
	if !subsite || (channel.SubsiteID != 0 && (channel.SubsiteID != tenant.ID || group != fmt.Sprintf("s%d:ch-%d", tenant.ID, channel.Id))) ||
		(channel.SubsiteID == 0 && strings.HasPrefix(group, fmt.Sprintf("s%d:ch-", tenant.ID))) || authorizeRequestSubsiteGroup(c, group) != nil {
		return &ChannelSelectError{StatusCode: http.StatusForbidden, Message: "group_access_denied"}
	}
	return nil
}
