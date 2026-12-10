package model

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func CreateSubsite(ctx context.Context, actorID, ownerID int, name string) (*Subsite, error) {
	initial, err := newSubsiteForOwner(ownerID, name, actorID)
	if err != nil {
		return nil, err
	}
	var site Subsite
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var actor, owner User
		if err := lockForUpdate(tx).Where("id = ? AND subsite_id = 0 AND role >= ? AND status = ?", actorID, common.RoleAdminUser, common.UserStatusEnabled).First(&actor).Error; err != nil {
			return ErrSubsiteForbidden
		}
		if err := lockForUpdate(tx).Where("id = ? AND subsite_id = 0 AND role = ? AND status = ?", ownerID, common.RoleCommonUser, common.UserStatusEnabled).First(&owner).Error; err != nil {
			return ErrSubsiteForbidden
		}
		site = *initial
		if err := tx.Create(&site).Error; err != nil {
			return err
		}
		policy, _, err := subsiteApplicationPolicyTx(tx, false)
		if err != nil {
			return err
		}
		if err := prepareSubsiteFulfillmentTx(tx, &site, policy); err != nil {
			return err
		}
		return recordSubsiteAudit(tx, site.ID, actorID, "subsite.create", "subsite", fmt.Sprint(site.ID), "Subsite created")
	})
	return &site, err
}

func ReviewSubsiteApplication(ctx context.Context, actorID, applicationID int, approve bool, note string) (*Subsite, error) {
	var result Subsite
	var refunded, ownerID int
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var actor User
		if err := tx.Where("id = ? AND subsite_id = 0 AND role >= ? AND status = ?", actorID, common.RoleAdminUser, common.UserStatusEnabled).First(&actor).Error; err != nil {
			return ErrSubsiteForbidden
		}
		var app SubsiteApplication
		if err := lockForUpdate(tx).First(&app, applicationID).Error; err != nil {
			return err
		}
		if app.Status != SubsitePending {
			return ErrSubsiteConflict
		}
		status := "rejected"
		now := time.Now().UTC()
		if approve {
			var owner User
			if err := lockForUpdate(tx).Where("id = ? AND subsite_id = 0 AND role = ? AND status = ?", app.UserID, common.RoleCommonUser, common.UserStatusEnabled).First(&owner).Error; err != nil {
				return ErrSubsiteForbidden
			}
			status = "approved"
			initial, err := newSubsiteForOwner(app.UserID, app.SiteName, actorID)
			if err != nil {
				return err
			}
			result = *initial
			if err := tx.Create(&result).Error; err != nil {
				return err
			}
			policy, _, err := subsiteApplicationPolicyTx(tx, false)
			if err != nil {
				return err
			}
			if err := prepareSubsiteFulfillmentTx(tx, &result, policy); err != nil {
				return err
			}
			if err := recordSubsiteAudit(tx, result.ID, actorID, "subsite.application.approve", "application", fmt.Sprint(app.ID), "Application approved"); err != nil {
				return err
			}
		} else {
			var err error
			refunded, err = refundSubsiteApplicationFeeTx(tx, &app, 0, actorID)
			if err != nil {
				return err
			}
			ownerID = app.UserID
		}
		return tx.Model(&app).Updates(map[string]any{"status": status, "review_note": note, "reviewed_by": actorID, "reviewed_at": now}).Error
	})
	if err == nil && refunded > 0 {
		SyncCommittedUserWalletDelta(ownerID, refunded, "subsite_opening_fee_rejected")
	}
	return &result, err
}

func UpdateSubsiteBrand(ctx context.Context, siteID, actorID int, revision int64, input Subsite) (*Subsite, error) {
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, err := requireSubsiteActor(tx, siteID, actorID, false, true)
		if err != nil {
			return err
		}
		if row.Revision != revision {
			return ErrSubsiteConflict
		}
		updates := map[string]any{"site_name": input.SiteName, "site_subtitle": input.SiteSubtitle, "logo_url": input.LogoURL, "contact_url": input.ContactURL,
			"footer_text": input.FooterText, "model_plaza_description": input.ModelPlazaDescription, "show_main_announcements": input.ShowMainAnnouncements,
			"show_self_operated_monitor": input.ShowSelfOperatedMonitor, "usage_ranking_public_enabled": input.UsageRankingPublicEnabled, "revision": revision + 1}
		if err := tx.Model(row).Updates(updates).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.brand.update", "subsite", fmt.Sprint(siteID), "Public branding updated")
	})
	if err != nil {
		return nil, err
	}
	return GetSubsiteByID(siteID)
}

func SetSubsiteLifecycle(ctx context.Context, siteID, actorID int, revision int64, status, reason string) (*Subsite, error) {
	var refunded, ownerID int
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, err := requireSubsiteActor(tx, siteID, actorID, true, true)
		if err != nil {
			return err
		}
		if row.Revision != revision || row.Status == SubsiteClosed {
			return ErrSubsiteConflict
		}
		if !slices.Contains([]string{SubsiteActive, SubsiteSuspended, SubsiteClosed}, status) {
			return ErrSubsiteInvalid
		}
		updates := map[string]any{"status": status, "revision": revision + 1, "admin_note": reason}
		now := time.Now().UTC()
		if status == SubsiteSuspended {
			updates["suspended_at"] = now
		}
		if status == SubsiteActive {
			updates["suspended_at"] = nil
			updates["approved_at"] = now
			updates["approved_by"] = actorID
		}
		if status == SubsiteClosed {
			updates["closed_at"] = now
			var application SubsiteApplication
			err := lockForUpdate(tx).Where("user_id = ?", row.OwnerUserID).First(&application).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if err == nil {
				refunded, err = refundSubsiteApplicationFeeTx(tx, &application, siteID, actorID)
				if err != nil {
					return err
				}
				ownerID = row.OwnerUserID
			}
			// Keep users and financial provenance in their original tenant. Closing
			// never migrates balances/credentials into the main site's identity scope.
			if err := tx.Model(&SubsiteDomain{}).Where("subsite_id = ?", siteID).Update("status", "disabled").Error; err != nil {
				return err
			}
		}
		if err := tx.Model(row).Updates(updates).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.lifecycle."+status, "subsite", fmt.Sprint(siteID), reason)
	})
	if err != nil {
		return nil, err
	}
	if refunded > 0 {
		SyncCommittedUserWalletDelta(ownerID, refunded, "subsite_opening_fee_closed")
	}
	return GetSubsiteByID(siteID)
}

func UpdateSubsitePolicy(ctx context.Context, siteID, actorID int, input Subsite) (*Subsite, error) {
	if math.IsNaN(input.MaxMarkupRatio) || math.IsInf(input.MaxMarkupRatio, 0) || input.MaxMarkupRatio < 1 || input.MaxMarkupRatio > 100 ||
		input.CommissionFreezeDays < 0 || input.CommissionFreezeDays > 365 || input.DailyTransferLimit <= 0 || input.DailyTransferLimit > common.MaxWalletQuota || !slices.Contains([]string{"spread_only", "hybrid"}, input.RebateMode) {
		return nil, ErrSubsiteInvalid
	}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, err := requireSubsiteActor(tx, siteID, actorID, true, true)
		if err != nil {
			return err
		}
		if row.Revision != input.Revision {
			return ErrSubsiteConflict
		}
		if err := tx.Model(row).Updates(map[string]any{"max_markup_ratio": input.MaxMarkupRatio, "commission_freeze_days": input.CommissionFreezeDays, "daily_transfer_limit": input.DailyTransferLimit,
			"rebate_mode": input.RebateMode, "auto_approve_domains": input.AutoApproveDomains, "admin_note": input.AdminNote, "revision": input.Revision + 1}).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.policy.update", "subsite", fmt.Sprint(siteID), "Distribution and financial policy updated")
	})
	if err != nil {
		return nil, err
	}
	return GetSubsiteByID(siteID)
}

func UpdateSubsiteDistribution(ctx context.Context, actorID int, input SubsiteDistribution) error {
	if input.Route == "" || input.Route == "auto" || strings.Contains(input.Route, ":ch-") || !utf8.ValidString(input.Route) || strings.ContainsRune(input.Route, 0) || utf8.RuneCountInString(input.Route) > 64 || !validSubsiteRate(input.MinRateMultiplier, 100) {
		return ErrSubsiteInvalid
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var actor User
		if err := tx.Where("id = ? AND subsite_id = 0 AND role >= ? AND status = ?", actorID, common.RoleAdminUser, common.UserStatusEnabled).First(&actor).Error; err != nil {
			return ErrSubsiteForbidden
		}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "route"}}, DoUpdates: clause.AssignmentColumns([]string{"enabled", "min_rate_multiplier", "updated_at"})}).Create(&input).Error; err != nil {
			return err
		}
		if input.Enabled {
			var sites []Subsite
			if err := tx.Where("status = ? AND group_auto_sync = ?", SubsiteActive, true).Find(&sites).Error; err != nil {
				return err
			}
			for _, site := range sites {
				if _, err := insertSubsiteSyncedGroup(tx, site, input); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func validSubsiteRate(rate, _ float64) bool {
	return !math.IsNaN(rate) && !math.IsInf(rate, 0) && rate > 0 && rate <= 999999
}

func UpdateSubsiteGroups(ctx context.Context, siteID, actorID int, revision int64, items []SubsiteGroupConfig) error {
	if len(items) == 0 || len(items) > 100 {
		return ErrSubsiteInvalid
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		site, err := requireSubsiteActor(tx, siteID, actorID, false, true)
		if err != nil {
			return err
		}
		if site.Revision != revision {
			return ErrSubsiteConflict
		}
		seen := make(map[string]bool, len(items))
		for i := range items {
			item := &items[i]
			if seen[item.Route] || item.Route == "auto" || item.Route == "" || !utf8.ValidString(item.Route) || strings.ContainsRune(item.Route, 0) || utf8.RuneCountInString(item.Route) > 64 || item.SortOrder < 0 || item.SortOrder > 100000 || !validSubsiteRate(item.RateMultiplier, site.MaxMarkupRatio) {
				return ErrSubsiteInvalid
			}
			seen[item.Route] = true
			minimum, err := SubsiteRouteMinimum(tx, siteID, item.Route, false)
			if err != nil {
				return err
			}
			if item.RateMultiplier < minimum {
				return ErrSubsiteInvalid
			}
			item.ID = 0
			item.SubsiteID = siteID
			if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "subsite_id"}, {Name: "route"}}, DoUpdates: clause.AssignmentColumns([]string{"enabled", "display_name", "description", "rate_multiplier", "sort_order", "updated_at"})}).Create(item).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(site).Update("revision", revision+1).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.groups.update", "subsite", fmt.Sprint(siteID), "Group display and pricing updated")
	})
}

func SetSubsiteUserGroupRate(ctx context.Context, siteID, actorID, userID int, route string, rate *float64) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		site, err := requireSubsiteActor(tx, siteID, actorID, false, true)
		if err != nil {
			return err
		}
		if _, err := RequireSubsiteUser(tx, siteID, userID); err != nil {
			return err
		}
		if rate == nil {
			return tx.Where("subsite_id = ? AND user_id = ? AND route = ?", siteID, userID, route).Delete(&SubsiteUserGroupRate{}).Error
		}
		var group SubsiteGroupConfig
		if err := tx.Where("subsite_id = ? AND route = ? AND enabled = ?", siteID, route, true).First(&group).Error; err != nil {
			return ErrSubsiteForbidden
		}
		minimum, err := SubsiteRouteMinimum(tx, siteID, route, false)
		if err != nil {
			return err
		}
		if !validSubsiteRate(*rate, site.MaxMarkupRatio) || *rate < minimum {
			return ErrSubsiteInvalid
		}
		row := SubsiteUserGroupRate{SubsiteID: siteID, UserID: userID, Route: route, RateMultiplier: *rate}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "subsite_id"}, {Name: "user_id"}, {Name: "route"}}, DoUpdates: clause.AssignmentColumns([]string{"rate_multiplier", "updated_at"})}).Create(&row).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.user.rate", "user", fmt.Sprint(userID), "User group price updated")
	})
}

func SetSubsiteUserPolicy(ctx context.Context, siteID, actorID, userID int, routes []string, restrict, balanceDisabled bool) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, true); err != nil {
			return err
		}
		if _, err := RequireSubsiteUser(tx, siteID, userID); err != nil {
			return err
		}
		slices.Sort(routes)
		routes = slices.Compact(routes)
		if len(routes) > 100 {
			return ErrSubsiteInvalid
		}
		for _, route := range routes {
			var n int64
			if err := tx.Model(&SubsiteGroupConfig{}).Where("subsite_id = ? AND route = ? AND enabled = ?", siteID, route, true).Count(&n).Error; err != nil {
				return err
			}
			if n != 1 {
				return ErrSubsiteForbidden
			}
		}
		encoded, err := common.Marshal(routes)
		if err != nil {
			return err
		}
		row := SubsiteUserPolicy{UserID: userID, SubsiteID: siteID, RestrictGroups: restrict, AllowedRoutes: string(encoded), BalanceDisabled: balanceDisabled}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}}, DoUpdates: clause.AssignmentColumns([]string{"restrict_groups", "allowed_routes", "balance_disabled", "updated_at"})}).Create(&row).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.user.policy", "user", fmt.Sprint(userID), "User access policy updated")
	})
}

func AuthorizeSubsiteGroup(ctx context.Context, siteID, userID int, route string) (float64, error) {
	return authorizeSubsiteGroup(DB.WithContext(ctx), siteID, userID, route)
}

func authorizeSubsiteGroup(tx *gorm.DB, siteID, userID int, route string) (float64, error) {
	if siteID <= 0 || userID <= 0 || route == "" || route == "auto" {
		return 0, ErrSubsiteForbidden
	}
	var site Subsite
	if err := tx.Where("id = ? AND status = ?", siteID, SubsiteActive).First(&site).Error; err != nil {
		return 0, ErrSubsiteInactive
	}
	var user User
	if err := tx.Select("id", "status").Where("id = ? AND subsite_id = ? AND role = ?", userID, siteID, common.RoleCommonUser).First(&user).Error; err != nil || user.Status != common.UserStatusEnabled {
		return 0, ErrSubsiteForbidden
	}
	var policy SubsiteUserPolicy
	err := tx.Where("user_id = ? AND subsite_id = ?", userID, siteID).First(&policy).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, err
	}
	if policy.RestrictGroups {
		var routes []string
		if common.UnmarshalJsonStr(policy.AllowedRoutes, &routes) != nil || !slices.Contains(routes, route) {
			return 0, ErrSubsiteForbidden
		}
	}
	minimum, err := SubsiteRouteMinimum(tx, siteID, route, true)
	if err != nil {
		return 0, err
	}
	var config SubsiteGroupConfig
	if err := tx.Where("subsite_id = ? AND route = ? AND enabled = ?", siteID, route, true).First(&config).Error; err != nil {
		return 0, ErrSubsiteForbidden
	}
	rate := config.RateMultiplier
	var override SubsiteUserGroupRate
	err = tx.Where("subsite_id = ? AND user_id = ? AND route = ?", siteID, userID, route).First(&override).Error
	if err == nil {
		rate = override.RateMultiplier
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, err
	}
	if !validSubsiteRate(rate, site.MaxMarkupRatio) || rate < minimum {
		return 0, ErrSubsiteForbidden
	}
	return rate, nil
}

// SubsiteRouteMinimum validates the real route's provenance before its markup
// is considered. Self-operated names alone never grant access to a channel.
func SubsiteRouteMinimum(tx *gorm.DB, siteID int, route string, requireEnabledChannel bool) (float64, error) {
	if strings.HasPrefix(route, fmt.Sprintf("s%d:ch-", siteID)) {
		query := tx.Model(&Channel{}).Where("subsite_id = ?", siteID).Where(map[string]any{"group": route})
		if requireEnabledChannel {
			query = query.Where("status = ?", common.ChannelStatusEnabled)
		}
		var count int64
		if err := query.Count(&count).Error; err != nil {
			return 0, err
		}
		if count != 1 {
			return 0, ErrSubsiteForbidden
		}
		return 0, nil
	}
	if strings.Contains(route, ":ch-") {
		return 0, ErrSubsiteForbidden
	}
	var dist SubsiteDistribution
	if err := tx.Where("route = ? AND enabled = ?", route, true).First(&dist).Error; err != nil {
		return 0, ErrSubsiteForbidden
	}
	return dist.MinRateMultiplier, nil
}

func GetSubsiteCatalogGroupRate(ctx context.Context, siteID int, route string) (float64, error) {
	tx := DB.WithContext(ctx)
	var site Subsite
	if err := tx.Where("id = ? AND status = ?", siteID, SubsiteActive).First(&site).Error; err != nil {
		return 0, ErrSubsiteInactive
	}
	minimum, err := SubsiteRouteMinimum(tx, siteID, route, true)
	if err != nil {
		return 0, err
	}
	var config SubsiteGroupConfig
	if err := tx.Where("subsite_id = ? AND route = ? AND enabled = ?", siteID, route, true).First(&config).Error; err != nil {
		return 0, ErrSubsiteForbidden
	}
	if !validSubsiteRate(config.RateMultiplier, site.MaxMarkupRatio) || config.RateMultiplier < minimum {
		return 0, ErrSubsiteForbidden
	}
	return config.RateMultiplier, nil
}

func SetSubsiteUserStatus(ctx context.Context, siteID, actorID, userID, status int) error {
	if status != common.UserStatusEnabled && status != common.UserStatusDisabled {
		return ErrSubsiteInvalid
	}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, true); err != nil {
			return err
		}
		user, err := RequireSubsiteUser(tx, siteID, userID)
		if err != nil {
			return err
		}
		if _, err := IncrementUserAuthVersionWithTx(tx, userID); err != nil {
			return err
		}
		if err := tx.Model(user).Update("status", status).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.user.status", "user", fmt.Sprint(userID), fmt.Sprintf("Status %d", status))
	})
	if err != nil {
		return err
	}
	if err := PublishUserAuthCache(userID); err != nil {
		return err
	}
	if err := InvalidateUserTokensCache(userID); err != nil {
		return err
	}
	_, err = RevokeAllUserSessions(userID, "subsite_status_change")
	return err
}

func ListSubsiteGroups(ctx context.Context, siteID int) ([]SubsiteGroupConfig, error) {
	var rows []SubsiteGroupConfig
	err := DB.WithContext(ctx).Where("subsite_id = ?", siteID).Order("sort_order, id").Find(&rows).Error
	return rows, err
}

type SubsiteUserAccess struct {
	Restrict        bool                   `json:"restrict"`
	Routes          []string               `json:"routes"`
	BalanceDisabled bool                   `json:"balance_disabled"`
	Rates           []SubsiteUserGroupRate `json:"rates"`
}

func GetSubsiteUserAccess(ctx context.Context, siteID, actorID, userID int) (*SubsiteUserAccess, error) {
	result := SubsiteUserAccess{Routes: []string{}, Rates: []SubsiteUserGroupRate{}}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, false); err != nil {
			return err
		}
		if _, err := RequireSubsiteUser(tx, siteID, userID); err != nil {
			return err
		}
		var policy SubsiteUserPolicy
		err := tx.Where("subsite_id = ? AND user_id = ?", siteID, userID).First(&policy).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		result.Restrict, result.BalanceDisabled = policy.RestrictGroups, policy.BalanceDisabled
		if policy.AllowedRoutes != "" && common.UnmarshalJsonStr(policy.AllowedRoutes, &result.Routes) != nil {
			return ErrSubsiteInvalid
		}
		return tx.Where("subsite_id = ? AND user_id = ?", siteID, userID).Order("route").Find(&result.Rates).Error
	})
	return &result, err
}

// Funding restrictions are separate from route access: personal cash and bonus
// funding check this policy, while team and subscription funds retain their own
// permissions and accounting.
func SubsiteUserBalanceAllowed(ctx context.Context, siteID, userID int) (bool, error) {
	if siteID == 0 {
		return true, nil
	}
	var policy SubsiteUserPolicy
	err := DB.WithContext(ctx).Where("subsite_id = ? AND user_id = ?", siteID, userID).First(&policy).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return true, nil
	}
	return !policy.BalanceDisabled, err
}

func SetSubsiteAutoSync(ctx context.Context, siteID, actorID int, enabled bool) error {
	site, err := GetSubsiteByID(siteID)
	if err != nil {
		return err
	}
	rule := site.GroupAutoSyncRule
	rule.Enabled = enabled
	_, err = UpdateSubsiteAutoSyncRule(ctx, siteID, actorID, site.Revision, rule, enabled)
	return err
}

func ListSubsiteUsers(ctx context.Context, siteID, offset, limit int) ([]User, int64, error) {
	var rows []User
	var total int64
	query := DB.WithContext(ctx).Model(&User{}).Where("subsite_id = ? AND role = ?", siteID, common.RoleCommonUser)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := query.Select("id", "username", "display_name", "email", "status", "quota", "used_quota", "request_count", "subsite_id").Order("id desc").Offset(max(offset, 0)).Limit(min(max(limit, 1), 100)).Find(&rows).Error
	return rows, total, err
}

func CleanSubsitePublic(site Subsite) Subsite { site.AdminNote = ""; return site }

func subsiteReferenceValid(ref string) bool {
	return len(ref) >= 8 && len(ref) <= 80 && !strings.ContainsAny(ref, " \t\n\r") && strings.IndexFunc(ref, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == ':')
	}) < 0
}
