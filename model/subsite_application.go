package model

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const subsiteApplicationPolicyKey = "SubsiteApplicationPolicy"

var (
	ErrSubsiteApplyDisabled = common.NewMessage("Subsite applications are currently disabled")
	ErrSubsiteApplyBalance  = common.NewMessage("Insufficient balance for the subsite opening fee")
	ErrSubsiteApplyConsent  = common.NewMessage("Subsite opening terms changed. Refresh and confirm the fee again.")
)

// Monetary policy fields are system USD credits, never payment-provider money.
// One option document and revision make changes atomic across application reads.
type SubsiteApplicationPolicy struct {
	SelfApplyEnabled         bool                     `json:"self_apply_enabled"`
	AutoApprove              bool                     `json:"auto_approve"`
	MinTotalRecharged        float64                  `json:"min_total_recharged"`
	BalanceFee               float64                  `json:"balance_fee"`
	Revision                 int64                    `json:"revision"`
	AutoProvisionEnabled     bool                     `json:"auto_provision_enabled"`
	ManagedDomainSuffix      string                   `json:"managed_domain_suffix"`
	DefaultGroupAutoSyncRule SubsiteGroupAutoSyncRule `json:"default_group_auto_sync_rule"`
	OpeningEmailEnabled      bool                     `json:"opening_email_enabled"`
}

type SubsiteApplicationStatus struct {
	SelfApplyEnabled  bool                `json:"self_apply_enabled"`
	AutoApprove       bool                `json:"auto_approve"`
	MinTotalRecharged float64             `json:"min_total_recharged"`
	BalanceFee        float64             `json:"balance_fee"`
	TotalRecharged    float64             `json:"total_recharged"`
	SpendableBalance  float64             `json:"spendable_balance"`
	QualificationMode string              `json:"qualification_mode"`
	RequiredFeeQuota  int                 `json:"required_fee_quota"`
	CanApply          bool                `json:"can_apply"`
	BlockReason       string              `json:"block_reason"`
	PolicyRevision    int64               `json:"policy_revision"`
	Application       *SubsiteApplication `json:"application"`
}

func subsitePolicyQuotas(policy SubsiteApplicationPolicy) (int, int, error) {
	if policy.Revision < 1 || policy.Revision == math.MaxInt64 || math.IsNaN(policy.MinTotalRecharged) || math.IsInf(policy.MinTotalRecharged, 0) || policy.MinTotalRecharged < 0 || math.IsNaN(policy.BalanceFee) || math.IsInf(policy.BalanceFee, 0) || policy.BalanceFee < 0 || common.QuotaPerUnit <= 0 {
		return 0, 0, ErrSubsiteInvalid
	}
	thresholdAmount := decimal.NewFromFloat(policy.MinTotalRecharged).Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	feeAmount := decimal.NewFromFloat(policy.BalanceFee).Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	if !thresholdAmount.Equal(thresholdAmount.Round(0)) || !feeAmount.Equal(feeAmount.Round(0)) {
		return 0, 0, ErrSubsiteInvalid
	}
	threshold, err := common.WalletQuotaFromDecimalStrict(thresholdAmount)
	if err != nil {
		return 0, 0, ErrSubsiteInvalid
	}
	fee, err := common.WalletQuotaFromDecimalStrict(feeAmount)
	if err != nil {
		return 0, 0, ErrSubsiteInvalid
	}
	return threshold, fee, nil
}

func subsiteApplicationPolicyTx(tx *gorm.DB, lock bool) (SubsiteApplicationPolicy, Option, error) {
	policy := SubsiteApplicationPolicy{SelfApplyEnabled: true, AutoApprove: true, MinTotalRecharged: 500, BalanceFee: 188, Revision: 1,
		AutoProvisionEnabled: true, ManagedDomainSuffix: SubsiteManagedDomainSuffix, DefaultGroupAutoSyncRule: SubsiteGroupAutoSyncRule{Enabled: true, Visibility: "show", PricingMode: "percent"}, OpeningEmailEnabled: true}
	raw, err := common.Marshal(policy)
	if err != nil {
		return policy, Option{}, err
	}
	initial := Option{Key: subsiteApplicationPolicyKey, Value: string(raw)}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&initial).Error; err != nil {
		return policy, Option{}, err
	}
	query := tx
	if lock {
		query = lockForUpdate(query)
	}
	var option Option
	if err := query.Where(map[string]any{"key": subsiteApplicationPolicyKey}).First(&option).Error; err != nil {
		return policy, option, err
	}
	if err := common.UnmarshalJsonStr(option.Value, &policy); err != nil {
		return policy, option, err
	}
	_, _, err = subsitePolicyQuotas(policy)
	if err == nil && policy.ManagedDomainSuffix != SubsiteManagedDomainSuffix {
		err = ErrSubsiteInvalid
	}
	if err == nil {
		policy.DefaultGroupAutoSyncRule, err = NormalizeSubsiteAutoSyncRule(policy.DefaultGroupAutoSyncRule)
	}
	return policy, option, err
}

func GetSubsiteApplicationPolicy(ctx context.Context) (SubsiteApplicationPolicy, error) {
	policy, _, err := subsiteApplicationPolicyTx(DB.WithContext(ctx), false)
	return policy, err
}

func UpdateSubsiteApplicationPolicy(ctx context.Context, actorID int, input SubsiteApplicationPolicy) (SubsiteApplicationPolicy, error) {
	if _, _, err := subsitePolicyQuotas(input); err != nil {
		return input, err
	}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var actor User
		if err := tx.Where("id = ? AND subsite_id = 0 AND role >= ? AND status = ?", actorID, common.RoleAdminUser, common.UserStatusEnabled).First(&actor).Error; err != nil {
			return ErrSubsiteForbidden
		}
		policy, option, err := subsiteApplicationPolicyTx(tx, true)
		if err != nil {
			return err
		}
		if input.Revision != policy.Revision {
			return ErrSubsiteConflict
		}
		if input.ManagedDomainSuffix != SubsiteManagedDomainSuffix {
			return ErrSubsiteInvalid
		}
		input.DefaultGroupAutoSyncRule, err = NormalizeSubsiteAutoSyncRule(input.DefaultGroupAutoSyncRule)
		if err != nil {
			return err
		}
		input.Revision++
		raw, err := common.Marshal(input)
		if err != nil {
			return err
		}
		updated := tx.Model(&Option{}).Where(map[string]any{"key": option.Key, "value": option.Value}).Update("value", string(raw))
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return ErrSubsiteConflict
		}
		return recordSubsiteAudit(tx, 0, actorID, "subsite.application.policy", "policy", fmt.Sprint(input.Revision), "Opening policy updated")
	})
	return input, err
}

// Use the same verified credit facts as refunds. This excludes gifts, pending
// orders, unverified manual completions, and subscription shadow top-ups. A
// refund removes its proportional credited amount, independent of currency.
func subsiteTotalRechargedTx(tx *gorm.DB, userID int) (decimal.Decimal, error) {
	var rows []TopUp
	if err := tx.Select("id").Where("user_id = ? AND status = ? AND verified_event_receipt <> ?", userID, common.TopUpStatusSuccess, "").Find(&rows).Error; err != nil {
		return decimal.Zero, err
	}
	total := decimal.Zero
	for _, row := range rows {
		source, err := PaymentRefundSourceTx(tx, "topup", strconv.Itoa(row.Id))
		if err != nil {
			return decimal.Zero, err
		}
		if source.CreditedQuota <= 0 {
			continue
		}
		paid, err := decimal.NewFromString(source.PaidAmount)
		if err != nil || !paid.IsPositive() {
			continue
		}
		refunded, err := decimal.NewFromString(source.RefundedAmount)
		if err != nil || refunded.IsNegative() || refunded.GreaterThan(paid) {
			continue
		}
		total = total.Add(decimal.NewFromInt(int64(source.CreditedQuota)).Mul(paid.Sub(refunded)).Div(paid))
	}
	return total, nil
}

func subsiteApplicationStatusTx(tx *gorm.DB, user User, policy SubsiteApplicationPolicy) (SubsiteApplicationStatus, error) {
	threshold, fee, err := subsitePolicyQuotas(policy)
	if err != nil {
		return SubsiteApplicationStatus{}, err
	}
	total, err := subsiteTotalRechargedTx(tx, user.Id)
	if err != nil {
		return SubsiteApplicationStatus{}, err
	}
	status := SubsiteApplicationStatus{SelfApplyEnabled: policy.SelfApplyEnabled, AutoApprove: policy.AutoApprove, MinTotalRecharged: policy.MinTotalRecharged, BalanceFee: policy.BalanceFee, PolicyRevision: policy.Revision, QualificationMode: "balance_fee", RequiredFeeQuota: fee, CanApply: true}
	status.TotalRecharged, _ = total.Div(decimal.NewFromFloat(common.QuotaPerUnit)).Float64()
	status.SpendableBalance = float64(max(0, user.Quota)) / common.QuotaPerUnit
	if total.GreaterThanOrEqual(decimal.NewFromInt(int64(threshold))) {
		status.QualificationMode, status.RequiredFeeQuota = "cumulative_recharge", 0
	}
	var application SubsiteApplication
	err = tx.Where("user_id = ?", user.Id).First(&application).Error
	if err == nil {
		status.Application = &application
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return status, err
	}
	var sites int64
	if err := tx.Model(&Subsite{}).Where("owner_user_id = ?", user.Id).Count(&sites).Error; err != nil {
		return status, err
	}
	switch {
	case user.Status != common.UserStatusEnabled || user.SubsiteID != 0 || user.Role != common.RoleCommonUser:
		status.BlockReason = "user_inactive"
	case sites != 0:
		status.BlockReason = "has_subsite"
	case status.Application != nil && (status.Application.Status != "rejected" || status.Application.FeeQuota > 0 && status.Application.FeeRefundedAt == nil):
		status.BlockReason = "already_applied"
	case !policy.SelfApplyEnabled:
		status.BlockReason = "self_apply_disabled"
	case user.Quota < status.RequiredFeeQuota:
		status.BlockReason = "insufficient_balance"
	}
	status.CanApply = status.BlockReason == ""
	return status, nil
}

func GetSubsiteApplicationStatus(ctx context.Context, userID int) (SubsiteApplicationStatus, error) {
	var status SubsiteApplicationStatus
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		policy, _, err := subsiteApplicationPolicyTx(tx, false)
		if err != nil {
			return err
		}
		var user User
		if err := tx.First(&user, userID).Error; err != nil {
			return ErrSubsiteForbidden
		}
		if user.SubsiteID != 0 {
			return ErrSubsiteForbidden
		}
		status, err = subsiteApplicationStatusTx(tx, user, policy)
		return err
	})
	if err == nil && status.Application != nil {
		err = AttachSubsiteApplicationFulfillment(ctx, status.Application)
	}
	return status, err
}

func validSubsiteApplicationText(value string, limit int) bool {
	return value != "" && utf8.ValidString(value) && utf8.RuneCountInString(value) <= limit && !strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' })
}

func SubmitSubsiteApplication(ctx context.Context, userID int, name, reason string, revision int64, expectedFee int) (*SubsiteApplication, error) {
	name, reason = strings.TrimSpace(name), strings.TrimSpace(reason)
	if !validSubsiteApplicationText(name, 120) || !validSubsiteApplicationText(reason, 1000) || revision < 1 || expectedFee < 0 || expectedFee > common.MaxWalletQuota {
		return nil, ErrSubsiteInvalid
	}
	var row SubsiteApplication
	var charged int
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		policy, _, err := subsiteApplicationPolicyTx(tx, true)
		if err != nil {
			return err
		}
		var user User
		if err := lockForUpdate(tx).Where("id = ? AND subsite_id = 0 AND role = ? AND status = ?", userID, common.RoleCommonUser, common.UserStatusEnabled).First(&user).Error; err != nil {
			return ErrSubsiteForbidden
		}
		status, err := subsiteApplicationStatusTx(tx, user, policy)
		if err != nil {
			return err
		}
		if revision != policy.Revision || expectedFee != status.RequiredFeeQuota {
			return ErrSubsiteApplyConsent
		}
		switch status.BlockReason {
		case "self_apply_disabled":
			return ErrSubsiteApplyDisabled
		case "insufficient_balance":
			return ErrSubsiteApplyBalance
		case "":
		default:
			return ErrSubsiteConflict
		}
		if status.Application != nil {
			row = *status.Application
		}
		row.UserID, row.SiteName, row.Reason, row.Status = userID, name, reason, SubsitePending
		row.QualificationType, row.FeeQuota, row.FeeRefundedAt = status.QualificationMode, status.RequiredFeeQuota, nil
		row.ReviewNote, row.ReviewedBy, row.ReviewedAt = "", 0, nil
		if row.FeeQuota > 0 {
			if _, _, err := ApplyUserWalletDeltaTx(tx, userID, -row.FeeQuota); err != nil {
				return err
			}
			charged = row.FeeQuota
		}
		if policy.AutoApprove {
			row.Status = "approved"
			now := time.Now().UTC()
			row.ReviewedAt = &now
		}
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		siteID := 0
		if policy.AutoApprove {
			site, err := newSubsiteForOwner(userID, name, 0)
			if err != nil {
				return err
			}
			if err := tx.Create(site).Error; err != nil {
				return err
			}
			if err := prepareSubsiteFulfillmentTx(tx, site, policy); err != nil {
				return err
			}
			siteID = site.ID
		}
		return recordSubsiteAudit(tx, siteID, userID, "subsite.application.submit", "application", fmt.Sprint(row.ID), fmt.Sprintf("Qualification %s; opening fee quota %d", row.QualificationType, row.FeeQuota))
	})
	if err == nil && charged > 0 {
		SyncCommittedUserWalletDelta(userID, -charged, "subsite_opening_fee")
	}
	if err == nil {
		err = AttachSubsiteApplicationFulfillment(ctx, &row)
	}
	return &row, err
}

func newSubsiteForOwner(ownerID int, name string, approvedBy int) (*Subsite, error) {
	dailyLimit, err := common.WalletQuotaFromDecimalStrict(decimal.NewFromFloat(common.QuotaPerUnit).Mul(decimal.NewFromInt(1000)))
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	return &Subsite{OwnerUserID: ownerID, Status: SubsiteActive, Revision: 1, SiteName: name, ShowMainAnnouncements: true, RebateMode: "hybrid", MaxMarkupRatio: 3, CommissionFreezeDays: 7, DailyTransferLimit: dailyLimit, ApprovedBy: approvedBy, ApprovedAt: &now}, nil
}

// The application snapshot, rather than today's policy, determines the refund.
// A marker in the same transaction makes repeated reviews/closure charge-neutral.
func refundSubsiteApplicationFeeTx(tx *gorm.DB, app *SubsiteApplication, siteID, actorID int) (int, error) {
	if app.FeeQuota <= 0 || app.FeeRefundedAt != nil {
		return 0, nil
	}
	if _, _, err := ApplyUserWalletDeltaTx(tx, app.UserID, app.FeeQuota); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, ErrWalletQuotaLimitExceeded) {
			// Revocation must still take effect if the owner's wallet cannot
			// receive funds. Keep the original fee and unpaid marker for recovery.
			return 0, recordSubsiteAudit(tx, siteID, actorID, "subsite.application.fee_refund_pending", "application", fmt.Sprint(app.ID), fmt.Sprintf("Opening fee quota %d remains unpaid: owner wallet unavailable", app.FeeQuota))
		}
		return 0, err
	}
	now := time.Now().UTC()
	if err := tx.Model(app).Update("fee_refunded_at", now).Error; err != nil {
		return 0, err
	}
	app.FeeRefundedAt = &now
	if err := recordSubsiteAudit(tx, siteID, actorID, "subsite.application.fee_refund", "application", fmt.Sprint(app.ID), fmt.Sprintf("Opening fee quota %d refunded", app.FeeQuota)); err != nil {
		return 0, err
	}
	return app.FeeQuota, nil
}
