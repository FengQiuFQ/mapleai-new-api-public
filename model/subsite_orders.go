package model

// Tenant order projections adapted from kiss-kedaya/sub2api
// 77003c18e57a67d0236a7d418f176df52feb1c98. The gateway retains its native
// payment sources; a kind-qualified key prevents unrelated IDs from colliding.

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type SubsiteOrderFilter struct {
	Kind   string
	Status string
	Search string
	UserID int
}

func (f SubsiteOrderFilter) valid() bool {
	return (f.Kind == "" || f.Kind == "topup" || f.Kind == "subscription" || f.Kind == "crypto" || f.Kind == "chain") && len(f.Status) <= 32 && len(f.Search) <= 128 && f.UserID >= 0
}

type SubsiteOrder struct {
	Key                   string `json:"key"`
	SourceKind            string `json:"source_kind"`
	SourceID              string `json:"source_id"`
	UserID                int    `json:"user_id"`
	Username              string `json:"username"`
	Status                string `json:"status"`
	CreatedAt             int64  `json:"created_at"`
	CompletedAt           int64  `json:"completed_at"`
	PaidAmount            string `json:"paid_amount"`
	Currency              string `json:"currency"`
	RefundedAmount        string `json:"refunded_amount"`
	AmountUnit            string `json:"amount_unit"`
	CurrencyExponent      int32  `json:"currency_exponent"`
	DisplayPaidAmount     string `json:"display_paid_amount"`
	DisplayRefundedAmount string `json:"display_refunded_amount"`
	CreditedQuota         int    `json:"credited_quota"`
	RemainingSeconds      int64  `json:"remaining_seconds"`
	RefundSupported       bool   `json:"refund_supported"`
	RefundAvailable       bool   `json:"refund_available"`
}

type subsiteOrderIndex struct {
	Kind        string
	NumericID   int
	ExternalID  string
	UserID      int
	Username    string
	Status      string
	CreatedAt   int64
	CompletedAt int64
}

func ParseSubsiteOrderKey(key string) (string, string, error) {
	kind, id, ok := strings.Cut(key, ":")
	if !ok || key != strings.TrimSpace(key) {
		return "", "", ErrSubsiteInvalid
	}
	if kind == "crypto" {
		if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
			return "", "", ErrSubsiteInvalid
		}
	} else {
		parsed, err := strconv.Atoi(id)
		if err != nil || parsed <= 0 || strconv.Itoa(parsed) != id || kind != "topup" && kind != "subscription" && kind != "chain" {
			return "", "", ErrSubsiteInvalid
		}
	}
	return kind, id, nil
}

func subsiteOrderQuery(tx *gorm.DB, siteID int) *gorm.DB {
	// User tenancy is immutable. Unscoped finance history includes soft-deleted
	// customers, but never main-site users, platform admins or another tenant.
	scoped := func(table, selection, kind string) *gorm.DB {
		return tx.Table(table+" AS o").Select(selection, kind).
			Joins("JOIN users AS u ON u.id = o.user_id").
			Where("u.subsite_id = ? AND u.role = ?", siteID, common.RoleCommonUser)
	}
	topup := scoped("top_ups", "? AS kind, o.id AS numeric_id, '' AS external_id, o.user_id, u.username, o.status, o.create_time AS created_at, o.complete_time AS completed_at", "topup").
		Where("NOT EXISTS (SELECT 1 FROM subscription_orders AS so WHERE so.trade_no = o.trade_no)")
	subscription := scoped("subscription_orders", "? AS kind, o.id AS numeric_id, '' AS external_id, o.user_id, u.username, o.status, o.create_time AS created_at, o.complete_time AS completed_at", "subscription")
	crypto := scoped("crypto_payment_orders", "? AS kind, 0 AS numeric_id, o.id AS external_id, o.user_id, u.username, o.status, o.created_at, o.completed_at", "crypto")
	chain := scoped("crypto_chain_deposits", "? AS kind, o.id AS numeric_id, '' AS external_id, o.user_id, u.username, o.state AS status, o.created_at, 0 AS completed_at", "chain")
	return tx.Table("(? UNION ALL ? UNION ALL ? UNION ALL ?) AS tenant_orders", topup, subscription, crypto, chain)
}

func projectSubsiteOrderTx(tx *gorm.DB, siteID int, index subsiteOrderIndex) (SubsiteOrder, error) {
	id := strconv.Itoa(index.NumericID)
	if index.Kind == "crypto" {
		id = index.ExternalID
	}
	row := SubsiteOrder{Key: index.Kind + ":" + id, SourceKind: index.Kind, SourceID: id, UserID: index.UserID, Username: index.Username, Status: index.Status, CreatedAt: index.CreatedAt, CompletedAt: index.CompletedAt}
	switch index.Kind {
	case "topup", "subscription":
		source, err := PaymentRefundSourceTx(tx, index.Kind, id)
		if err != nil {
			return row, err
		}
		if source.SubsiteID != siteID || source.UserID != index.UserID {
			return row, ErrSubsiteForbidden
		}
		row.PaidAmount, row.Currency, row.RefundedAmount = source.PaidAmount, source.Currency, source.RefundedAmount
		row.AmountUnit, row.CurrencyExponent = source.AmountUnit, source.CurrencyExponent
		row.DisplayPaidAmount, row.DisplayRefundedAmount = source.DisplayPaidAmount, source.DisplayRefundedAmount
		row.CreditedQuota, row.RemainingSeconds, row.RefundSupported = source.CreditedQuota, source.RemainingSeconds, source.RefundSupported
		var config PaymentRefundConfig
		if err := tx.First(&config, 1).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return row, err
		}
		row.RefundAvailable = source.RefundSupported && config.AllowSubsiteRefund && (source.Provider == PaymentProviderStripe && config.StripeEnabled || source.Provider == PaymentProviderEpay && config.EpayEnabled)
	case "crypto":
		var source CryptoPaymentOrder
		if err := tx.Select("id", "user_id", "status", "amount", "currency", "credit_quota").Where("id = ? AND user_id = ?", id, index.UserID).First(&source).Error; err != nil {
			return row, err
		}
		if source.Status == CryptoPaymentPaid || source.Status == CryptoPaymentCompleted {
			row.PaidAmount, row.Currency = source.Amount, source.Currency
			row.DisplayPaidAmount, row.AmountUnit = source.Amount, "major"
		}
		if source.Status == CryptoPaymentCompleted {
			row.CreditedQuota = source.CreditQuota
		}
	case "chain":
		var source CryptoChainDeposit
		if err := tx.Select("id", "user_id", "state", "credit_quota").Where("id = ? AND user_id = ?", index.NumericID, index.UserID).First(&source).Error; err != nil {
			return row, err
		}
		if source.State == "credited" {
			row.CreditedQuota = source.CreditQuota
		}
	default:
		return row, ErrSubsiteInvalid
	}
	return row, nil
}

func ListSubsiteOrders(ctx context.Context, siteID, actorID int, filter SubsiteOrderFilter, offset, limit int) ([]SubsiteOrder, int64, error) {
	rows := []SubsiteOrder{}
	var total int64
	if !filter.valid() {
		return rows, total, ErrSubsiteInvalid
	}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, false); err != nil {
			return err
		}
		query := subsiteOrderQuery(tx, siteID)
		if filter.Kind != "" {
			query = query.Where("kind = ?", filter.Kind)
		}
		if filter.Status != "" {
			query = query.Where("status = ?", filter.Status)
		}
		if filter.UserID > 0 {
			query = query.Where("user_id = ?", filter.UserID)
		}
		if filter.Search != "" {
			if kind, id, err := ParseSubsiteOrderKey(filter.Search); err == nil {
				query = query.Where("kind = ?", kind)
				if kind == "crypto" {
					query = query.Where("external_id = ?", id)
				} else {
					query = query.Where("numeric_id = ?", id)
				}
			} else {
				escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(filter.Search)
				query = query.Where("username LIKE ? ESCAPE '!'", "%"+escaped+"%")
			}
		}
		if err := query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
			return err
		}
		var indexes []subsiteOrderIndex
		if err := query.Order("created_at DESC, kind, numeric_id DESC, external_id").Offset(max(0, offset)).Limit(min(max(1, limit), 100)).Scan(&indexes).Error; err != nil {
			return err
		}
		for _, index := range indexes {
			row, err := projectSubsiteOrderTx(tx, siteID, index)
			if err != nil {
				return err
			}
			rows = append(rows, row)
		}
		return nil
	})
	return rows, total, err
}

func GetSubsiteOrder(ctx context.Context, siteID, actorID int, key string) (*SubsiteOrder, int, error) {
	kind, id, err := ParseSubsiteOrderKey(key)
	if err != nil {
		return nil, 0, err
	}
	var row SubsiteOrder
	var balance int
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, false); err != nil {
			return err
		}
		query := subsiteOrderQuery(tx, siteID).Where("kind = ?", kind)
		if kind == "crypto" {
			query = query.Where("external_id = ?", id)
		} else {
			query = query.Where("numeric_id = ?", id)
		}
		var index subsiteOrderIndex
		if err := query.Take(&index).Error; err != nil {
			return err
		}
		var err error
		row, err = projectSubsiteOrderTx(tx, siteID, index)
		if err != nil {
			return err
		}
		var user User
		if err := tx.Unscoped().Select("quota").Where("id = ? AND subsite_id = ?", row.UserID, siteID).First(&user).Error; err != nil {
			return err
		}
		balance = user.Quota
		return nil
	})
	return &row, balance, err
}
