package model

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	AppSyncQuotaBytes   int64 = 8 << 20
	AppSyncMaxBlobBytes       = 4 << 20
	AppSyncMaxPageBytes       = 8 << 20
	AppSyncMaxItems           = 200
)

var (
	ErrAppSyncInvalid   = errors.New("invalid cloud sync parameters")
	ErrAppSyncForbidden = errors.New("cloud sync user does not match this tenant")
	ErrAppSyncDisabled  = errors.New("cloud sync is not enabled")
	ErrAppSyncTooLarge  = errors.New("cloud sync ciphertext exceeds 4 MiB")
	ErrAppSyncQuota     = errors.New("cloud sync storage quota exceeded")
	ErrAppSyncConflict  = errors.New("cloud sync revision conflict")
	ErrAppSyncCursor    = errors.New("cloud sync cursor is stale; restart synchronization")
)

type AppSyncState struct {
	UserID     int      `json:"-" gorm:"primaryKey;autoIncrement:false"`
	SubsiteID  int      `json:"-" gorm:"primaryKey;autoIncrement:false"`
	Enabled    bool     `json:"enabled" gorm:"-"`
	QuotaBytes int64    `json:"quota_bytes" gorm:"not null"`
	UsedBytes  int64    `json:"used_bytes" gorm:"not null"`
	KeyCheck   LongText `json:"key_check" gorm:"not null"`
	Generation int64    `json:"-" gorm:"not null"`
	Revision   int64    `json:"-" gorm:"not null"`
}

type AppSyncItem struct {
	UserID    int      `json:"-" gorm:"primaryKey;autoIncrement:false;index:idx_app_sync_revision,priority:1"`
	SubsiteID int      `json:"-" gorm:"primaryKey;autoIncrement:false;index:idx_app_sync_revision,priority:2"`
	ItemKey   string   `json:"-" gorm:"type:char(64);primaryKey"`
	Kind      string   `json:"kind" gorm:"type:varchar(32);not null"`
	ItemID    string   `json:"id" gorm:"type:varchar(128);not null"`
	Rev       int64    `json:"rev" gorm:"not null;index:idx_app_sync_revision,priority:3"`
	Deleted   bool     `json:"deleted" gorm:"not null"`
	UpdatedAt int64    `json:"updated_at" gorm:"not null"`
	Size      int64    `json:"size" gorm:"not null"`
	Blob      LongText `json:"blob" gorm:"not null"`
}

type AppSyncPage struct {
	Items   []AppSyncItem `json:"items"`
	Cursor  string        `json:"cursor"`
	HasMore bool          `json:"has_more"`
}

type appSyncCursor struct {
	UserID     int    `json:"u"`
	SubsiteID  int    `json:"t"`
	Generation int64  `json:"g"`
	Revision   int64  `json:"r"`
	Kind       string `json:"k"`
}

func AppSyncMigrationModels() []any { return []any{&AppSyncState{}, &AppSyncItem{}} }

// The allowance is uniform across existing and new account/tenant states.
// Lowering it changes neither stored ciphertext nor the sync revision.
func MigrateAppSyncQuota(db *gorm.DB) error {
	return db.Model(&AppSyncState{}).Where("quota_bytes <> ?", AppSyncQuotaBytes).
		UpdateColumn("quota_bytes", AppSyncQuotaBytes).Error
}

func appSyncKindValid(kind string) bool {
	switch kind {
	case "settings", "provider", "character", "memory", "conversation", "scheduled_task":
		return true
	}
	return false
}

func appSyncCiphertextSize(blob string) (int64, error) {
	if len(blob) > base64.StdEncoding.EncodedLen(AppSyncMaxBlobBytes) {
		return 0, ErrAppSyncTooLarge
	}
	if blob == "" || strings.ContainsFunc(blob, unicode.IsSpace) {
		return 0, ErrAppSyncInvalid
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(blob)
	if err != nil {
		return 0, ErrAppSyncInvalid
	}
	if len(decoded) > AppSyncMaxBlobBytes {
		return 0, ErrAppSyncTooLarge
	}
	return int64(len(decoded)), nil
}

// The initial INSERT takes SQLite's writer lock before any snapshot is read.
// The existing state row is also the cross-node FOR UPDATE anchor on MySQL/PG.
func withAppSyncState(ctx context.Context, userID, subsiteID int, change func(*gorm.DB, *AppSyncState) error) error {
	if userID <= 0 || subsiteID < 0 {
		return ErrAppSyncForbidden
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		state := AppSyncState{UserID: userID, SubsiteID: subsiteID, QuotaBytes: AppSyncQuotaBytes, Generation: 1}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&state).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).Where("user_id = ? AND subsite_id = ?", userID, subsiteID).First(&state).Error; err != nil {
			return err
		}
		var user User
		if err := lockForUpdate(tx).Select("id").Where("id = ? AND subsite_id = ? AND status = ?", userID, subsiteID, common.UserStatusEnabled).First(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAppSyncForbidden
			}
			return err
		}
		// Also normalize rows created by an older instance during a rollout.
		if state.QuotaBytes != AppSyncQuotaBytes {
			if err := tx.Model(&AppSyncState{}).Where("user_id = ? AND subsite_id = ?", userID, subsiteID).
				UpdateColumn("quota_bytes", AppSyncQuotaBytes).Error; err != nil {
				return err
			}
			state.QuotaBytes = AppSyncQuotaBytes
		}
		state.Enabled = state.KeyCheck != ""
		return change(tx, &state)
	})
}

func GetAppSyncState(ctx context.Context, userID, subsiteID int) (*AppSyncState, error) {
	var result AppSyncState
	err := withAppSyncState(ctx, userID, subsiteID, func(_ *gorm.DB, state *AppSyncState) error {
		result = *state
		return nil
	})
	return &result, err
}

func SetAppSyncKeyCheck(ctx context.Context, userID, subsiteID int, blob string) (*AppSyncState, error) {
	size, err := appSyncCiphertextSize(blob)
	if err != nil {
		return nil, err
	}
	var result AppSyncState
	err = withAppSyncState(ctx, userID, subsiteID, func(tx *gorm.DB, state *AppSyncState) error {
		result = *state
		if state.KeyCheck != "" {
			if string(state.KeyCheck) == blob {
				return nil
			}
			return ErrAppSyncConflict
		}
		if size > state.QuotaBytes-state.UsedBytes {
			return ErrAppSyncQuota
		}
		state.KeyCheck, state.Enabled = LongText(blob), true
		state.UsedBytes += size
		state.Revision++
		result = *state
		return tx.Model(&AppSyncState{}).Where("user_id = ? AND subsite_id = ?", userID, subsiteID).
			Select("key_check", "used_bytes", "revision").Updates(state).Error
	})
	return &result, err
}

func PutAppSyncItem(ctx context.Context, userID, subsiteID int, kind, id string, baseRev int64, blob string, deleted bool) (*AppSyncItem, error) {
	if !appSyncKindValid(kind) || len(id) == 0 || len(id) > 128 || baseRev < 0 {
		return nil, ErrAppSyncInvalid
	}
	for _, ch := range id {
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || strings.ContainsRune("._:-", ch)) {
			return nil, ErrAppSyncInvalid
		}
	}
	var size int64
	if deleted {
		if blob != "" {
			return nil, ErrAppSyncInvalid
		}
	} else {
		var err error
		size, err = appSyncCiphertextSize(blob)
		if err != nil {
			return nil, err
		}
	}
	// Hashing the opaque identity keeps item IDs byte-exact on MySQL's default
	// case-insensitive collation without changing the client's ID or ciphertext.
	digest := sha256.Sum256([]byte(kind + "\x00" + id))
	item := AppSyncItem{UserID: userID, SubsiteID: subsiteID, ItemKey: hex.EncodeToString(digest[:]), Kind: kind, ItemID: id}
	err := withAppSyncState(ctx, userID, subsiteID, func(tx *gorm.DB, state *AppSyncState) error {
		if !state.Enabled {
			return ErrAppSyncDisabled
		}
		err := tx.Where("user_id = ? AND subsite_id = ? AND item_key = ?", userID, subsiteID, item.ItemKey).First(&item).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if item.Rev != baseRev {
			return ErrAppSyncConflict
		}
		// A never-synced deletion has no revision to propagate. Keep saved
		// tombstones for stale-write checks after a real deletion.
		if deleted && errors.Is(err, gorm.ErrRecordNotFound) {
			item.Deleted = true
			return nil
		}
		used := state.UsedBytes - item.Size + size
		if used > state.QuotaBytes && used > state.UsedBytes {
			return ErrAppSyncQuota
		}
		state.Revision++
		item.Rev, item.UpdatedAt = state.Revision, common.GetTimestamp()
		item.Blob, item.Size, item.Deleted = LongText(blob), size, deleted
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}, {Name: "subsite_id"}, {Name: "item_key"}},
			DoUpdates: clause.AssignmentColumns([]string{"rev", "deleted", "updated_at", "size", "blob"}),
		}).Create(&item).Error; err != nil {
			return err
		}
		return tx.Model(&AppSyncState{}).Where("user_id = ? AND subsite_id = ?", userID, subsiteID).
			Updates(map[string]any{"revision": state.Revision, "used_bytes": used}).Error
	})
	return &item, err
}

func ListAppSyncItems(ctx context.Context, userID, subsiteID int, kind, since string, limit int) (*AppSyncPage, error) {
	if (kind != "" && !appSyncKindValid(kind)) || limit < 1 || limit > AppSyncMaxItems || len(since) > 512 {
		return nil, ErrAppSyncInvalid
	}
	cursor := appSyncCursor{UserID: userID, SubsiteID: subsiteID, Kind: kind}
	if since != "" {
		encoded, err := base64.RawURLEncoding.Strict().DecodeString(since)
		if err != nil || common.Unmarshal(encoded, &cursor) != nil || cursor.Revision < 0 {
			return nil, ErrAppSyncInvalid
		}
		if cursor.UserID != userID || cursor.SubsiteID != subsiteID || cursor.Kind != kind {
			return nil, ErrAppSyncCursor
		}
	}
	page := &AppSyncPage{Items: []AppSyncItem{}}
	err := withAppSyncState(ctx, userID, subsiteID, func(tx *gorm.DB, state *AppSyncState) error {
		if since != "" && (cursor.Generation != state.Generation || cursor.Revision > state.Revision) {
			return ErrAppSyncCursor
		}
		cursor.Generation = state.Generation
		query := tx.Where("user_id = ? AND subsite_id = ? AND rev > ?", userID, subsiteID, cursor.Revision)
		if kind != "" {
			query = query.Where("kind = ?", kind)
		}
		// Fetch only bounded metadata until the response budget is known; never
		// materialize 200 maximum-sized ciphertexts merely to trim the page later.
		var rows []AppSyncItem
		if err := query.Session(&gorm.Session{}).Omit("blob").Order("rev").Limit(limit + 1).Find(&rows).Error; err != nil {
			return err
		}
		lastRev, selected, bytes := cursor.Revision, 0, 0
		for _, row := range rows {
			metadata, err := common.Marshal(row)
			if err != nil {
				return err
			}
			itemBytes := len(metadata) + base64.StdEncoding.EncodedLen(int(row.Size)) + 1
			// Reserve 1 KiB for the bounded cursor and success/data envelope.
			if selected == limit || bytes+itemBytes > AppSyncMaxPageBytes-1024 {
				page.HasMore = true
				break
			}
			selected++
			bytes += itemBytes
			lastRev = row.Rev
		}
		if selected > 0 {
			if err := query.Session(&gorm.Session{}).Where("rev <= ?", lastRev).Order("rev").Find(&page.Items).Error; err != nil {
				return err
			}
		}
		cursor.Revision = lastRev
		if !page.HasMore {
			cursor.Revision = state.Revision
		}
		encoded, err := common.Marshal(cursor)
		if err != nil {
			return err
		}
		page.Cursor = base64.RawURLEncoding.EncodeToString(encoded)
		return nil
	})
	return page, err
}

func ClearAppSync(ctx context.Context, userID, subsiteID int) (*AppSyncState, error) {
	var result AppSyncState
	err := withAppSyncState(ctx, userID, subsiteID, func(tx *gorm.DB, state *AppSyncState) error {
		if err := tx.Where("user_id = ? AND subsite_id = ?", userID, subsiteID).Delete(&AppSyncItem{}).Error; err != nil {
			return err
		}
		state.KeyCheck, state.UsedBytes, state.Enabled = "", 0, false
		state.Generation++
		state.Revision++
		result = *state
		return tx.Model(&AppSyncState{}).Where("user_id = ? AND subsite_id = ?", userID, subsiteID).
			Select("key_check", "used_bytes", "generation", "revision").Updates(state).Error
	})
	return &result, err
}
