package model

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const authDataLegacyKeyName = "totp_encryption_key"
const authDataKeyCheckName = "auth_data_key_check"
const authDataKeyCheckPlaintext = "mapleai-auth-data-key-v1"

type AuthDataSecret struct {
	Key   string `gorm:"primaryKey;type:varchar(64)" json:"-"`
	Value string `gorm:"type:text;not null" json:"-"`
}

func (AuthDataSecret) TableName() string { return "auth_data_secrets" }

// InitAuthDataKey is called before auth model migrations and reads. The
// deployment key wins and is never copied into the database. A generated DB
// key is a logged transition fallback shared by every instance.
func InitAuthDataKey() error { return initAuthDataKey(DB) }

// LoadAuthDataKey is the replica path: it reads the master's installation key
// contract without schema writes or creating a replacement during rollout.
func LoadAuthDataKey() error { return loadAuthDataKey(DB) }

func loadAuthDataKey(db *gorm.DB) error {
	if db == nil {
		return common.ErrAuthDataKey
	}
	db = db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	key := strings.TrimSpace(os.Getenv("TOTP_ENCRYPTION_KEY"))
	if key == "" {
		var fallback AuthDataSecret
		if err := db.Where(&AuthDataSecret{Key: authDataLegacyKeyName}).First(&fallback).Error; err != nil {
			return common.ErrAuthDataKey
		}
		key = fallback.Value
	}
	if err := common.ConfigureAuthDataKey(key); err != nil {
		return err
	}
	var check AuthDataSecret
	if err := db.Where(&AuthDataSecret{Key: authDataKeyCheckName}).First(&check).Error; err != nil {
		return common.ErrAuthDataKey
	}
	plain, err := common.OpenAuthData("auth_data_secrets.key_check", check.Value)
	if err != nil || plain != authDataKeyCheckPlaintext {
		return common.ErrAuthDataKey
	}
	return verifySealedAuthData(db)
}

func initAuthDataKey(db *gorm.DB) error {
	if db == nil {
		return common.ErrAuthDataKey
	}
	db = db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	if err := db.AutoMigrate(&AuthDataSecret{}); err != nil {
		return err
	}
	configured := strings.TrimSpace(os.Getenv("TOTP_ENCRYPTION_KEY"))
	var stored AuthDataSecret
	err := db.Where(&AuthDataSecret{Key: authDataLegacyKeyName}).First(&stored).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	key := configured
	if key == "" && err == nil {
		key = strings.TrimSpace(stored.Value)
	}
	if key == "" {
		existing, err := hasSealedAuthData(db)
		if err != nil {
			return err
		}
		if existing {
			return fmt.Errorf("existing encrypted authentication data requires the original TOTP_ENCRYPTION_KEY")
		}
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return err
		}
		candidate := AuthDataSecret{Key: authDataLegacyKeyName, Value: hex.EncodeToString(raw)}
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate).Error; err != nil {
			return err
		}
		if err := db.Where(&AuthDataSecret{Key: authDataLegacyKeyName}).First(&stored).Error; err != nil {
			return err
		}
		key = stored.Value
	}
	if err := common.ConfigureAuthDataKey(key); err != nil {
		return err
	}
	check, err := common.SealAuthData("auth_data_secrets.key_check", authDataKeyCheckPlaintext)
	if err != nil {
		return err
	}
	if err := verifySealedAuthData(db); err != nil {
		return err
	}
	candidate := AuthDataSecret{Key: authDataKeyCheckName, Value: check}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate).Error; err != nil {
		return err
	}
	stored = AuthDataSecret{}
	if err := db.Where(&AuthDataSecret{Key: authDataKeyCheckName}).First(&stored).Error; err != nil {
		return err
	}
	plain, err := common.OpenAuthData("auth_data_secrets.key_check", stored.Value)
	if err != nil || plain != authDataKeyCheckPlaintext {
		return common.ErrAuthDataKey
	}
	if configured == "" {
		common.SysLog("TOTP_ENCRYPTION_KEY is not configured; using the transitional authentication installation key stored in the database. Move the same key into the deployment environment before deleting its fallback row.")
	}
	return nil
}

var authSealedColumns = []struct{ table, column, hash string }{
	{"two_fas", "secret", ""}, {"auth_flows", "payload", ""},
	{"external_identity_claims", "subject", "subject_hash"}, {"user_oauth_bindings", "provider_user_id", "subject_hash"},
	{"users", "github_id", "github_id_hash"}, {"users", "discord_id", "discord_id_hash"}, {"users", "oidc_id", "oidc_id_hash"},
	{"users", "wechat_id", "wechat_id_hash"}, {"users", "telegram_id", "telegram_id_hash"}, {"users", "linux_do_id", "linux_do_id_hash"},
}

func hasSealedAuthData(db *gorm.DB) (bool, error) {
	var checkCount int64
	if err := db.Model(&AuthDataSecret{}).Where(&AuthDataSecret{Key: authDataKeyCheckName}).Count(&checkCount).Error; err != nil {
		return false, err
	}
	if checkCount > 0 {
		return true, nil
	}
	for _, field := range authSealedColumns {
		if !db.Migrator().HasTable(field.table) || !db.Migrator().HasColumn(field.table, field.column) {
			continue
		}
		query := db.Table(field.table).Where(clause.Like{Column: clause.Column{Name: field.column}, Value: common.AuthDataSealedPrefix + "%"})
		if field.hash != "" {
			if !db.Migrator().HasColumn(field.table, field.hash) {
				continue
			}
			query = query.Where(clause.Neq{Column: clause.Column{Name: field.hash}, Value: nil})
		}
		var count int64
		if err := query.Count(&count).Error; err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

func verifySealedAuthData(db *gorm.DB) error {
	for _, field := range authSealedColumns {
		if !db.Migrator().HasTable(field.table) || !db.Migrator().HasColumn(field.table, field.column) {
			continue
		}
		query := db.Table(field.table).Select(field.column).Where(clause.Like{Column: clause.Column{Name: field.column}, Value: common.AuthDataSealedPrefix + "%"})
		if field.hash != "" {
			if !db.Migrator().HasColumn(field.table, field.hash) {
				continue
			}
			query = query.Where(clause.Neq{Column: clause.Column{Name: field.hash}, Value: nil})
		}
		rows, err := query.Rows()
		if err != nil {
			return err
		}
		for rows.Next() {
			var value string
			if err := rows.Scan(&value); err != nil {
				_ = rows.Close()
				return err
			}
			if _, err := common.OpenAuthData(field.table+"."+field.column, value); err != nil {
				_ = rows.Close()
				return fmt.Errorf("configured installation key does not authenticate existing %s", field.table)
			}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
