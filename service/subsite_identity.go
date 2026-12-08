package service

import "context"

// SubsiteTenantID returns the tenant selected by trusted ingress. A request
// without that server-owned context belongs to the main site.
func SubsiteTenantID(ctx context.Context) int {
	tenant, ok := SubsiteTenantFromContext(ctx)
	if !ok {
		return 0
	}
	return tenant.ID
}

func ValidateSubsiteIdentity(ctx context.Context, subsiteID int) error {
	if subsiteID < 0 || subsiteID != SubsiteTenantID(ctx) {
		return ErrAuthTokenInvalid
	}
	return nil
}
