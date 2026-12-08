package service

import (
	"context"
	"slices"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
)

func IsRequestSelectableGroup(c *gin.Context, userGroup, route string) bool {
	if _, tenant := SubsiteTenantFromContext(c.Request.Context()); !tenant {
		return IsUserSelectableGroup(userGroup, route)
	}
	_, err := AuthorizeSubsiteGroup(c.Request.Context(), c.GetInt("id"), route)
	return err == nil
}

func FilterRequestTokenAutoGroups(c *gin.Context, userGroup string, routes []string) []string {
	if _, tenant := SubsiteTenantFromContext(c.Request.Context()); !tenant {
		return FilterUserTokenAutoGroups(userGroup, routes)
	}
	filtered := make([]string, 0, len(routes))
	for _, route := range routes {
		if !slices.Contains(filtered, route) && IsRequestSelectableGroup(c, userGroup, route) {
			filtered = append(filtered, route)
		}
	}
	return filtered[:min(len(filtered), setting.GetMaxTokenAutoGroups())]
}

func GetSubsiteRequestGroups(ctx context.Context, userID int) ([]model.SubsiteGroupConfig, error) {
	tenant, ok := SubsiteTenantFromContext(ctx)
	if !ok {
		return nil, model.ErrSubsiteForbidden
	}
	rows, err := model.ListSubsiteGroups(ctx, tenant.ID)
	if err != nil {
		return nil, err
	}
	allowed := make([]model.SubsiteGroupConfig, 0, len(rows))
	for _, row := range rows {
		rate, err := AuthorizeSubsiteGroup(ctx, userID, row.Route)
		if err != nil {
			continue
		}
		row.RateMultiplier = rate
		allowed = append(allowed, row)
	}
	return allowed, nil
}
