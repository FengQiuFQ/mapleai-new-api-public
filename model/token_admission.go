package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TokenAdmissionPolicy uses quota units for settled spend and never estimates
// cost from token counts or asynchronously written usage logs. Zero disables a limit.
type TokenAdmissionPolicy struct {
	ConcurrencyLimit       int    `json:"concurrency_limit" gorm:"not null;default:0"`
	QueueMaxWaiting        int    `json:"queue_max_waiting" gorm:"not null;default:0"`
	QueueTimeoutSeconds    int    `json:"queue_timeout_seconds" gorm:"not null;default:0"`
	RequestsPerMinute      int    `json:"requests_per_minute" gorm:"not null;default:0"`
	Quota5h                int64  `json:"quota_5h" gorm:"not null;default:0"`
	Quota1d                int64  `json:"quota_1d" gorm:"not null;default:0"`
	Quota7d                int64  `json:"quota_7d" gorm:"not null;default:0"`
	IPBlacklist            string `json:"ip_blacklist" gorm:"type:text"`
	AutoBlockDatacenterIPs bool   `json:"auto_block_datacenter_ips" gorm:"not null;default:false"`
}

var (
	ErrTokenAdmissionPolicy    = errors.New("invalid API key admission policy")
	ErrTokenAdmissionBusy      = errors.New("API key concurrency limit reached")
	ErrTokenAdmissionQueueFull = errors.New("API key wait queue is full")
	ErrTokenAdmissionTimeout   = errors.New("timed out waiting for API key capacity")
	ErrTokenAdmissionChanged   = errors.New("API key permissions changed while waiting")
	ErrTokenAdmissionRate      = errors.New("API key rolling request limit reached")
	ErrTokenAdmissionQuota     = errors.New("API key rolling spending limit reached")
	ErrTokenAdmissionIP        = errors.New("client IP is blocked for this API key")
	ErrTokenAdmissionLost      = errors.New("API key concurrency lease was lost")
)

func NormalizeTokenAdmissionPolicy(policy *TokenAdmissionPolicy) error {
	if policy == nil || policy.ConcurrencyLimit < 0 || policy.ConcurrencyLimit > 1000 || policy.QueueMaxWaiting < 0 || policy.QueueMaxWaiting > 1000 || policy.QueueTimeoutSeconds < 0 || policy.QueueTimeoutSeconds > 300 || policy.RequestsPerMinute < 0 || policy.RequestsPerMinute > 1000000 {
		return ErrTokenAdmissionPolicy
	}
	for _, quota := range []int64{policy.Quota5h, policy.Quota1d, policy.Quota7d} {
		if quota < 0 || quota > int64(common.MaxWalletQuota) {
			return ErrTokenAdmissionPolicy
		}
	}
	if policy.QueueMaxWaiting == 0 {
		policy.QueueTimeoutSeconds = 0
	}
	if policy.QueueMaxWaiting > 0 && (policy.ConcurrencyLimit == 0 || policy.QueueTimeoutSeconds == 0) {
		return ErrTokenAdmissionPolicy
	}
	if len(policy.IPBlacklist) > 65536 {
		return ErrTokenAdmissionPolicy
	}
	entries := strings.FieldsFunc(policy.IPBlacklist, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' })
	if len(entries) > 2048 {
		return ErrTokenAdmissionPolicy
	}
	seen := map[string]bool{}
	normalized := make([]string, 0, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(entry); err == nil {
			entry = prefix.Masked().String()
		} else if addr, err := netip.ParseAddr(entry); err == nil && addr.Zone() == "" {
			entry = addr.Unmap().String()
		} else {
			return ErrTokenAdmissionPolicy
		}
		if !seen[entry] {
			seen[entry] = true
			normalized = append(normalized, entry)
		}
	}
	policy.IPBlacklist = strings.Join(normalized, "\n")
	return nil
}

func (policy TokenAdmissionPolicy) HasExecutionLimits() bool {
	return policy.ConcurrencyLimit > 0 || policy.RequestsPerMinute > 0 || policy.Quota5h > 0 || policy.Quota1d > 0 || policy.Quota7d > 0
}

func (policy TokenAdmissionPolicy) CheckClientIP(value string) error {
	if policy.IPBlacklist == "" {
		return nil
	}
	addr, err := netip.ParseAddr(value)
	if err != nil || addr.Zone() != "" {
		return ErrTokenAdmissionIP
	}
	addr = addr.Unmap()
	for _, entry := range strings.Split(policy.IPBlacklist, "\n") {
		if prefix, err := netip.ParsePrefix(entry); err == nil && prefix.Contains(addr) {
			return ErrTokenAdmissionIP
		}
		if blocked, err := netip.ParseAddr(entry); err == nil && blocked.Unmap() == addr {
			return ErrTokenAdmissionIP
		}
	}
	return nil
}

// Lease rows are independent of Redis. All mutations lock the owning Token, so
// a fleet using any supported main database shares one admission authority.
type TokenAdmissionLease struct {
	AttemptID  string `gorm:"type:varchar(64);primaryKey"`
	TokenID    int    `gorm:"not null;index:idx_token_admission_lease,priority:1"`
	State      string `gorm:"type:varchar(16);not null"`
	CreatedAt  int64  `gorm:"not null"`
	ExpiresAt  int64  `gorm:"not null;index:idx_token_admission_lease,priority:2"`
	DeadlineAt int64  `gorm:"not null"`
}

type TokenAdmissionRequest struct {
	AttemptID string `gorm:"type:varchar(64);primaryKey"`
	TokenID   int    `gorm:"not null;index:idx_token_admission_requests,priority:1"`
	CreatedAt int64  `gorm:"not null;index:idx_token_admission_requests,priority:2"`
}

// Charge IDs are stable hashes of a financial receipt, not request payloads.
// They are retained for replay deduplication even after the seven-day window.
type TokenAdmissionCharge struct {
	ID        string `gorm:"type:varchar(64);primaryKey"`
	TokenID   int    `gorm:"not null;index:idx_token_admission_charges,priority:1"`
	Quota     int64  `gorm:"not null"`
	CreatedAt int64  `gorm:"not null;index:idx_token_admission_charges,priority:2"`
}

func TokenAdmissionMigrationModels() []any {
	return []any{&TokenAdmissionLease{}, &TokenAdmissionRequest{}, &TokenAdmissionCharge{}, &TokenAdmissionClientIP{}, &TokenAdmissionWorkerLease{}}
}

// RecordTokenAdmissionCharge is called in the same transaction as actual
// settlement. Reservations are excluded; refunds have a negative delta.
func RecordTokenAdmissionCharge(tx *gorm.DB, tokenID int, delta int64, refID string) error {
	if tokenID <= 0 || delta == 0 {
		return nil
	}
	if tx == nil {
		return ErrTokenAdmissionPolicy
	}
	now, err := tokenAdmissionNowTx(tx)
	if err != nil {
		return err
	}
	return RecordTokenAdmissionChargeAt(tx, tokenID, delta, refID, now)
}

// RecordTokenAdmissionChargeAt also permits importing authoritative historical
// receipts without presenting delayed usage logs as accounting evidence.
func RecordTokenAdmissionChargeAt(tx *gorm.DB, tokenID int, delta int64, refID string, at int64) error {
	if tokenID <= 0 || delta == 0 {
		return nil
	}
	if tx == nil || strings.TrimSpace(refID) == "" || len(refID) > 512 || at <= 0 || delta > int64(common.MaxWalletQuota) || delta < -int64(common.MaxWalletQuota) {
		return ErrTokenAdmissionPolicy
	}
	hash := sha256.Sum256([]byte(fmt.Sprintf("token-charge:%d:%s", tokenID, refID)))
	row := TokenAdmissionCharge{ID: hex.EncodeToString(hash[:]), TokenID: tokenID, Quota: delta, CreatedAt: at}
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return nil
	}
	var existing TokenAdmissionCharge
	if err := tx.First(&existing, "id = ?", row.ID).Error; err != nil {
		return err
	}
	if existing.TokenID != tokenID || existing.Quota != delta {
		return ErrTokenAdmissionChanged
	}
	return nil
}

func tokenAdmissionCheckBudget(tx *gorm.DB, tokenID int, policy TokenAdmissionPolicy, now int64) error {
	if policy.RequestsPerMinute > 0 {
		var count int64
		if err := tx.Model(&TokenAdmissionRequest{}).Where("token_id = ? AND created_at > ?", tokenID, now-60000).Count(&count).Error; err != nil {
			return err
		}
		if count >= int64(policy.RequestsPerMinute) {
			return ErrTokenAdmissionRate
		}
	}
	for _, window := range []struct{ quota, milliseconds int64 }{{policy.Quota5h, (5 * time.Hour).Milliseconds()}, {policy.Quota1d, (24 * time.Hour).Milliseconds()}, {policy.Quota7d, (7 * 24 * time.Hour).Milliseconds()}} {
		if window.quota == 0 {
			continue
		}
		var used int64
		if err := tx.Model(&TokenAdmissionCharge{}).Select("COALESCE(SUM(quota), 0)").Where("token_id = ? AND created_at > ? AND created_at <= ?", tokenID, now-window.milliseconds, now).Scan(&used).Error; err != nil {
			return err
		}
		if used >= window.quota {
			return ErrTokenAdmissionQuota
		}
	}
	return nil
}

func tokenAdmissionDB(ctx context.Context) *gorm.DB { return DB.WithContext(ctx) }

func tokenAdmissionNowTx(tx *gorm.DB) (int64, error) {
	var now int64
	var query string
	switch tx.Dialector.Name() {
	case "sqlite":
		query = "SELECT CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER)"
	case "postgres":
		query = "SELECT CAST(EXTRACT(EPOCH FROM clock_timestamp()) * 1000 AS BIGINT)"
	case "mysql":
		query = "SELECT CAST(UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3)) * 1000 AS SIGNED)"
	default:
		return 0, errors.New("unsupported admission database")
	}
	if err := tx.Raw(query).Scan(&now).Error; err != nil {
		return 0, err
	}
	if now <= 0 {
		return 0, errors.New("invalid admission database timestamp")
	}
	return now, nil
}
