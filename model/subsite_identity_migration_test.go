package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type legacySubsiteOAuthBinding struct {
	Id             int    `gorm:"primaryKey"`
	UserId         int    `gorm:"not null;uniqueIndex:ux_user_provider"`
	ProviderId     int    `gorm:"not null;uniqueIndex:ux_user_provider;uniqueIndex:ux_provider_userid"`
	ProviderUserId string `gorm:"type:varchar(256);not null;uniqueIndex:ux_provider_userid"`
	CreatedAt      time.Time
}

func (legacySubsiteOAuthBinding) TableName() string { return "user_oauth_bindings" }

type legacySubsiteExternalClaim struct {
	Id        int64  `gorm:"primaryKey"`
	Provider  string `gorm:"type:varchar(32);not null;uniqueIndex:idx_external_identity_subject,priority:1;uniqueIndex:idx_external_identity_user,priority:1"`
	Subject   string `gorm:"type:varchar(128);not null;uniqueIndex:idx_external_identity_subject,priority:2"`
	UserId    int    `gorm:"not null;uniqueIndex:idx_external_identity_user,priority:2"`
	CreatedAt time.Time
}

func (legacySubsiteExternalClaim) TableName() string { return "external_identity_claims" }

func TestSubsiteIdentityMigrationDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			for _, initial := range []string{"fresh", "legacy main", "legacy tenant"} {
				t.Run(initial, func(t *testing.T) {
					db := subsiteIdentityDatabase(t, dialect)
					var originalBinding legacySubsiteOAuthBinding
					var originalClaim legacySubsiteExternalClaim
					var mainUser, tenantUser User
					if initial != "fresh" {
						require.NoError(t, db.AutoMigrate(&User{}, &legacySubsiteOAuthBinding{}, &legacySubsiteExternalClaim{}))
						mainUser = User{Username: "identity-main", AffCode: "identity-main", Status: common.UserStatusEnabled}
						tenantUser = User{Username: "identity-tenant", AffCode: "identity-tenant", SubsiteID: 7, Status: common.UserStatusEnabled}
						require.NoError(t, db.Create(&mainUser).Error)
						require.NoError(t, db.Create(&tenantUser).Error)
						owner := mainUser
						if initial == "legacy tenant" {
							owner = tenantUser
						} else {
							require.NoError(t, db.Migrator().DropColumn(&User{}, "SubsiteID"))
						}
						originalBinding = legacySubsiteOAuthBinding{UserId: owner.Id, ProviderId: 42, ProviderUserId: "shared-subject", CreatedAt: time.Unix(1700000000, 0)}
						originalClaim = legacySubsiteExternalClaim{UserId: owner.Id, Provider: "telegram", Subject: "shared-subject", CreatedAt: time.Unix(1700000000, 0)}
						require.NoError(t, db.Create(&originalBinding).Error)
						require.NoError(t, db.Create(&originalClaim).Error)
					}
					for range 2 {
						require.NoError(t, MigrateSubsiteAuthIdentities(db))
						require.NoError(t, db.AutoMigrate(&User{}, &UserOAuthBinding{}, &ExternalIdentityClaim{}))
						require.NoError(t, MigrateAuthDataStorage(db))
					}
					assert.False(t, db.Migrator().HasIndex(&UserOAuthBinding{}, "ux_provider_userid"))
					assert.False(t, db.Migrator().HasIndex(&ExternalIdentityClaim{}, "idx_external_identity_subject"))
					if initial == "fresh" {
						mainUser = User{Username: "identity-main", AffCode: "identity-main", Status: common.UserStatusEnabled}
						tenantUser = User{Username: "identity-tenant", AffCode: "identity-tenant", SubsiteID: 7, Status: common.UserStatusEnabled}
						require.NoError(t, db.Create(&mainUser).Error)
						require.NoError(t, db.Create(&tenantUser).Error)
					} else {
						var preserved UserOAuthBinding
						require.NoError(t, db.First(&preserved, originalBinding.Id).Error)
						assert.Equal(t, originalBinding.UserId, preserved.UserId)
						assert.Equal(t, originalBinding.ProviderUserId, preserved.ProviderUserId)
						assert.WithinDuration(t, originalBinding.CreatedAt, preserved.CreatedAt, time.Second)
						wantTenant := 0
						if initial == "legacy tenant" {
							wantTenant = 7
						}
						assert.Equal(t, wantTenant, preserved.SubsiteID)
						var preservedClaim ExternalIdentityClaim
						require.NoError(t, db.First(&preservedClaim, originalClaim.Id).Error)
						assert.Equal(t, wantTenant, preservedClaim.SubsiteID)
						assert.Equal(t, originalClaim.Subject, preservedClaim.Subject)
						if initial == "legacy main" {
							require.NoError(t, db.Model(&tenantUser).Update("subsite_id", 7).Error)
						}
					}
					for _, owner := range []User{mainUser, tenantUser} {
						var existing int64
						require.NoError(t, db.Model(&UserOAuthBinding{}).Where("user_id = ?", owner.Id).Count(&existing).Error)
						if existing == 0 {
							binding := UserOAuthBinding{UserId: owner.Id, ProviderId: 42, ProviderUserId: "shared-subject", SubsiteID: 999}
							require.NoError(t, CreateUserOAuthBinding(&binding))
							assert.Equal(t, owner.SubsiteID, binding.SubsiteID, "derive tenant from the owner")
						}
						require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
							return ClaimExternalIdentityWithTx(tx, "telegram", "shared-subject", owner.Id)
						}))
						resolved, err := GetUserByOAuthBindingInSubsite(42, "shared-subject", owner.SubsiteID)
						require.NoError(t, err)
						assert.Equal(t, owner.Id, resolved.Id)
						other := User{Username: fmt.Sprintf("same-tenant-%d", owner.Id), AffCode: fmt.Sprintf("same-tenant-%d", owner.Id), SubsiteID: owner.SubsiteID}
						require.NoError(t, db.Create(&other).Error)
						assert.Error(t, CreateUserOAuthBinding(&UserOAuthBinding{UserId: other.Id, ProviderId: 42, ProviderUserId: "shared-subject"}))
						assert.ErrorIs(t, db.Transaction(func(tx *gorm.DB) error {
							return ClaimExternalIdentityWithTx(tx, "telegram", "shared-subject", other.Id)
						}), ErrExternalIdentityAlreadyClaimed)
					}
					var count int64
					require.NoError(t, db.Model(&UserOAuthBinding{}).Where("provider_id = ?", 42).Count(&count).Error)
					assert.EqualValues(t, 2, count)
				})
			}
		})
	}
}
