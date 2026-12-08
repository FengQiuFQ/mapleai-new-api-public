package service

import (
	"context"

	"github.com/QuantumNous/new-api/model"
)

func ResolveSubsiteBilling(ctx context.Context, userID int, group string, team bool) (*model.SubsiteBillingSnapshot, error) {
	tenant, ok := SubsiteTenantFromContext(ctx)
	if !ok {
		return nil, nil
	}
	return model.ResolveSubsiteBillingSnapshot(ctx, tenant.ID, userID, group, team)
}
