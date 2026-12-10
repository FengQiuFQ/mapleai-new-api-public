package model

import (
	"context"
	"fmt"
	"math"

	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type SubsiteGroupAutoSyncRule struct {
	Enabled      bool    `json:"enabled"`
	Visibility   string  `json:"visibility"`
	PricingMode  string  `json:"pricing_mode"`
	PricingValue float64 `json:"pricing_value"`
}

func NormalizeSubsiteAutoSyncRule(rule SubsiteGroupAutoSyncRule) (SubsiteGroupAutoSyncRule, error) {
	if rule.Visibility == "" {
		rule.Visibility = "show"
	}
	if rule.PricingMode == "" {
		rule.PricingMode = "percent"
	}
	if (rule.Visibility != "show" && rule.Visibility != "hide") || math.IsNaN(rule.PricingValue) || math.IsInf(rule.PricingValue, 0) || rule.PricingValue < 0 {
		return rule, ErrSubsiteInvalid
	}
	switch rule.PricingMode {
	case "floor":
		rule.PricingValue = 0
	case "fixed_delta":
		if rule.PricingValue > 999999 {
			return rule, ErrSubsiteInvalid
		}
	case "percent":
		if rule.PricingValue > 99999900 {
			return rule, ErrSubsiteInvalid
		}
	default:
		return rule, ErrSubsiteInvalid
	}
	return rule, nil
}

func subsiteAutoSyncRate(floor float64, rule SubsiteGroupAutoSyncRule) float64 {
	base := decimal.NewFromFloat(floor)
	rate := base
	switch rule.PricingMode {
	case "percent":
		rate = base.Mul(decimal.NewFromInt(1).Add(decimal.NewFromFloat(rule.PricingValue).Div(decimal.NewFromInt(100))))
	case "fixed_delta":
		rate = base.Add(decimal.NewFromFloat(rule.PricingValue))
	}
	rate = decimal.Max(rate.Round(4), base)
	rate = decimal.Min(rate, decimal.NewFromInt(999999))
	value, _ := rate.Float64()
	return value
}

func insertSubsiteSyncedGroup(tx *gorm.DB, site Subsite, distribution SubsiteDistribution) (int64, error) {
	rule, err := NormalizeSubsiteAutoSyncRule(site.GroupAutoSyncRule)
	if err != nil {
		return 0, err
	}
	display := system_setting.GetGroupDisplay(distribution.Route)
	description := setting.GetUsableGroupDescription(distribution.Route)
	if display.Description != nil {
		description = *display.Description
	}
	row := SubsiteGroupConfig{SubsiteID: site.ID, Route: distribution.Route, Enabled: rule.Visibility == "show", DisplayName: display.Label, Description: description, SortOrder: min(max(display.Order, 0), 100000), RateMultiplier: subsiteAutoSyncRate(distribution.MinRateMultiplier, rule)}
	result := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "subsite_id"}, {Name: "route"}}, DoNothing: true}).Create(&row)
	return result.RowsAffected, result.Error
}

func UpdateSubsiteAutoSyncRule(ctx context.Context, siteID, actorID int, revision int64, input SubsiteGroupAutoSyncRule, applyExisting bool) (int64, error) {
	rule, err := NormalizeSubsiteAutoSyncRule(input)
	if err != nil {
		return 0, err
	}
	var count int64
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		site, err := requireSubsiteActor(tx, siteID, actorID, false, true)
		if err != nil {
			return err
		}
		if revision != site.Revision {
			return ErrSubsiteConflict
		}
		site.GroupAutoSyncRule, site.GroupAutoSync = rule, rule.Enabled
		if rule.Enabled && applyExisting {
			var rows []SubsiteDistribution
			if err := tx.Where("enabled = ?", true).Order("route").Find(&rows).Error; err != nil {
				return err
			}
			for _, row := range rows {
				n, err := insertSubsiteSyncedGroup(tx, *site, row)
				if err != nil {
					return err
				}
				count += n
			}
		}
		if err := tx.Model(site).Select("GroupAutoSync", "GroupAutoSyncRule", "Revision").Updates(Subsite{GroupAutoSync: rule.Enabled, GroupAutoSyncRule: rule, Revision: revision + 1}).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.groups.autosync", "subsite", fmt.Sprint(siteID), fmt.Sprintf("Rule %s %s; initialized %d", rule.Visibility, rule.PricingMode, count))
	})
	return count, err
}
