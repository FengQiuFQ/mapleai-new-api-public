package model

import (
	"context"
	"fmt"
	"github.com/QuantumNous/new-api/common"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"math"
	"strings"
)

// SubsiteBillingSnapshot is an immutable server-owned receipt of the selected
// tenant/group's prices. Deferred tasks persist it with their billing state;
// client payloads never deserialize directly into a trusted snapshot.
type SubsiteBillingSnapshot = hosttypes.SubsiteBillingSnapshot

// SettleSubsiteBilledCommissionTx derives platform cost from the immutable
// server price receipt. Funding owners call it inside their own durable wallet
// settlement transaction; bonus and subscription usage create no cash liability.
func SettleSubsiteBilledCommissionTx(tx *gorm.DB, snapshot *SubsiteBillingSnapshot, ref string, billed int) (bool, error) {
	if snapshot == nil {
		return false, nil
	}
	if billed < 0 || billed > common.MaxWalletQuota || tx == nil {
		return false, ErrSubsiteInvalid
	}
	if snapshot.FundingSource == "bonus" || snapshot.FundingSource == "subscription" {
		return false, nil
	}
	if snapshot.FundingSource != "personal" && snapshot.FundingSource != "team" {
		return false, ErrSubsiteInvalid
	}
	var cost decimal.Decimal
	switch snapshot.SourceRoute {
	case "self_operated":
		cost = decimal.NewFromInt(int64(billed)).Mul(decimal.NewFromInt(4)).Div(decimal.NewFromInt(100)).Ceil()
	case "distribution":
		if math.IsNaN(snapshot.Floor) || math.IsInf(snapshot.Floor, 0) || math.IsNaN(snapshot.EffectiveRate) || math.IsInf(snapshot.EffectiveRate, 0) || snapshot.Floor <= 0 || snapshot.EffectiveRate < snapshot.Floor {
			return false, ErrSubsiteInvalid
		}
		cost = decimal.NewFromInt(int64(billed)).Mul(decimal.NewFromFloat(snapshot.Floor)).Div(decimal.NewFromFloat(snapshot.EffectiveRate)).Ceil()
	default:
		return false, ErrSubsiteInvalid
	}
	return SettleSubsiteCommissionSnapshotTx(tx, snapshot, ref, billed, int(cost.IntPart()))
}

func ResolveSubsiteBillingSnapshot(ctx context.Context, siteID, userID int, group string, team bool) (*SubsiteBillingSnapshot, error) {
	var snapshot SubsiteBillingSnapshot
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var site Subsite
		if err := lockForUpdate(tx).Where("id = ? AND status = ?", siteID, SubsiteActive).First(&site).Error; err != nil {
			return ErrSubsiteInactive
		}
		rate, err := authorizeSubsiteGroup(tx, siteID, userID, group)
		if err != nil {
			return err
		}
		if team {
			var config SubsiteGroupConfig
			if err := tx.Where("subsite_id = ? AND route = ? AND enabled = ?", siteID, group, true).First(&config).Error; err != nil {
				return ErrSubsiteForbidden
			}
			rate = config.RateMultiplier
		}
		floor, err := SubsiteRouteMinimum(tx, siteID, group, true)
		if err != nil {
			return err
		}
		source := "distribution"
		if strings.HasPrefix(group, fmt.Sprintf("s%d:ch-", siteID)) {
			source = "self_operated"
			floor = rate
		}
		funding := "personal"
		if team {
			funding = "team"
		}
		if source == "self_operated" {
			var channel Channel
			if err := tx.Where("subsite_id = ?", siteID).Where(map[string]any{"group": group}).First(&channel).Error; err != nil {
				return ErrSubsiteForbidden
			}
			switch channel.SubsiteFundingMode {
			case "", "balance_only":
			case "bonus_only":
				if team {
					return ErrSubsiteForbidden
				}
				funding = "bonus"
			default:
				return ErrSubsiteInvalid
			}
		}
		snapshot = SubsiteBillingSnapshot{SiteID: site.ID, UserID: userID, OwnerUserID: site.OwnerUserID, Group: group, EffectiveRate: rate, Floor: floor, SourceRoute: source, FundingSource: funding, CommissionFreezeDays: site.CommissionFreezeDays, Revision: site.Revision}
		return nil
	})
	return &snapshot, err
}
