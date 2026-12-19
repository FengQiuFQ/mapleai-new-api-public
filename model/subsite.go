package model

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	SubsitePending   = "pending"
	SubsiteActive    = "active"
	SubsiteSuspended = "suspended"
	SubsiteClosed    = "closed"
)

var (
	ErrSubsiteForbidden        = errors.New("Subsite access denied")
	ErrSubsiteInactive         = errors.New("Subsite is not active")
	ErrSubsiteConflict         = common.NewMessage("Subsite changed. Reload before saving.")
	ErrSubsiteInvalid          = errors.New("Invalid subsite settings")
	ErrSubsiteDomainUnverified = errors.New("Subsite domain is not verified")
)

// Subsite owners remain ordinary main-site users. Tenant users have one
// immutable User.SubsiteID; ownership does not confer platform admin privileges.
// PublicJSON contains configuration only; SecretBox is tenant-bound AEAD
// ciphertext. Neither raw storage field is ever returned by an API handler.
type SubsiteSecurityConfig struct {
	SubsiteID  int       `json:"-" gorm:"primaryKey"`
	Revision   int64     `json:"-" gorm:"not null"`
	PublicJSON string    `json:"-" gorm:"type:text"`
	SecretBox  string    `json:"-" gorm:"type:text"`
	UpdatedAt  time.Time `json:"-"`
}

type Subsite struct {
	ID                        int                      `json:"id"`
	OwnerUserID               int                      `json:"owner_user_id" gorm:"uniqueIndex;not null"`
	Status                    string                   `json:"status" gorm:"type:varchar(20);index;not null"`
	Revision                  int64                    `json:"revision" gorm:"not null"`
	SiteName                  string                   `json:"site_name" gorm:"type:varchar(120);not null"`
	SiteSubtitle              string                   `json:"site_subtitle" gorm:"type:varchar(200)"`
	LogoURL                   string                   `json:"logo_url" gorm:"type:varchar(1024)"`
	ContactURL                string                   `json:"contact_url" gorm:"type:varchar(1024)"`
	FooterText                string                   `json:"footer_text" gorm:"type:varchar(500)"`
	ModelPlazaDescription     string                   `json:"model_plaza_description" gorm:"type:text"`
	ShowMainAnnouncements     bool                     `json:"show_main_announcements"`
	ShowSelfOperatedMonitor   bool                     `json:"show_self_operated_monitor"`
	UsageRankingPublicEnabled bool                     `json:"usage_ranking_public_enabled"`
	AutoApproveDomains        bool                     `json:"auto_approve_domains"`
	RebateMode                string                   `json:"rebate_mode" gorm:"type:varchar(20)"`
	MaxMarkupRatio            float64                  `json:"max_markup_ratio"`
	CommissionFreezeDays      int                      `json:"commission_freeze_days"`
	DailyTransferLimit        int                      `json:"daily_transfer_limit"`
	GroupAutoSync             bool                     `json:"group_auto_sync"`
	GroupAutoSyncRule         SubsiteGroupAutoSyncRule `json:"group_auto_sync_rule" gorm:"serializer:json;type:text"`
	AdminNote                 string                   `json:"admin_note,omitempty" gorm:"type:text"`
	ApprovedAt                *time.Time               `json:"approved_at,omitempty"`
	ApprovedBy                int                      `json:"approved_by,omitempty"`
	SuspendedAt               *time.Time               `json:"suspended_at,omitempty"`
	ClosedAt                  *time.Time               `json:"closed_at,omitempty"`
	CreatedAt                 time.Time                `json:"created_at"`
	UpdatedAt                 time.Time                `json:"updated_at"`
	Fulfillment               *SubsiteFulfillment      `json:"fulfillment" gorm:"-"`
}

type SubsiteApplication struct {
	ID                int                 `json:"id"`
	UserID            int                 `json:"user_id" gorm:"uniqueIndex;not null"`
	SiteName          string              `json:"site_name" gorm:"type:varchar(120)"`
	Reason            string              `json:"reason" gorm:"type:text"`
	Status            string              `json:"status" gorm:"type:varchar(20);index"`
	ReviewNote        string              `json:"review_note" gorm:"type:text"`
	ReviewedBy        int                 `json:"reviewed_by"`
	ReviewedAt        *time.Time          `json:"reviewed_at,omitempty"`
	QualificationType string              `json:"qualification_type" gorm:"type:varchar(32)"`
	FeeQuota          int                 `json:"fee_quota"`
	FeeRefundedAt     *time.Time          `json:"fee_refunded_at,omitempty"`
	CreatedAt         time.Time           `json:"created_at"`
	UpdatedAt         time.Time           `json:"updated_at"`
	SubsiteID         int                 `json:"subsite_id" gorm:"-"`
	Fulfillment       *SubsiteFulfillment `json:"fulfillment" gorm:"-"`
}

type SubsiteDomain struct {
	ID              int        `json:"id"`
	SubsiteID       int        `json:"subsite_id" gorm:"index;not null"`
	Domain          string     `json:"domain" gorm:"type:varchar(253);uniqueIndex;not null"`
	VerifyToken     string     `json:"verify_token,omitempty" gorm:"type:varchar(64)"`
	DNSVerifiedAt   *time.Time `json:"dns_verified_at,omitempty"`
	CNAMEVerifiedAt *time.Time `json:"cname_verified_at,omitempty"`
	CertStatus      string     `json:"cert_status" gorm:"type:varchar(20)"`
	CertLastError   string     `json:"cert_last_error,omitempty" gorm:"type:varchar(200)"`
	CertCheckedAt   *time.Time `json:"cert_checked_at,omitempty"`
	IsPrimary       bool       `json:"is_primary"`
	Status          string     `json:"status" gorm:"type:varchar(20);index"`
	Managed         bool       `json:"managed"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// Route names are the target gateway's canonical group identity. A public
// display label never becomes a routing or authorization key.
type SubsiteDistribution struct {
	ID                int       `json:"id"`
	Route             string    `json:"route" gorm:"type:varchar(64);uniqueIndex;not null"`
	Enabled           bool      `json:"enabled"`
	MinRateMultiplier float64   `json:"min_rate_multiplier"`
	UpdatedAt         time.Time `json:"updated_at"`
}

type SubsiteGroupConfig struct {
	ID             int       `json:"id"`
	SubsiteID      int       `json:"subsite_id" gorm:"uniqueIndex:ux_subsite_group;not null"`
	Route          string    `json:"route" gorm:"type:varchar(64);uniqueIndex:ux_subsite_group;not null"`
	Enabled        bool      `json:"enabled"`
	DisplayName    string    `json:"display_name" gorm:"type:varchar(80)"`
	Description    string    `json:"description" gorm:"type:varchar(500)"`
	RateMultiplier float64   `json:"rate_multiplier"`
	SortOrder      int       `json:"sort_order"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type SubsiteUserGroupRate struct {
	ID             int       `json:"id"`
	SubsiteID      int       `json:"subsite_id" gorm:"uniqueIndex:ux_subsite_user_rate;not null"`
	UserID         int       `json:"user_id" gorm:"uniqueIndex:ux_subsite_user_rate;not null"`
	Route          string    `json:"route" gorm:"type:varchar(64);uniqueIndex:ux_subsite_user_rate;not null"`
	RateMultiplier float64   `json:"rate_multiplier"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type SubsiteUserPolicy struct {
	UserID          int       `json:"user_id" gorm:"primaryKey;autoIncrement:false"`
	SubsiteID       int       `json:"subsite_id" gorm:"index;not null"`
	RestrictGroups  bool      `json:"restrict_groups"`
	AllowedRoutes   string    `json:"-" gorm:"type:text"`
	BalanceDisabled bool      `json:"balance_disabled"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Audit entries contain only non-secret identifiers and decisions. No edit or
// delete API is exposed; writes participate in the mutation's transaction.
type SubsiteAuditLog struct {
	ID          int       `json:"id"`
	SubsiteID   int       `json:"subsite_id" gorm:"index;not null"`
	ActorUserID int       `json:"actor_user_id"`
	Action      string    `json:"action" gorm:"type:varchar(80);index"`
	TargetType  string    `json:"target_type" gorm:"type:varchar(40)"`
	TargetID    string    `json:"target_id" gorm:"type:varchar(80)"`
	Detail      string    `json:"detail" gorm:"type:varchar(500)"`
	CreatedAt   time.Time `json:"created_at" gorm:"index"`
}

func SubsiteMigrationModels() []any {
	return []any{&Subsite{}, &SubsiteSecurityConfig{}, &SubsiteApplication{}, &SubsiteDomain{}, &SubsiteDistribution{}, &SubsiteGroupConfig{}, &SubsiteUserGroupRate{}, &SubsiteUserPolicy{}, &SubsiteAuditLog{}, &SubsiteFulfillment{}}
}

func GetSubsiteByID(id int) (*Subsite, error) {
	var row Subsite
	err := DB.First(&row, id).Error
	return &row, err
}

func GetSubsiteByOwner(ownerID int) (*Subsite, error) {
	var row Subsite
	err := DB.Where("owner_user_id = ?", ownerID).First(&row).Error
	return &row, err
}

func GetSubsiteByVerifiedDomain(ctx context.Context, domain string) (*Subsite, error) {
	var row Subsite
	err := DB.WithContext(ctx).Model(&Subsite{}).
		Joins("JOIN subsite_domains ON subsite_domains.subsite_id = subsites.id").
		Where("subsite_domains.domain = ? AND subsite_domains.status = ? AND subsite_domains.dns_verified_at IS NOT NULL AND subsite_domains.cname_verified_at IS NOT NULL AND subsite_domains.cert_status = ? AND subsites.status = ?", domain, SubsiteActive, "valid", SubsiteActive).
		Select("subsites.*").First(&row).Error
	return &row, err
}

func requireSubsiteActor(tx *gorm.DB, subsiteID, actorID int, platform, writable bool) (*Subsite, error) {
	var actor User
	if err := tx.Select("id", "role", "status", "subsite_id").First(&actor, actorID).Error; err != nil {
		return nil, ErrSubsiteForbidden
	}
	if actor.Status != common.UserStatusEnabled || actor.SubsiteID != 0 || (platform && actor.Role < common.RoleAdminUser) {
		return nil, ErrSubsiteForbidden
	}
	var row Subsite
	if err := lockForUpdate(tx).First(&row, subsiteID).Error; err != nil {
		return nil, err
	}
	if !platform && row.OwnerUserID != actorID {
		return nil, ErrSubsiteForbidden
	}
	if writable && !platform && row.Status != SubsiteActive {
		return nil, ErrSubsiteInactive
	}
	return &row, nil
}

func RequireSubsiteUser(tx *gorm.DB, subsiteID, userID int) (*User, error) {
	var user User
	if userID <= 0 || subsiteID <= 0 {
		return nil, ErrSubsiteForbidden
	}
	if err := lockForUpdate(tx).Where("id = ? AND subsite_id = ? AND role = ?", userID, subsiteID, common.RoleCommonUser).First(&user).Error; err != nil {
		return nil, ErrSubsiteForbidden
	}
	return &user, nil
}

func recordSubsiteAudit(tx *gorm.DB, siteID, actorID int, action, targetType, targetID, detail string) error {
	if !common.AdminActivityLoggingEnabled && action != "subsite.application.submit" && action != "subsite.redeem.use" {
		return nil
	}
	return tx.Create(&SubsiteAuditLog{SubsiteID: siteID, ActorUserID: actorID, Action: action, TargetType: targetType, TargetID: targetID, Detail: detail}).Error
}
