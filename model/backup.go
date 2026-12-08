package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// BackupSetting is intentionally separate from public options. Its values can
// include encrypted credentials and never appear in the generic option API.
type BackupSetting struct {
	Key      string `gorm:"type:varchar(80);primaryKey" json:"-"`
	Value    string `gorm:"type:text;not null" json:"-"`
	Revision int64  `gorm:"not null" json:"-"`
}
type BackupLease struct {
	Name      string `gorm:"type:varchar(80);primaryKey"`
	Owner     string `gorm:"type:varchar(96);not null"`
	ExpiresAt int64  `gorm:"not null"`
}

var ErrBackupLeaseBusy = errors.New("another backup operation is active")

func BackupMigrationModels() []any { return []any{&BackupSetting{}, &BackupLease{}} }
func LoadBackupSetting(ctx context.Context, key string) (string, int64, error) {
	var row BackupSetting
	err := DB.WithContext(ctx).Where(map[string]any{"key": key}).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", 0, nil
	}
	return row.Value, row.Revision, err
}
func SaveBackupSetting(ctx context.Context, key, value string) error {
	row := BackupSetting{Key: key, Value: value, Revision: 1}
	return DB.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.Assignments(map[string]any{"value": value, "revision": gorm.Expr("? + 1", clause.Column{Table: clause.CurrentTable, Name: "revision"})})}).Create(&row).Error
}

// ClaimBackupLease uses database time and a single conditional update. A
// cross-process owner cannot release a lease that has been reclaimed.
func ClaimBackupLease(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if ttl < time.Minute || ttl > time.Hour || name == "" || owner == "" {
		return false, fmt.Errorf("invalid backup lease")
	}
	var now int64
	query := "SELECT UNIX_TIMESTAMP()"
	switch DB.Dialector.Name() {
	case "postgres":
		query = "SELECT EXTRACT(EPOCH FROM clock_timestamp())::bigint"
	case "sqlite":
		query = "SELECT CAST(strftime('%s','now') AS INTEGER)"
	}
	if err := DB.WithContext(ctx).Raw(query).Scan(&now).Error; err != nil {
		return false, err
	}
	if now <= 0 {
		return false, errors.New("database time is unavailable for backup coordination")
	}
	row := BackupLease{Name: name, Owner: "", ExpiresAt: 0}
	if err := DB.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "name"}}, DoNothing: true}).Create(&row).Error; err != nil {
		return false, err
	}
	result := DB.WithContext(ctx).Model(&BackupLease{}).Where("name = ? AND expires_at <= ?", name, now).Updates(map[string]any{"owner": owner, "expires_at": now + int64(ttl/time.Second)})
	return result.RowsAffected == 1, result.Error
}
func ReleaseBackupLease(ctx context.Context, name, owner string) error {
	return DB.WithContext(ctx).Model(&BackupLease{}).Where("name = ? AND owner = ?", name, owner).Updates(map[string]any{"owner": "", "expires_at": 0}).Error
}

var ErrBackupRevisionConflict = errors.New("backup settings changed")

func SaveBackupSettingAtRevision(ctx context.Context, key, value string, expected int64) error {
	if expected == 0 {
		row := BackupSetting{Key: key, Value: value, Revision: 1}
		// A duplicate no-op reports one affected row with MySQL CLIENT_FOUND_ROWS.
		// Use a real insert and its unique-key error to preserve create-only CAS.
		result := DB.WithContext(ctx).Create(&row)
		if result.Error != nil {
			var mysqlError *mysql.MySQLError
			var postgresError interface{ SQLState() string }
			var sqliteError interface{ Code() int }
			if errors.Is(result.Error, gorm.ErrDuplicatedKey) ||
				(errors.As(result.Error, &mysqlError) && mysqlError.Number == 1062) ||
				(errors.As(result.Error, &postgresError) && postgresError.SQLState() == "23505") ||
				(errors.As(result.Error, &sqliteError) && sqliteError.Code()&255 == 19) {
				return ErrBackupRevisionConflict
			}
			return result.Error
		}
		return nil
	}
	result := DB.WithContext(ctx).Model(&BackupSetting{}).Where(map[string]any{"key": key, "revision": expected}).Updates(map[string]any{"value": value, "revision": gorm.Expr("revision + 1")})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrBackupRevisionConflict
	}
	return nil
}
