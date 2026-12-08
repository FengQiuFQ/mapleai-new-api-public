package types

// SubsiteBillingSnapshot is a server-owned immutable price receipt, persisted
// with deferred tasks and durable funding reservations.
type SubsiteBillingSnapshot struct {
	SiteID               int     `json:"site_id"`
	UserID               int     `json:"user_id"`
	OwnerUserID          int     `json:"owner_user_id"`
	Group                string  `json:"group"`
	EffectiveRate        float64 `json:"effective_rate"`
	Floor                float64 `json:"floor"`
	SourceRoute          string  `json:"source_route"`
	FundingSource        string  `json:"funding_source"`
	CommissionFreezeDays int     `json:"commission_freeze_days"`
	Revision             int64   `json:"revision"`
}
