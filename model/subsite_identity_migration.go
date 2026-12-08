package model

import (
	"fmt"

	"gorm.io/gorm"
)

// MigrateSubsiteAuthIdentities preserves existing primary keys and main-site
// bindings while replacing global provider-subject indexes with tenant indexes.
// Create the replacement before removing the old constraint so an interrupted
// upgrade never leaves provider subjects without an ownership constraint.
func MigrateSubsiteAuthIdentities(db *gorm.DB) error {
	if !db.Migrator().HasTable(&User{}) {
		return nil
	}
	if !db.Migrator().HasColumn(&User{}, "SubsiteID") {
		if err := db.Migrator().AddColumn(&User{}, "SubsiteID"); err != nil {
			return fmt.Errorf("add user tenant for identity migration: %w", err)
		}
	}
	for _, migration := range []struct {
		model                     any
		table, oldIndex, newIndex string
	}{
		{&UserOAuthBinding{}, "user_oauth_bindings", "ux_provider_userid", "ux_subsite_provider_userid"},
		{&ExternalIdentityClaim{}, "external_identity_claims", "idx_external_identity_subject", "idx_external_identity_tenant_subject"},
	} {
		if !db.Migrator().HasTable(migration.model) {
			continue
		}
		if !db.Migrator().HasColumn(migration.model, "SubsiteID") {
			if err := db.Migrator().AddColumn(migration.model, "SubsiteID"); err != nil {
				return fmt.Errorf("add tenant to %s: %w", migration.table, err)
			}
		}
		// User attribution is immutable. Deriving this field from the owner also
		// resumes upgrades interrupted after ADD COLUMN but before backfill.
		owner := db.Unscoped().Model(&User{}).Where("users.id = " + migration.table + ".user_id")
		if err := db.Table(migration.table).Where("EXISTS (?)", owner.Select("1")).
			Update("subsite_id", gorm.Expr("(?)", owner.Select("subsite_id"))).Error; err != nil {
			return fmt.Errorf("backfill %s tenant: %w", migration.table, err)
		}
		if !db.Migrator().HasIndex(migration.model, migration.newIndex) {
			if err := db.Migrator().CreateIndex(migration.model, migration.newIndex); err != nil {
				return fmt.Errorf("create tenant identity index for %s: %w", migration.table, err)
			}
		}
		if db.Migrator().HasIndex(migration.model, migration.oldIndex) {
			if err := db.Migrator().DropIndex(migration.model, migration.oldIndex); err != nil {
				return fmt.Errorf("retire global identity index for %s: %w", migration.table, err)
			}
		}
	}
	return nil
}
