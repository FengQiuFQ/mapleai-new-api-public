package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type BatchUpdateReceipt struct {
	ID          string `gorm:"primaryKey;type:varchar(36)"`
	PayloadHash string `gorm:"type:varchar(64);not null"`
	Payload     string `gorm:"type:text;not null"`
	CreatedAt   int64
	AppliedAt   int64 `gorm:"index"`
}

func BatchUpdateReceiptMigrationModels() []any { return []any{&BatchUpdateReceipt{}} }

var batchFlushMu sync.Mutex
var pendingBatchUpdate *BatchUpdateReceipt
var ErrBatchUpdateConflict = errors.New("batch update receipt conflicts with its immutable payload")

// detachBatchUpdate is called under batchFlushMu. A stage failure keeps this
// exact ID and payload in pendingBatchUpdate, including an unknown commit.
func detachBatchUpdate() (*BatchUpdateReceipt, error) {
	stores := make([]map[int]int, BatchUpdateTypeCount)
	hasData := false
	for i := range BatchUpdateTypeCount {
		batchUpdateLocks[i].Lock()
		stores[i] = batchUpdateStores[i]
		batchUpdateStores[i] = make(map[int]int)
		batchUpdateLocks[i].Unlock()
		hasData = hasData || len(stores[i]) > 0
	}
	if !hasData {
		return nil, nil
	}
	payload, err := common.Marshal(stores)
	if err != nil {
		// Integer-keyed integer maps are JSON-safe. Keep the records even if the
		// configured encoder returns an error.
		for i, values := range stores {
			for id, value := range values {
				addNewRecord(i, id, value)
			}
		}
		return nil, err
	}
	hash := sha256.Sum256(payload)
	return &BatchUpdateReceipt{ID: uuid.NewString(), PayloadHash: hex.EncodeToString(hash[:]), Payload: string(payload), CreatedAt: time.Now().Unix()}, nil
}

func stageBatchUpdate(ctx context.Context, row *BatchUpdateReceipt) error {
	if err := DB.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoNothing: true}).Create(row).Error; err != nil {
		return err
	}
	var stored BatchUpdateReceipt
	if err := DB.WithContext(ctx).First(&stored, "id = ?", row.ID).Error; err != nil {
		return err
	}
	if stored.PayloadHash != row.PayloadHash || stored.Payload != row.Payload {
		return ErrBatchUpdateConflict
	}
	return nil
}

func applyBatchUpdate(ctx context.Context, id string) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row BatchUpdateReceipt
		if err := lockForUpdate(tx).First(&row, "id = ?", id).Error; err != nil {
			return err
		}
		if row.AppliedAt != 0 {
			return nil
		}
		hash := sha256.Sum256([]byte(row.Payload))
		var stores []map[int]int
		if hex.EncodeToString(hash[:]) != row.PayloadHash || common.Unmarshal([]byte(row.Payload), &stores) != nil || len(stores) != BatchUpdateTypeCount {
			return ErrBatchUpdateConflict
		}
		for id, quota := range stores[BatchUpdateTypeChannelUsedQuota] {
			if err := tx.Model(&Channel{}).Where("id = ?", id).Update("used_quota", gorm.Expr("used_quota + ?", quota)).Error; err != nil {
				return err
			}
		}
		users := make(map[int]struct{}, len(stores[BatchUpdateTypeUsedQuota])+len(stores[BatchUpdateTypeRequestCount]))
		for id := range stores[BatchUpdateTypeUsedQuota] {
			users[id] = struct{}{}
		}
		for id := range stores[BatchUpdateTypeRequestCount] {
			users[id] = struct{}{}
		}
		for id := range users {
			if err := tx.Model(&User{}).Where("id = ?", id).Updates(map[string]any{
				"used_quota":    gorm.Expr("used_quota + ?", stores[BatchUpdateTypeUsedQuota][id]),
				"request_count": gorm.Expr("request_count + ?", stores[BatchUpdateTypeRequestCount][id]),
			}).Error; err != nil {
				return err
			}
		}
		return tx.Model(&BatchUpdateReceipt{}).Where("id = ? AND applied_at = 0", row.ID).Update("applied_at", time.Now().Unix()).Error
	})
}

func flushBatchUpdates(ctx context.Context) error {
	ctx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return err
	}
	defer release()
	batchFlushMu.Lock()
	defer batchFlushMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	for {
		if pendingBatchUpdate == nil {
			pendingBatchUpdate, err = detachBatchUpdate()
			if err != nil {
				return err
			}
		}
		if pendingBatchUpdate != nil {
			if err := stageBatchUpdate(ctx, pendingBatchUpdate); err != nil {
				return err
			}
			// The payload is durable now. Recovery reads this row after a restart;
			// an apply response loss is settled by AppliedAt in the same transaction.
			pendingBatchUpdate = nil
		}
		var rows []BatchUpdateReceipt
		if err := DB.WithContext(ctx).Where("applied_at = 0").Order("created_at, id").Limit(100).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for _, row := range rows {
			if err := applyBatchUpdate(ctx, row.ID); err != nil {
				return err
			}
		}
	}
}
