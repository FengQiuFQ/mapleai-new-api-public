package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// These are commission liabilities, not a second user wallet. All spendable
// user and owner funds continue to live in User.Quota.
type SubsiteWallet struct {
	SubsiteID           int       `json:"subsite_id" gorm:"primaryKey;autoIncrement:false"`
	FrozenCommission    int       `json:"frozen_commission"`
	AvailableCommission int       `json:"available_commission"`
	TotalEarned         int       `json:"total_earned"`
	TotalWithdrawn      int       `json:"total_withdrawn"`
	DebtBalance         int       `json:"debt_balance"`
	UpdatedAt           time.Time `json:"updated_at"`
}

type SubsiteFundTransfer struct {
	ID          int       `json:"id"`
	SubsiteID   int       `json:"subsite_id" gorm:"uniqueIndex:ux_subsite_fund_ref;index;not null"`
	Reference   string    `json:"reference" gorm:"type:varchar(80);uniqueIndex:ux_subsite_fund_ref;not null"`
	Kind        string    `json:"kind" gorm:"type:varchar(24)"`
	UserID      int       `json:"user_id" gorm:"index"`
	Quota       int       `json:"quota"`
	OwnerBefore int       `json:"owner_before"`
	OwnerAfter  int       `json:"owner_after"`
	UserBefore  int       `json:"user_before"`
	UserAfter   int       `json:"user_after"`
	CreatedAt   time.Time `json:"created_at" gorm:"index"`
}

type SubsiteCommissionLedger struct {
	ID            int       `json:"id"`
	SubsiteID     int       `json:"subsite_id" gorm:"index;uniqueIndex:ux_subsite_commission_ref;not null"`
	Reference     string    `json:"reference" gorm:"type:varchar(80);uniqueIndex:ux_subsite_commission_ref;not null"`
	SourceType    string    `json:"source_type" gorm:"type:varchar(20)"`
	UserID        int       `json:"user_id" gorm:"index"`
	Route         string    `json:"route" gorm:"type:varchar(64)"`
	BilledQuota   int       `json:"billed_quota"`
	PlatformCost  int       `json:"platform_cost"`
	SpreadQuota   int       `json:"spread_quota"`
	ReversedQuota int       `json:"reversed_quota"`
	DebtOffset    int       `json:"debt_offset"`
	BillingDigest string    `json:"-" gorm:"type:varchar(64)"`
	Status        string    `json:"status" gorm:"type:varchar(20);index"`
	ThawAt        time.Time `json:"thaw_at" gorm:"index"`
	CreatedAt     time.Time `json:"created_at" gorm:"index"`
}

type SubsiteRedeemCode struct {
	ID             int        `json:"id"`
	SubsiteID      int        `json:"subsite_id" gorm:"index;not null"`
	BatchReference string     `json:"batch_reference" gorm:"type:varchar(80);index"`
	CodeHash       string     `json:"-" gorm:"type:varchar(64);uniqueIndex;not null"`
	Hint           string     `json:"hint" gorm:"type:varchar(12)"`
	Kind           string     `json:"kind" gorm:"type:varchar(20)"`
	Quota          int        `json:"quota"`
	Status         string     `json:"status" gorm:"type:varchar(20);index"`
	UsedBy         int        `json:"used_by"`
	UsedAt         *time.Time `json:"used_at,omitempty"`
	ExpiresAt      time.Time  `json:"expires_at"`
	CreatedAt      time.Time  `json:"created_at"`
}

type SubsiteRefundRequest struct {
	ID         int       `json:"id"`
	SubsiteID  int       `json:"subsite_id" gorm:"index;uniqueIndex:ux_subsite_refund_ref;not null"`
	Reference  string    `json:"reference" gorm:"type:varchar(80);uniqueIndex:ux_subsite_refund_ref;not null"`
	OrderID    int       `json:"order_id" gorm:"index"`
	UserID     int       `json:"user_id"`
	Quota      int       `json:"quota"`
	Reason     string    `json:"reason" gorm:"type:varchar(500)"`
	Status     string    `json:"status" gorm:"type:varchar(20);index"`
	ReviewedBy int       `json:"reviewed_by"`
	ReviewNote string    `json:"review_note" gorm:"type:varchar(500)"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func SubsiteWalletMigrationModels() []any {
	return []any{&SubsiteWallet{}, &SubsiteFundTransfer{}, &SubsiteCommissionLedger{}, &SubsiteRedeemCode{}, &SubsiteRefundRequest{}}
}

func lockSubsiteWallet(tx *gorm.DB, siteID int) (*SubsiteWallet, error) {
	initial := SubsiteWallet{SubsiteID: siteID}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&initial).Error; err != nil {
		return nil, err
	}
	var row SubsiteWallet
	if err := lockForUpdate(tx).First(&row, siteID).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func TransferSubsiteFunds(ctx context.Context, siteID, actorID, userID, quota int, ref string) (*SubsiteFundTransfer, bool, error) {
	if quota <= 0 || quota > common.MaxWalletQuota || !subsiteReferenceValid(ref) {
		return nil, false, ErrSubsiteInvalid
	}
	var row SubsiteFundTransfer
	replay := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		site, err := requireSubsiteActor(tx, siteID, actorID, false, true)
		if err != nil {
			return err
		}
		err = tx.Where("subsite_id = ? AND reference = ?", siteID, ref).First(&row).Error
		if err == nil {
			if row.Kind != "transfer" || row.UserID != userID || row.Quota != quota {
				return ErrSubsiteConflict
			}
			replay = true
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if _, err := RequireSubsiteUser(tx, siteID, userID); err != nil {
			return err
		}
		start := time.Now().UTC().Truncate(24 * time.Hour)
		var existing []SubsiteFundTransfer
		if err := tx.Select("quota").Where("subsite_id = ? AND kind = ? AND created_at >= ?", siteID, "transfer", start).Find(&existing).Error; err != nil {
			return err
		}
		remaining := site.DailyTransferLimit
		for _, entry := range existing {
			if entry.Quota > remaining {
				return ErrSubsiteInvalid
			}
			remaining -= entry.Quota
		}
		if quota > remaining {
			return ErrSubsiteInvalid
		}
		row = SubsiteFundTransfer{SubsiteID: siteID, Reference: ref, Kind: "transfer", UserID: userID, Quota: quota}
		row.OwnerBefore, row.OwnerAfter, err = ApplyUserWalletDeltaTx(tx, site.OwnerUserID, -quota)
		if err != nil {
			return err
		}
		row.UserBefore, row.UserAfter, err = ApplyUserWalletDeltaTx(tx, userID, quota)
		if err != nil {
			return err
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.funds.transfer", "user", fmt.Sprint(userID), fmt.Sprintf("Quota %d", quota))
	})
	if err == nil && !replay {
		SyncCommittedUserWalletDelta(actorID, -quota, ref)
		SyncCommittedUserWalletDelta(userID, quota, ref)
	}
	return &row, replay, err
}

// CreditSubsiteCommissionTx is called with validated settlement facts in the
// transaction which records the settlement's durable reference. It never charges
// the user's wallet a second time and never trusts client-supplied pricing.
func CreditSubsiteCommissionTx(tx *gorm.DB, siteID, userID int, ref, source, route string, billed, cost int) (bool, error) {
	return creditSubsiteCommissionTx(tx, siteID, userID, ref, source, route, billed, cost, nil)
}

func CreditSubsiteCommissionSnapshotTx(tx *gorm.DB, snapshot *SubsiteBillingSnapshot, ref string, billed, cost int) (bool, error) {
	if snapshot == nil || snapshot.SiteID <= 0 || snapshot.UserID <= 0 || snapshot.CommissionFreezeDays < 0 || snapshot.CommissionFreezeDays > 365 {
		return false, ErrSubsiteInvalid
	}
	return creditSubsiteCommissionTx(tx, snapshot.SiteID, snapshot.UserID, ref, "usage", snapshot.Group, billed, cost, &snapshot.CommissionFreezeDays)
}

// SettleSubsiteCommissionSnapshotTx records the latest cumulative settlement in
// the caller's funding transaction. A failed task settles to zero; a retry with
// identical facts is a no-op. Price changes after dispatch cannot change this
// request's immutable billing receipt.
func SettleSubsiteCommissionSnapshotTx(tx *gorm.DB, snapshot *SubsiteBillingSnapshot, ref string, billed, cost int) (bool, error) {
	if tx == nil || snapshot == nil || snapshot.SiteID <= 0 || snapshot.UserID <= 0 || snapshot.CommissionFreezeDays < 0 || snapshot.CommissionFreezeDays > 365 || !subsiteReferenceValid(ref) || billed < 0 || billed > common.MaxWalletQuota || cost < 0 || cost > billed {
		return false, ErrSubsiteInvalid
	}
	encoded, err := common.Marshal(snapshot)
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(encoded)
	digest := hex.EncodeToString(sum[:])
	var site Subsite
	if err := lockForUpdate(tx).First(&site, snapshot.SiteID).Error; err != nil {
		return false, err
	}
	var row SubsiteCommissionLedger
	err = lockForUpdate(tx).Where("subsite_id = ? AND reference = ?", snapshot.SiteID, ref).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		created, err := CreditSubsiteCommissionSnapshotTx(tx, snapshot, ref, billed, cost)
		if err != nil || !created {
			return created, err
		}
		return true, tx.Model(&SubsiteCommissionLedger{}).Where("subsite_id = ? AND reference = ?", snapshot.SiteID, ref).Update("billing_digest", digest).Error
	}
	if err != nil {
		return false, err
	}
	if row.BillingDigest != digest || row.UserID != snapshot.UserID || row.Route != snapshot.Group || row.SourceType != "usage" {
		return false, ErrSubsiteConflict
	}
	if row.BilledQuota == billed && row.PlatformCost == cost {
		return false, nil
	}
	current := row.SpreadQuota - row.ReversedQuota
	delta := billed - cost - current
	if delta < 0 {
		if err := ReverseSubsiteCommissionTx(tx, snapshot.SiteID, ref, row.ReversedQuota-delta); err != nil {
			return false, err
		}
	} else if delta > 0 {
		wallet, err := lockSubsiteWallet(tx, snapshot.SiteID)
		if err != nil {
			return false, err
		}
		if delta > common.MaxWalletQuota-row.SpreadQuota || delta > common.MaxWalletQuota-wallet.TotalEarned {
			return false, ErrWalletQuotaLimitExceeded
		}
		offset := min(wallet.DebtBalance, delta)
		net := delta - offset
		bucket, balance := "frozen_commission", wallet.FrozenCommission
		if row.Status == "available" {
			bucket, balance = "available_commission", wallet.AvailableCommission
		}
		if net > common.MaxWalletQuota-balance {
			return false, ErrWalletQuotaLimitExceeded
		}
		if err := tx.Model(wallet).Updates(map[string]any{bucket: balance + net, "debt_balance": wallet.DebtBalance - offset, "total_earned": wallet.TotalEarned + delta}).Error; err != nil {
			return false, err
		}
		if err := tx.Model(&row).Updates(map[string]any{"spread_quota": row.SpreadQuota + delta, "debt_offset": row.DebtOffset + offset}).Error; err != nil {
			return false, err
		}
	}
	return true, tx.Model(&row).Updates(map[string]any{"billed_quota": billed, "platform_cost": cost}).Error
}

func creditSubsiteCommissionTx(tx *gorm.DB, siteID, userID int, ref, source, route string, billed, cost int, frozenDays *int) (bool, error) {
	if tx == nil || !subsiteReferenceValid(ref) || billed < 0 || cost < 0 || billed > common.MaxWalletQuota || cost > billed || (source != "usage" && source != "recharge") {
		return false, ErrSubsiteInvalid
	}
	var site Subsite
	if err := lockForUpdate(tx).First(&site, siteID).Error; err != nil {
		return false, err
	}
	if frozenDays == nil {
		if _, err := RequireSubsiteUser(tx, siteID, userID); err != nil {
			return false, err
		}
	}
	var existing SubsiteCommissionLedger
	err := tx.Where("subsite_id = ? AND reference = ?", siteID, ref).First(&existing).Error
	if err == nil {
		if existing.BilledQuota != billed || existing.PlatformCost != cost || existing.UserID != userID || existing.Route != route || existing.SourceType != source {
			return false, ErrSubsiteConflict
		}
		return false, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}
	spread := billed - cost
	freeze := site.CommissionFreezeDays
	if frozenDays != nil {
		freeze = *frozenDays
	}
	wallet, err := lockSubsiteWallet(tx, siteID)
	if err != nil {
		return false, err
	}
	if spread > common.MaxWalletQuota-wallet.TotalEarned {
		return false, ErrWalletQuotaLimitExceeded
	}
	offset := min(wallet.DebtBalance, spread)
	net := spread - offset
	if net > common.MaxWalletQuota-wallet.FrozenCommission {
		return false, ErrWalletQuotaLimitExceeded
	}
	row := SubsiteCommissionLedger{SubsiteID: siteID, Reference: ref, SourceType: source, UserID: userID, Route: route, BilledQuota: billed, PlatformCost: cost, SpreadQuota: spread, DebtOffset: offset, Status: "frozen", ThawAt: time.Now().UTC().AddDate(0, 0, freeze)}
	if err := tx.Create(&row).Error; err != nil {
		return false, err
	}
	if err := tx.Model(wallet).Updates(map[string]any{"frozen_commission": wallet.FrozenCommission + net, "total_earned": wallet.TotalEarned + spread, "debt_balance": wallet.DebtBalance - offset}).Error; err != nil {
		return false, err
	}
	return true, nil
}

func ThawSubsiteCommission(ctx context.Context, siteID int, now time.Time) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var site Subsite
		if err := lockForUpdate(tx).First(&site, siteID).Error; err != nil {
			return err
		}
		return thawSubsiteCommissionTx(tx, siteID, now)
	})
}

func thawSubsiteCommissionTx(tx *gorm.DB, siteID int, now time.Time) error {
	wallet, err := lockSubsiteWallet(tx, siteID)
	if err != nil {
		return err
	}
	var rows []SubsiteCommissionLedger
	if err := lockForUpdate(tx).Where("subsite_id = ? AND status = ? AND thaw_at <= ?", siteID, "frozen", now).Order("id").Limit(500).Find(&rows).Error; err != nil {
		return err
	}
	frozen, available := wallet.FrozenCommission, wallet.AvailableCommission
	for _, row := range rows {
		net := row.SpreadQuota - row.ReversedQuota - row.DebtOffset
		if net < 0 || net > frozen || net > common.MaxWalletQuota-available {
			return ErrWalletQuotaLimitExceeded
		}
		frozen -= net
		available += net
		if err := tx.Model(&row).Update("status", "available").Error; err != nil {
			return err
		}
	}
	return tx.Model(wallet).Updates(map[string]any{"frozen_commission": frozen, "available_commission": available}).Error
}

func ListMatureSubsiteCommissionSites(ctx context.Context, after int, now time.Time) ([]int, error) {
	var sites []int
	err := DB.WithContext(ctx).Model(&SubsiteCommissionLedger{}).
		Where("subsite_id > ? AND status = ? AND thaw_at <= ?", after, "frozen", now).
		Distinct("subsite_id").Order("subsite_id").Limit(100).Pluck("subsite_id", &sites).Error
	return sites, err
}

func TransferSubsiteCommission(ctx context.Context, siteID, actorID, quota int, ref string) (*SubsiteFundTransfer, bool, error) {
	if quota <= 0 || quota > common.MaxWalletQuota || !subsiteReferenceValid(ref) {
		return nil, false, ErrSubsiteInvalid
	}
	var row SubsiteFundTransfer
	replay := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		site, err := requireSubsiteActor(tx, siteID, actorID, false, true)
		if err != nil {
			return err
		}
		err = tx.Where("subsite_id = ? AND reference = ?", siteID, ref).First(&row).Error
		if err == nil {
			if row.Kind != "commission" || row.Quota != quota {
				return ErrSubsiteConflict
			}
			replay = true
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := thawSubsiteCommissionTx(tx, siteID, time.Now().UTC()); err != nil {
			return err
		}
		wallet, err := lockSubsiteWallet(tx, siteID)
		if err != nil {
			return err
		}
		if wallet.DebtBalance != 0 || quota > wallet.AvailableCommission {
			return ErrWalletInsufficient
		}
		if quota > common.MaxWalletQuota-wallet.TotalWithdrawn {
			return ErrWalletQuotaLimitExceeded
		}
		row = SubsiteFundTransfer{SubsiteID: siteID, Reference: ref, Kind: "commission", Quota: quota, UserID: actorID}
		row.OwnerBefore, row.OwnerAfter, err = ApplyUserWalletDeltaTx(tx, site.OwnerUserID, quota)
		if err != nil {
			return err
		}
		if err := tx.Model(wallet).Updates(map[string]any{"available_commission": wallet.AvailableCommission - quota, "total_withdrawn": wallet.TotalWithdrawn + quota}).Error; err != nil {
			return err
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.commission.transfer", "subsite", fmt.Sprint(siteID), fmt.Sprintf("Quota %d", quota))
	})
	if err == nil && !replay {
		SyncCommittedUserWalletDelta(actorID, quota, ref)
	}
	return &row, replay, err
}

// ReverseSubsiteCommissionTx reverses a cumulative amount, so webhook retries
// and partial refunds never reverse the same commission twice. Already paid
// commission becomes tenant debt, offset by future earnings.
func ReverseSubsiteCommissionTx(tx *gorm.DB, siteID int, ref string, cumulative int) error {
	if cumulative < 0 || cumulative > common.MaxWalletQuota {
		return ErrSubsiteInvalid
	}
	var site Subsite
	if err := lockForUpdate(tx).First(&site, siteID).Error; err != nil {
		return err
	}
	var row SubsiteCommissionLedger
	if err := lockForUpdate(tx).Where("subsite_id = ? AND reference = ?", siteID, ref).First(&row).Error; err != nil {
		return err
	}
	if cumulative < row.ReversedQuota || cumulative > row.SpreadQuota {
		return ErrSubsiteConflict
	}
	delta := cumulative - row.ReversedQuota
	if delta == 0 {
		return nil
	}
	wallet, err := lockSubsiteWallet(tx, siteID)
	if err != nil {
		return err
	}
	// Undo the debt offset allocated to the reversed portion before recovering
	// cash liabilities. An offset is tracked per settlement, not recomputed.
	offsetUndo := min(delta, row.DebtOffset)
	row.DebtOffset -= offsetUndo
	delta -= offsetUndo
	if offsetUndo > common.MaxWalletQuota-wallet.DebtBalance {
		return ErrWalletQuotaLimitExceeded
	}
	wallet.DebtBalance += offsetUndo
	if row.Status == "frozen" {
		take := min(delta, wallet.FrozenCommission)
		wallet.FrozenCommission -= take
		delta -= take
	} else {
		take := min(delta, wallet.AvailableCommission)
		wallet.AvailableCommission -= take
		delta -= take
	}
	if delta > common.MaxWalletQuota-wallet.DebtBalance {
		return ErrWalletQuotaLimitExceeded
	}
	wallet.DebtBalance += delta
	if err := tx.Model(wallet).Updates(map[string]any{"frozen_commission": wallet.FrozenCommission, "available_commission": wallet.AvailableCommission, "debt_balance": wallet.DebtBalance}).Error; err != nil {
		return err
	}
	return tx.Model(&row).Updates(map[string]any{"reversed_quota": cumulative, "debt_offset": row.DebtOffset}).Error
}

func HashSubsiteRedeemCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func IssueSubsiteRedeemCodes(ctx context.Context, siteID, actorID, quota int, expires time.Time, ref string, codes []string) ([]SubsiteRedeemCode, bool, error) {
	return issueSubsiteRedeemCodes(ctx, siteID, actorID, quota, expires, ref, codes, "balance")
}

func IssueSubsiteBonusCodes(ctx context.Context, siteID, actorID, quota int, expires time.Time, ref string, codes []string) ([]SubsiteRedeemCode, bool, error) {
	return issueSubsiteRedeemCodes(ctx, siteID, actorID, quota, expires, ref, codes, "bonus")
}

func issueSubsiteRedeemCodes(ctx context.Context, siteID, actorID, quota int, expires time.Time, ref string, codes []string, kind string) ([]SubsiteRedeemCode, bool, error) {
	if quota <= 0 || quota > common.MaxWalletQuota || len(codes) == 0 || len(codes) > 100 || len(codes) > common.MaxWalletQuota/quota || !subsiteReferenceValid(ref) || !expires.After(time.Now().UTC()) || expires.After(time.Now().UTC().AddDate(1, 0, 0)) {
		return nil, false, ErrSubsiteInvalid
	}
	total := quota * len(codes)
	issueKind := "redeem_issue"
	if kind == "bonus" {
		issueKind = "bonus_issue"
	}
	rows := make([]SubsiteRedeemCode, 0, len(codes))
	replay := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		site, err := requireSubsiteActor(tx, siteID, actorID, false, true)
		if err != nil {
			return err
		}
		var issue SubsiteFundTransfer
		err = tx.Where("subsite_id = ? AND reference = ?", siteID, ref).First(&issue).Error
		if err == nil {
			if issue.Kind != issueKind || issue.Quota != total {
				return ErrSubsiteConflict
			}
			if err := tx.Where("subsite_id = ? AND batch_reference = ?", siteID, ref).Order("id").Find(&rows).Error; err != nil {
				return err
			}
			if len(rows) != len(codes) || rows[0].Kind != kind || rows[0].Quota != quota || rows[0].ExpiresAt.Unix() != expires.Unix() {
				return ErrSubsiteConflict
			}
			replay = true
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		issue = SubsiteFundTransfer{SubsiteID: siteID, Reference: ref, Kind: issueKind, Quota: total}
		if kind == "balance" {
			issue.OwnerBefore, issue.OwnerAfter, err = ApplyUserWalletDeltaTx(tx, site.OwnerUserID, -total)
			if err != nil {
				return err
			}
		}
		for _, code := range codes {
			if len(code) < 32 || len(code) > 100 {
				return ErrSubsiteInvalid
			}
			row := SubsiteRedeemCode{SubsiteID: siteID, BatchReference: ref, CodeHash: HashSubsiteRedeemCode(code), Hint: code[len(code)-8:], Kind: kind, Quota: quota, Status: "unused", ExpiresAt: expires}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			rows = append(rows, row)
		}
		if err := tx.Create(&issue).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.redeem.issue", "subsite", fmt.Sprint(siteID), fmt.Sprintf("Count %d quota %d", len(codes), total))
	})
	if err == nil && !replay && kind == "balance" {
		SyncCommittedUserWalletDelta(actorID, -total, "subsite.redeem.issue")
	}
	return rows, replay, err
}

func RedeemSubsiteCode(ctx context.Context, siteID, userID int, code string) (int, bool, error) {
	quota, _, replay, err := RedeemSubsiteCodeWithKind(ctx, siteID, userID, code)
	return quota, replay, err
}

func RedeemSubsiteCodeWithKind(ctx context.Context, siteID, userID int, code string) (int, string, bool, error) {
	var row SubsiteRedeemCode
	replay := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var site Subsite
		if err := lockForUpdate(tx).Where("id = ? AND status = ?", siteID, SubsiteActive).First(&site).Error; err != nil {
			return ErrSubsiteInactive
		}
		if _, err := RequireSubsiteUser(tx, siteID, userID); err != nil {
			return err
		}
		if err := lockForUpdate(tx).Where("subsite_id = ? AND code_hash = ?", siteID, HashSubsiteRedeemCode(code)).First(&row).Error; err != nil {
			return ErrSubsiteInvalid
		}
		if row.Status == "used" && row.UsedBy == userID {
			replay = true
			return nil
		}
		if row.Status != "unused" || !row.ExpiresAt.After(time.Now().UTC()) {
			return ErrSubsiteInvalid
		}
		switch row.Kind {
		case "balance":
			if _, _, err := ApplyUserWalletDeltaTx(tx, userID, row.Quota); err != nil {
				return err
			}
		case "bonus":
			if _, _, _, err := AdjustSubsiteBonusTx(tx, siteID, userID, fmt.Sprintf("code-%d", row.ID), "redeem", row.Quota); err != nil {
				return err
			}
		default:
			return ErrSubsiteInvalid
		}
		now := time.Now().UTC()
		if err := tx.Model(&row).Updates(map[string]any{"status": "used", "used_by": userID, "used_at": now}).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, userID, "subsite.redeem.use", "code", fmt.Sprint(row.ID), fmt.Sprintf("Quota %d", row.Quota))
	})
	if err == nil && !replay && row.Kind == "balance" {
		SyncCommittedUserWalletDelta(userID, row.Quota, "subsite.redeem.use")
	}
	return row.Quota, row.Kind, replay, err
}

func RevokeSubsiteRedeemCode(ctx context.Context, siteID, actorID, codeID int) (int, bool, error) {
	var row SubsiteRedeemCode
	replay := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		site, err := requireSubsiteActor(tx, siteID, actorID, false, true)
		if err != nil {
			return err
		}
		if err := lockForUpdate(tx).Where("id = ? AND subsite_id = ?", codeID, siteID).First(&row).Error; err != nil {
			return err
		}
		if row.Status == "revoked" {
			replay = true
			return nil
		}
		if row.Status != "unused" {
			return ErrSubsiteConflict
		}
		if row.Kind == "balance" {
			if _, _, err := ApplyUserWalletDeltaTx(tx, site.OwnerUserID, row.Quota); err != nil {
				return err
			}
		} else if row.Kind != "bonus" {
			return ErrSubsiteInvalid
		}
		if err := tx.Model(&row).Update("status", "revoked").Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.redeem.revoke", "code", fmt.Sprint(codeID), fmt.Sprintf("Quota %d", row.Quota))
	})
	if err == nil && !replay && row.Kind == "balance" {
		SyncCommittedUserWalletDelta(actorID, row.Quota, "subsite.redeem.revoke")
	}
	refunded := 0
	if row.Kind == "balance" {
		refunded = row.Quota
	}
	return refunded, replay, err
}

func ClawbackSubsiteBonus(ctx context.Context, siteID, actorID, userID, quota int, ref string) (bool, error) {
	if quota <= 0 || quota > common.MaxWalletQuota || !subsiteReferenceValid(ref) {
		return false, ErrSubsiteInvalid
	}
	var replay bool
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, true); err != nil {
			return err
		}
		_, _, duplicate, err := AdjustSubsiteBonusTx(tx, siteID, userID, ref, "clawback", -quota)
		if err != nil {
			return err
		}
		replay = duplicate
		if duplicate {
			return nil
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.bonus.clawback", "user", fmt.Sprint(userID), fmt.Sprintf("Non-cash quota %d", quota))
	})
	return replay, err
}
