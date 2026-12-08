package model

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// MigrateAuthDataStorage runs after tenant attribution and auth schema migration.
// Ciphertext and keyed indexes change in the same transaction; a duplicate
// identity or failed write restores every data row to the prior baseline.
// Schema widening may already have committed on MySQL and is repeatable.
func MigrateAuthDataStorage(db *gorm.DB) error {
	if db == nil {
		return common.ErrAuthDataKey
	}
	return db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).Transaction(func(tx *gorm.DB) error {
		for _, table := range []string{"users", "user_oauth_bindings", "external_identity_claims", "two_fas", "auth_flows"} {
			if !tx.Migrator().HasTable(table) {
				continue
			}
			columns := []string{"id"}
			switch table {
			case "users":
				columns = append(columns, "subsite_id")
				for _, field := range userSubjectFields {
					columns = append(columns, field.column, field.column+"_hash")
				}
			case "user_oauth_bindings":
				columns = append(columns, "subsite_id", "provider_id", "provider_user_id", "subject_hash")
			case "external_identity_claims":
				columns = append(columns, "subsite_id", "provider", "subject", "subject_hash")
			case "two_fas":
				columns = append(columns, "secret")
			case "auth_flows":
				columns = append(columns, "payload")
			}
			var rows []map[string]any
			if err := lockForUpdate(tx.Table(table).Select(columns)).Find(&rows).Error; err != nil {
				return err
			}
			for _, row := range rows {
				changes := map[string]any{}
				tenant := int(authMigrationInt(row["subsite_id"]))
				protect := func(column, hashColumn, domain, provider string) error {
					stored := authMigrationString(row[column])
					plain := stored
					var err error
					// A legacy provider is free to issue text resembling our
					// envelope prefix; only a stored blind index identifies
					// a row written under the encrypted protocol.
					legacySubject := hashColumn != "" && row[hashColumn] == nil
					if !legacySubject {
						plain, err = common.OpenAuthData(table+"."+column, stored)
					}
					if err != nil {
						return err
					}
					if hashColumn != "" {
						hash, err := subjectHash(domain, provider, tenant, plain)
						if err != nil {
							return err
						}
						if hash == nil {
							if row[hashColumn] != nil {
								changes[hashColumn] = nil
							}
						} else if authMigrationString(row[hashColumn]) != *hash {
							changes[hashColumn] = *hash
						}
					}
					if plain != "" && (legacySubject || !strings.HasPrefix(stored, common.AuthDataSealedPrefix)) {
						sealed, err := common.SealAuthData(table+"."+column, plain)
						if err != nil {
							return err
						}
						changes[column] = sealed
					}
					return nil
				}
				switch table {
				case "users":
					for _, field := range userSubjectFields {
						if err := protect(field.column, field.column+"_hash", "users", field.provider); err != nil {
							return fmt.Errorf("protect users authentication data: %w", err)
						}
					}
				case "user_oauth_bindings":
					if err := protect("provider_user_id", "subject_hash", table, fmt.Sprint(authMigrationInt(row["provider_id"]))); err != nil {
						return err
					}
				case "external_identity_claims":
					if err := protect("subject", "subject_hash", table, authMigrationString(row["provider"])); err != nil {
						return err
					}
				case "two_fas":
					if err := protect("secret", "", "", ""); err != nil {
						return err
					}
				case "auth_flows":
					if err := protect("payload", "", "", ""); err != nil {
						return err
					}
				}
				if len(changes) > 0 {
					if err := tx.Table(table).Where("id = ?", row["id"]).Updates(changes).Error; err != nil {
						return fmt.Errorf("protect %s authentication data: %w", table, err)
					}
				}
			}
		}
		return nil
	})
}
func authMigrationString(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case []byte:
		return string(v)
	default:
		return fmt.Sprint(v)
	}
}
func authMigrationInt(value any) int64 {
	switch v := value.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case int32:
		return int64(v)
	case uint64:
		return int64(v)
	default:
		var result int64
		_, _ = fmt.Sscan(authMigrationString(value), &result)
		return result
	}
}
