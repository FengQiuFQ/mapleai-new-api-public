package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrUsageLogConflict = errors.New("usage log event conflicts with its immutable intent")
	ErrUsageLogBackend  = errors.New("usage log exactly-once delivery requires a transactional log database")
)

// The sink receipt is separate from legacy logs: historical request IDs are
// intentionally not made unique, and an event may have several log categories.
type UsageLogReceipt struct {
	EventKey    string `gorm:"primaryKey;type:varchar(64)"`
	PayloadHash string `gorm:"type:varchar(64);not null"`
	LogID       int
	CreatedAt   int64
}

type UsageLogOutbox struct {
	ID            int64  `gorm:"primaryKey"`
	EventKey      string `gorm:"type:varchar(64);uniqueIndex"`
	PayloadHash   string `gorm:"type:varchar(64);not null"`
	Payload       string `gorm:"type:text;not null"`
	Status        string `gorm:"type:varchar(16);index:idx_usage_outbox_ready,priority:1"`
	NextAttemptAt int64  `gorm:"index:idx_usage_outbox_ready,priority:2"`
	LeaseOwner    string `gorm:"type:varchar(64)"`
	LeaseUntil    int64
	Attempts      int
	CreatedAt     int64
	DeliveredAt   int64
	QuotaDataID   int `gorm:"not null;default:0;index"`
}

func UsageLogOutboxMigrationModels() []any  { return []any{&UsageLogOutbox{}} }
func UsageLogReceiptMigrationModels() []any { return []any{&UsageLogReceipt{}} }

func usageLogIdentity(eventKey string, log *Log) (string, string, []byte, error) {
	if log == nil || log.UserId <= 0 || log.CreatedAt <= 0 || log.Type != LogTypeConsume && log.Type != LogTypeRefund || strings.TrimSpace(eventKey) == "" || len(eventKey) > 512 {
		return "", "", nil, ErrUsageLogConflict
	}
	copy := *log
	copy.Id = 0
	copy.ChannelName = ""
	// SubsiteID is intentionally part of the immutable serialized intent even
	// though it is excluded from public Log JSON.
	payload, err := common.Marshal(struct {
		Log       Log                 `json:"log"`
		SubsiteID int                 `json:"subsite_id"`
		QuotaData *QuotaDataLogParams `json:"quota_data,omitempty"`
	}{Log: copy, SubsiteID: copy.SubsiteID, QuotaData: preparedQuotaData(&copy)})
	if err != nil {
		return "", "", nil, err
	}
	if len(payload) > 1<<20 {
		return "", "", nil, ErrUsageLogConflict
	}
	key := sha256.Sum256([]byte(eventKey))
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(key[:]), hex.EncodeToString(sum[:]), payload, nil
}

func decodeUsageLogIntent(payload []byte) (*Log, error) {
	var value struct {
		Log       Log                 `json:"log"`
		SubsiteID int                 `json:"subsite_id"`
		QuotaData *QuotaDataLogParams `json:"quota_data,omitempty"`
	}
	if err := common.Unmarshal(payload, &value); err != nil {
		return nil, err
	}
	value.Log.SubsiteID = value.SubsiteID
	value.Log.quotaData = value.QuotaData
	return &value.Log, nil
}

// EnqueueUsageLogWithTx must be called inside the same primary transaction as
// the corresponding financial effect. A rollback removes both the charge and
// its log intent; delivery can then be retried after process or network failure.
func EnqueueUsageLogWithTx(tx *gorm.DB, eventKey string, log *Log) error {
	key, hash, payload, err := usageLogIdentity(eventKey, log)
	if err != nil {
		return err
	}
	return tx.Transaction(func(tx *gorm.DB) error {
		row := UsageLogOutbox{EventKey: key, PayloadHash: hash, Payload: string(payload), Status: "pending", NextAttemptAt: time.Now().Unix(), CreatedAt: time.Now().Unix()}
		result := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "event_key"}}, DoNothing: true}).Create(&row)
		if result.Error != nil {
			return result.Error
		}
		var previous UsageLogOutbox
		if err := lockForUpdate(tx).Where("event_key = ?", key).First(&previous).Error; err != nil {
			return err
		}
		if previous.PayloadHash != hash {
			return ErrUsageLogConflict
		}
		return applyUsageQuotaDataTx(tx, &previous, log)
	})
}

// LogWriteOnce commits a receipt and its log in one LOG_DB transaction. A lost
// response can be retried without duplicating the log; a changed intent fails.
// Existing request-ID indexes and historic duplicate rows remain untouched.
func LogWriteOnce(ctx context.Context, eventKey string, log *Log) error {
	key, hash, payload, err := usageLogIdentity(eventKey, log)
	if err != nil {
		return err
	}
	return writeUsageLogOnce(ctx, key, hash, payload)
}

func writeUsageLogOnce(ctx context.Context, key, hash string, payload []byte) error {
	if LOG_DB == nil || LOG_DB.Dialector.Name() == "clickhouse" {
		return ErrUsageLogBackend
	}
	log, err := decodeUsageLogIntent(payload)
	if err != nil {
		return err
	}
	if !common.ClientMetadataLoggingEnabled {
		log.Ip = ""
	}
	return LOG_DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		receipt := UsageLogReceipt{EventKey: key, PayloadHash: hash, CreatedAt: time.Now().Unix()}
		result := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "event_key"}}, DoNothing: true}).Create(&receipt)
		if result.Error != nil {
			return result.Error
		}
		// MySQL clientFoundRows reports one affected row for duplicate no-op
		// inserts. The committed receipt, rather than that count, determines
		// whether this event has already produced its log.
		var previous UsageLogReceipt
		if err := lockForUpdate(tx).Where("event_key = ?", key).First(&previous).Error; err != nil {
			return err
		}
		if previous.PayloadHash != hash {
			return ErrUsageLogConflict
		}
		if previous.LogID > 0 {
			return nil
		}
		ensureLogRequestId(log)
		if err := tx.Create(log).Error; err != nil {
			return err
		}
		return tx.Model(&UsageLogReceipt{}).Where("event_key = ?", key).Update("log_id", log.Id).Error
	})
}

func DeliverUsageLogOutbox(ctx context.Context, owner string, limit int) (int, error) {
	if owner == "" || len(owner) > 64 || limit < 1 || limit > 100 {
		return 0, ErrUsageLogConflict
	}
	if LOG_DB == nil || LOG_DB.Dialector.Name() == "clickhouse" {
		return 0, ErrUsageLogBackend
	}
	now := time.Now().Unix()
	var ids []int64
	if err := DB.WithContext(ctx).Model(&UsageLogOutbox{}).Where("status = ? AND next_attempt_at <= ? AND lease_until <= ?", "pending", now, now).Order("id").Limit(limit).Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	delivered := 0
	var failures []error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return delivered, errors.Join(append(failures, err)...)
		}
		claim := DB.WithContext(ctx).Model(&UsageLogOutbox{}).Where("id = ? AND status = ? AND next_attempt_at <= ? AND lease_until <= ?", id, "pending", now, now).Updates(map[string]any{"lease_owner": owner, "lease_until": now + 60, "attempts": gorm.Expr("attempts + 1")})
		if claim.Error != nil {
			return delivered, claim.Error
		}
		if claim.RowsAffected != 1 {
			continue
		}
		var row UsageLogOutbox
		if err := DB.WithContext(ctx).Where("id = ? AND lease_owner = ?", id, owner).First(&row).Error; err != nil {
			return delivered, err
		}
		err := writeUsageLogOnce(ctx, row.EventKey, row.PayloadHash, []byte(row.Payload))
		if err != nil {
			status := "pending"
			if errors.Is(err, ErrUsageLogConflict) {
				status = "conflict"
			}
			retryErr := DB.WithContext(ctx).Model(&UsageLogOutbox{}).Where("id = ? AND lease_owner = ?", id, owner).Updates(map[string]any{"status": status, "next_attempt_at": time.Now().Unix() + min(int64(300), int64(row.Attempts)*5), "lease_owner": "", "lease_until": 0}).Error
			failures = append(failures, errors.Join(err, retryErr))
			continue
		}
		ack := DB.WithContext(ctx).Model(&UsageLogOutbox{}).Where("id = ? AND lease_owner = ? AND status = ?", id, owner, "pending").Updates(map[string]any{"status": "delivered", "delivered_at": time.Now().Unix(), "lease_owner": "", "lease_until": 0})
		if ack.Error != nil {
			return delivered, ack.Error
		}
		if ack.RowsAffected != 1 {
			return delivered, ErrUsageLogConflict
		}
		delivered++
	}
	return delivered, errors.Join(failures...)
}
