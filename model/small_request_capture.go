package model

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

type SmallCaptureText string

func (SmallCaptureText) GormDataType() string { return "text" }
func (SmallCaptureText) GormDBDataType(db *gorm.DB, _ *schema.Field) string {
	if db.Dialector.Name() == "mysql" {
		return "longtext"
	}
	return "text"
}

type SmallCaptureBytes []byte

func (SmallCaptureBytes) GormDataType() string { return "bytes" }
func (SmallCaptureBytes) GormDBDataType(db *gorm.DB, _ *schema.Field) string {
	switch db.Dialector.Name() {
	case "mysql":
		return "mediumblob"
	case "postgres":
		return "bytea"
	default:
		return "blob"
	}
}

type SmallRequestRecord struct {
	ID                int64  `gorm:"primaryKey"`
	Bucket            int64  `gorm:"uniqueIndex:idx_small_request_fingerprint,priority:1"`
	Fingerprint       string `gorm:"type:varchar(64);uniqueIndex:idx_small_request_fingerprint,priority:2"`
	FirstSeen         int64
	UserID            int64  `gorm:"index"`
	APIKeyID          int64  `gorm:"index"`
	Model             string `gorm:"type:varchar(128);index"`
	RequestHeaderHash string `gorm:"type:varchar(64)"`
	RequestBodyHash   string `gorm:"type:varchar(64)"`
	Data              SmallCaptureText
}
type SmallRequestBlob struct {
	ID         int64  `gorm:"primaryKey"`
	Bucket     int64  `gorm:"uniqueIndex:idx_small_capture_blob,priority:1"`
	UserID     int64  `gorm:"uniqueIndex:idx_small_capture_blob,priority:2"`
	Hash       string `gorm:"type:varchar(64);uniqueIndex:idx_small_capture_blob,priority:3"`
	Codec      string `gorm:"type:varchar(16)"`
	RawSize    int
	Payload    SmallCaptureBytes
	StoredSize int64
	Refs       int64
}
type SmallRequestResponse struct {
	ID          int64  `gorm:"primaryKey"`
	RecordID    int64  `gorm:"uniqueIndex:idx_small_capture_response,priority:1"`
	Fingerprint string `gorm:"type:varchar(64);uniqueIndex:idx_small_capture_response,priority:2"`
	FirstSeen   int64
	HeaderHash  string `gorm:"type:varchar(64)"`
	BodyHash    string `gorm:"type:varchar(64)"`
	Data        SmallCaptureText
}
type SmallRequestOccurrence struct {
	ID                  int64  `gorm:"primaryKey"`
	RecordID            int64  `gorm:"index:idx_small_capture_seen,priority:1"`
	SeenAt              int64  `gorm:"index:idx_small_capture_seen,priority:2;index"`
	RequestID           string `gorm:"type:varchar(128);index"`
	ResponseFingerprint string `gorm:"type:varchar(64)"`
	Status              int
	InputTokens         int
	OutputTokens        int
	CacheReadTokens     int
	CacheCreationTokens int
	ActualCost          string `gorm:"type:varchar(128)"`
	RawBytes            int64
}
type SmallRequestSkip struct {
	ID     int64  `gorm:"primaryKey"`
	Bucket int64  `gorm:"uniqueIndex:idx_small_capture_skip,priority:1"`
	Reason string `gorm:"type:varchar(32);uniqueIndex:idx_small_capture_skip,priority:2"`
	Count  int64
}
type SmallRequestState struct {
	ID          int `gorm:"primaryKey"`
	ClearedAt   int64
	StoredBytes int64
}

func SmallRequestMigrationModels() []any {
	return []any{&SmallRequestRecord{}, &SmallRequestBlob{}, &SmallRequestResponse{}, &SmallRequestOccurrence{}, &SmallRequestSkip{}, &SmallRequestState{}}
}

// A persisted global storage gate serializes quota, clear and reference changes
// across nodes. SQLite additionally serializes transactions within this process.
var smallRequestSQLiteLock sync.Mutex

type SmallRequestStore struct{ DB *gorm.DB }

var _ requestcapture.SmallStore = (*SmallRequestStore)(nil)

func (store *SmallRequestStore) Ready(ctx context.Context) bool {
	if store == nil || store.DB == nil {
		return false
	}
	for _, table := range SmallRequestMigrationModels() {
		if !store.DB.WithContext(ctx).Migrator().HasTable(table) {
			return false
		}
	}
	return true
}
func (store *SmallRequestStore) transaction(ctx context.Context, fn func(*gorm.DB, *SmallRequestState) error) error {
	if store == nil || store.DB == nil {
		return requestcapture.ErrDisabled
	}
	if store.DB.Dialector.Name() == "sqlite" {
		smallRequestSQLiteLock.Lock()
		defer smallRequestSQLiteLock.Unlock()
	}
	return store.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&SmallRequestState{ID: 1}).Error; err != nil {
			return err
		}
		var state SmallRequestState
		if err := lockForUpdate(tx).First(&state, 1).Error; err != nil {
			return err
		}
		if err := fn(tx, &state); err != nil {
			return err
		}
		return tx.Model(&SmallRequestState{}).Where("id = ?", 1).Updates(map[string]any{"cleared_at": state.ClearedAt, "stored_bytes": state.StoredBytes}).Error
	})
}
func (store *SmallRequestStore) blobRef(tx *gorm.DB, state *SmallRequestState, bucket, user int64, blob requestcapture.SmallBlob, delta int64) error {
	var current SmallRequestBlob
	err := tx.Where("bucket = ? AND user_id = ? AND hash = ?", bucket, user, blob.Hash).First(&current).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if delta <= 0 {
			return errors.New("small request blob reference is missing")
		}
		if int64(len(blob.Payload)) > requestcapture.SmallStoredBytesLimit-state.StoredBytes {
			return requestcapture.ErrSmallQuotaFull
		}
		current = SmallRequestBlob{Bucket: bucket, UserID: user, Hash: blob.Hash, Codec: blob.Codec, RawSize: blob.RawSize, Payload: blob.Payload, StoredSize: int64(len(blob.Payload)), Refs: delta}
		if err := tx.Create(&current).Error; err != nil {
			return err
		}
		state.StoredBytes += current.StoredSize
		return nil
	}
	if err != nil {
		return err
	}
	current.Refs += delta
	if current.Refs < 0 {
		return errors.New("small request blob reference became negative")
	}
	if current.Refs == 0 {
		if err := tx.Delete(&current).Error; err != nil {
			return err
		}
		state.StoredBytes -= current.StoredSize
		return nil
	}
	return tx.Model(&current).Update("refs", current.Refs).Error
}
func smallVolatileHeaders(headers http.Header) http.Header {
	volatile := map[string]bool{"date": true, "x-request-id": true, "request-id": true, "x-client-request-id": true, "x-correlation-id": true, "x-amzn-requestid": true, "x-amz-request-id": true, "trace-id": true, "cf-ray": true, "traceparent": true, "tracestate": true, "x-amzn-trace-id": true, "content-length": true, "transfer-encoding": true, "connection": true, "keep-alive": true, "x-forwarded-for": true, "x-real-ip": true, "cf-connecting-ip": true, "server-timing": true, "x-runtime": true, "x-envoy-upstream-service-time": true}
	out := http.Header{}
	for name, values := range headers {
		if volatile[name] {
			out[name] = values
		}
	}
	return out
}
func (store *SmallRequestStore) Save(ctx context.Context, exchange requestcapture.PreparedSmallExchange) error {
	return store.transaction(ctx, func(tx *gorm.DB, state *SmallRequestState) error {
		seen := exchange.StartedAt.UnixNano()
		if seen <= time.Now().Add(-24*time.Hour).UnixNano() {
			return requestcapture.ErrSmallRetentionExpired
		}
		if seen <= state.ClearedAt {
			return nil
		}
		bucket := exchange.Bucket.UnixNano()
		var row SmallRequestRecord
		err := tx.Where("bucket = ? AND fingerprint = ?", bucket, exchange.Fingerprint).First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			data, err := common.Marshal(requestcapture.SmallRecordData{Method: exchange.Method, Path: exchange.Path, GroupID: exchange.GroupID, RequestVolatileHeaders: smallVolatileHeaders(exchange.RequestHeaders), ReplayReasons: exchange.ReplayReasons, FirstUsage: &exchange.Usage})
			if err != nil {
				return err
			}
			row = SmallRequestRecord{Bucket: bucket, Fingerprint: exchange.Fingerprint, FirstSeen: seen, UserID: exchange.UserID, APIKeyID: exchange.APIKeyID, Model: exchange.Usage.Model, RequestHeaderHash: exchange.RequestHeaderBlob.Hash, RequestBodyHash: exchange.RequestBodyBlob.Hash, Data: SmallCaptureText(data)}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			for _, blob := range []requestcapture.SmallBlob{exchange.RequestHeaderBlob, exchange.RequestBodyBlob} {
				if err := store.blobRef(tx, state, bucket, row.UserID, blob, 1); err != nil {
					return err
				}
			}
		} else if err != nil {
			return err
		}
		cost, err := decimal.NewFromString(exchange.Usage.ActualCost)
		if err != nil && exchange.Usage.ActualCost != "" {
			return errors.New("small request cost is invalid")
		}
		if cost.IsNegative() {
			return errors.New("small request cost is negative")
		}
		occurrence := SmallRequestOccurrence{RecordID: row.ID, SeenAt: seen, RequestID: exchange.Usage.RequestID, ResponseFingerprint: exchange.ResponseFingerprint, Status: exchange.Status, InputTokens: exchange.Usage.InputTokens, OutputTokens: exchange.Usage.OutputTokens, CacheReadTokens: exchange.Usage.CacheReadTokens, CacheCreationTokens: exchange.Usage.CacheCreationTokens, ActualCost: cost.String(), RawBytes: exchange.RawBytes}
		if err := tx.Create(&occurrence).Error; err != nil {
			return err
		}
		var response SmallRequestResponse
		err = tx.Where("record_id = ? AND fingerprint = ?", row.ID, exchange.ResponseFingerprint).First(&response).Error
		if err == nil {
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var samples []SmallRequestResponse
		if err := tx.Where("record_id = ?", row.ID).Order("first_seen,id").Find(&samples).Error; err != nil {
			return err
		}
		if len(samples) >= requestcapture.SmallResponseSamples {
			// Preserve the first response, then evict the least recently seen sample.
			victim := samples[1]
			var oldest int64
			for index, sample := range samples[1:] {
				var last int64
				if err := tx.Model(&SmallRequestOccurrence{}).Select("COALESCE(MAX(seen_at),0)").Where("record_id = ? AND response_fingerprint = ?", row.ID, sample.Fingerprint).Scan(&last).Error; err != nil {
					return err
				}
				if index == 0 || last < oldest {
					oldest, victim = last, sample
				}
			}
			if err := tx.Delete(&victim).Error; err != nil {
				return err
			}
			for _, hash := range []string{victim.HeaderHash, victim.BodyHash} {
				if err := store.blobRef(tx, state, bucket, row.UserID, requestcapture.SmallBlob{Hash: hash}, -1); err != nil {
					return err
				}
			}
		}
		data, err := common.Marshal(requestcapture.SmallResponseData{Status: exchange.Status, Usage: &exchange.Usage, VolatileHeaders: smallVolatileHeaders(exchange.ResponseHeaders), Partial: exchange.Partial, ReplayReasons: exchange.ReplayReasons})
		if err != nil {
			return err
		}
		response = SmallRequestResponse{RecordID: row.ID, Fingerprint: exchange.ResponseFingerprint, FirstSeen: seen, HeaderHash: exchange.ResponseHeaderBlob.Hash, BodyHash: exchange.ResponseBodyBlob.Hash, Data: SmallCaptureText(data)}
		if err := tx.Create(&response).Error; err != nil {
			return err
		}
		for _, blob := range []requestcapture.SmallBlob{exchange.ResponseHeaderBlob, exchange.ResponseBodyBlob} {
			if err := store.blobRef(tx, state, bucket, row.UserID, blob, 1); err != nil {
				return err
			}
		}
		return nil
	})
}
func (store *SmallRequestStore) StoredBytes(ctx context.Context) (int64, error) {
	var total int64
	err := store.DB.WithContext(ctx).Model(&SmallRequestState{}).Select("COALESCE(SUM(stored_bytes),0)").Scan(&total).Error
	return total, err
}
func (store *SmallRequestStore) AddSkipped(ctx context.Context, bucket time.Time, reason string, count int64) error {
	if count <= 0 || len(reason) > 32 {
		return errors.New("invalid small request skip count")
	}
	row := SmallRequestSkip{Bucket: bucket.UnixNano(), Reason: reason, Count: count}
	return store.DB.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "bucket"}, {Name: "reason"}}, DoUpdates: clause.Assignments(map[string]any{"count": gorm.Expr("count + ?", count)})}).Create(&row).Error
}
func (store *SmallRequestStore) deleteRecord(tx *gorm.DB, state *SmallRequestState, row SmallRequestRecord) error {
	var responses []SmallRequestResponse
	if err := tx.Where("record_id = ?", row.ID).Find(&responses).Error; err != nil {
		return err
	}
	for _, response := range responses {
		for _, hash := range []string{response.HeaderHash, response.BodyHash} {
			if err := store.blobRef(tx, state, row.Bucket, row.UserID, requestcapture.SmallBlob{Hash: hash}, -1); err != nil {
				return err
			}
		}
	}
	for _, hash := range []string{row.RequestHeaderHash, row.RequestBodyHash} {
		if err := store.blobRef(tx, state, row.Bucket, row.UserID, requestcapture.SmallBlob{Hash: hash}, -1); err != nil {
			return err
		}
	}
	if err := tx.Where("record_id = ?", row.ID).Delete(&SmallRequestResponse{}).Error; err != nil {
		return err
	}
	if err := tx.Where("record_id = ?", row.ID).Delete(&SmallRequestOccurrence{}).Error; err != nil {
		return err
	}
	return tx.Delete(&row).Error
}
func (store *SmallRequestStore) Cleanup(ctx context.Context, now time.Time) error {
	cutoff := now.Add(-24 * time.Hour).UnixNano()
	for {
		changed := false
		err := store.transaction(ctx, func(tx *gorm.DB, state *SmallRequestState) error {
			var ids []int64
			if err := tx.Model(&SmallRequestOccurrence{}).Where("seen_at <= ?", cutoff).Order("id").Limit(5000).Pluck("id", &ids).Error; err != nil {
				return err
			}
			if len(ids) > 0 {
				if err := tx.Where("id IN ?", ids).Delete(&SmallRequestOccurrence{}).Error; err != nil {
					return err
				}
				changed = true
			}
			// A live request group must not keep a distinct response whose last
			// occurrence expired. The first-sample preference never extends retention.
			liveSamples := tx.Model(&SmallRequestOccurrence{}).Select("1").Where("record_id = stale.record_id AND response_fingerprint = stale.fingerprint AND seen_at > ?", cutoff)
			var stale []SmallRequestResponse
			table := tx.NamingStrategy.TableName("small_request_responses")
			if err := tx.Table(table+" AS stale").Select("stale.*").Where("NOT EXISTS (?)", liveSamples).Order("stale.id").Limit(100).Find(&stale).Error; err != nil {
				return err
			}
			for _, sample := range stale {
				var row SmallRequestRecord
				if err := tx.First(&row, sample.RecordID).Error; err != nil {
					return err
				}
				for _, hash := range []string{sample.HeaderHash, sample.BodyHash} {
					if err := store.blobRef(tx, state, row.Bucket, row.UserID, requestcapture.SmallBlob{Hash: hash}, -1); err != nil {
						return err
					}
				}
				if err := tx.Delete(&sample).Error; err != nil {
					return err
				}
				changed = true
			}
			live := tx.Model(&SmallRequestOccurrence{}).Select("record_id")
			var rows []SmallRequestRecord
			if err := tx.Where("id NOT IN (?)", live).Order("id").Limit(100).Find(&rows).Error; err != nil {
				return err
			}
			for _, row := range rows {
				if err := store.deleteRecord(tx, state, row); err != nil {
					return err
				}
				changed = true
			}
			result := tx.Where("bucket < ?", time.Unix(0, cutoff).Truncate(time.Hour).UnixNano()).Delete(&SmallRequestSkip{})
			if result.Error != nil {
				return result.Error
			}
			changed = changed || result.RowsAffected > 0
			return nil
		})
		if err != nil {
			return err
		}
		if !changed {
			return nil
		}
	}
}
func (store *SmallRequestStore) Clear(ctx context.Context) error {
	return store.transaction(ctx, func(tx *gorm.DB, state *SmallRequestState) error {
		for _, table := range []any{&SmallRequestOccurrence{}, &SmallRequestResponse{}, &SmallRequestRecord{}, &SmallRequestBlob{}, &SmallRequestSkip{}} {
			if err := tx.Where("1 = 1").Delete(table).Error; err != nil {
				return err
			}
		}
		state.ClearedAt, state.StoredBytes = time.Now().UnixNano(), 0
		return nil
	})
}
