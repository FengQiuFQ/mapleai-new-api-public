package model

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const authDataFixtureKey = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

func authDataMatrix(t *testing.T, run func(*testing.T, *gorm.DB)) {
	t.Helper()
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			if selected := os.Getenv("TEST_SECURITY_DIALECT"); selected != "" && selected != dialect {
				t.Skip("isolated dialect runner")
			}
			require.NoError(t, common.ConfigureAuthDataKey(authDataFixtureKey))
			t.Cleanup(func() { require.NoError(t, common.ConfigureAuthDataKey(authDataFixtureKey)) })
			db := subsiteIdentityDatabase(t, dialect)
			require.NoError(t, db.AutoMigrate(&User{}, &UserOAuthBinding{}, &ExternalIdentityClaim{}, &TwoFA{}, &AuthFlow{}))
			run(t, db)
		})
	}
}
func rawAuthField(t *testing.T, db *gorm.DB, table, column string, id any) string {
	t.Helper()
	var row struct{ Value string }
	require.NoError(t, db.Table(table).Select(column+" AS value").Where("id = ?", id).Scan(&row).Error)
	return row.Value
}
func requireAuthSealed(t *testing.T, stored, plaintext string) {
	t.Helper()
	assert.True(t, strings.HasPrefix(stored, common.AuthDataSealedPrefix))
	assert.NotEqual(t, plaintext, stored)
	assert.NotContains(t, stored, plaintext)
}

func TestAuthDataStorageDatabaseMatrix(t *testing.T) {
	authDataMatrix(t, func(t *testing.T, db *gorm.DB) {
		main := User{Username: "sealed-main", AffCode: "sealed-main", GitHubId: "h:external-42"}
		tenant := User{Username: "sealed-tenant", AffCode: "sealed-tenant", SubsiteID: 7, GitHubId: "h:external-42"}
		require.NoError(t, db.Create(&main).Error)
		require.NoError(t, db.Create(&tenant).Error)
		requireAuthSealed(t, rawAuthField(t, db, "users", "github_id", main.Id), "h:external-42")
		for _, user := range []User{main, tenant} {
			var restored User
			require.NoError(t, userSubjectQuery(db, "github_id", "h:external-42", user.SubsiteID).First(&restored).Error)
			assert.Equal(t, user.Id, restored.Id)
			assert.Equal(t, "h:external-42", restored.GitHubId)
			require.NoError(t, ClaimExternalIdentityWithTx(db, "telegram", "subject-42", user.Id))
			binding := UserOAuthBinding{UserId: user.Id, ProviderId: 8, ProviderUserId: "subject-42"}
			require.NoError(t, CreateUserOAuthBinding(&binding))
			requireAuthSealed(t, rawAuthField(t, db, "user_oauth_bindings", "provider_user_id", binding.Id), "subject-42")
			require.NoError(t, UpdateUserOAuthBinding(user.Id, 8, "subject-new"))
			resolved, err := GetUserByOAuthBindingInSubsite(8, "subject-new", user.SubsiteID)
			require.NoError(t, err)
			assert.Equal(t, user.Id, resolved.Id)
		}
		require.NoError(t, ClaimExternalIdentityWithTx(db, "custom-space", " exact subject ", main.Id))
		var spaced ExternalIdentityClaim
		require.NoError(t, db.Where("user_id = ? AND provider = ?", main.Id, "custom-space").First(&spaced).Error)
		assert.Equal(t, " exact subject ", spaced.Subject)
		duplicate := User{Username: "sealed-conflict", AffCode: "sealed-conflict", GitHubId: "h:external-42"}
		assert.Error(t, db.Create(&duplicate).Error)
		require.NoError(t, db.Model(&User{}).Where("id = ?", main.Id).Update("github_id", "map-updated-subject").Error)
		var restored User
		require.NoError(t, userSubjectQuery(db, "github_id", "map-updated-subject", 0).First(&restored).Error)
		requireAuthSealed(t, rawAuthField(t, db, "users", "github_id", main.Id), "map-updated-subject")
		profile := User{Id: tenant.Id, DisplayName: "Partial profile"}
		require.NoError(t, profile.UpdateWithTx(db, false))
		assert.Equal(t, 7, profile.SubsiteID)
		restored = User{}
		require.NoError(t, userSubjectQuery(db, "github_id", "h:external-42", 7).First(&restored).Error)
		assert.Equal(t, tenant.Id, restored.Id)
		bulk := []User{
			{Username: "sealed-bulk-one", AffCode: "sealed-bulk-one", GitHubId: "bulk-one"},
			{Username: "sealed-bulk-two", AffCode: "sealed-bulk-two", SubsiteID: 7, GitHubId: "bulk-two"},
		}
		require.NoError(t, db.Create(&bulk).Error)
		for _, candidate := range bulk {
			var roundtrip User
			require.NoError(t, userSubjectQuery(db, "github_id", candidate.GitHubId, candidate.SubsiteID).First(&roundtrip).Error)
			assert.Equal(t, candidate.Id, roundtrip.Id)
		}
		factor := TwoFA{UserId: main.Id, Secret: "JBSWY3DPEHPK3PXP"}
		require.NoError(t, db.Create(&factor).Error)
		requireAuthSealed(t, rawAuthField(t, db, "two_fas", "secret", factor.Id), factor.Secret)
		require.NoError(t, db.Model(&factor).Update("secret", "KRSXG5DSNFXGOIDB").Error)
		require.NoError(t, db.First(&factor, factor.Id).Error)
		assert.Equal(t, "KRSXG5DSNFXGOIDB", factor.Secret)
		token, flow, err := CreateAuthFlow(AuthFlowCreate{Purpose: AuthFlowPurposeOAuth, Payload: "original-provider-token", ExpiresAt: time.Now().Add(time.Minute)})
		require.NoError(t, err)
		requireAuthSealed(t, rawAuthField(t, db, "auth_flows", "payload", flow.Id), flow.Payload)
		changed, err := UpdateAuthFlowPayload(token, AuthFlowMatch{Purpose: AuthFlowPurposeOAuth}, "original-provider-token", "replacement-provider-token")
		require.NoError(t, err)
		assert.True(t, changed)
		changed, err = UpdateAuthFlowPayload(token, AuthFlowMatch{Purpose: AuthFlowPurposeOAuth}, "original-provider-token", "stale-provider-token")
		require.NoError(t, err)
		assert.False(t, changed)
		updated, err := GetAuthFlow(token, AuthFlowMatch{Purpose: AuthFlowPurposeOAuth})
		require.NoError(t, err)
		assert.Equal(t, "replacement-provider-token", updated.Payload)
		before := rawAuthField(t, db, "auth_flows", "payload", flow.Id)
		require.NoError(t, MigrateAuthDataStorage(db))
		require.NoError(t, MigrateAuthDataStorage(db))
		assert.Equal(t, before, rawAuthField(t, db, "auth_flows", "payload", flow.Id), "repeat migration preserves ciphertext and nonce")
	})
}

func TestAuthDataLegacyMigrationRollbackAndCollisionDatabaseMatrix(t *testing.T) {
	authDataMatrix(t, func(t *testing.T, db *gorm.DB) {
		for i := 1; i <= 2; i++ {
			require.NoError(t, db.Table("users").Create(map[string]any{"id": i, "username": strings.Repeat("x", i), "aff_code": strings.Repeat("a", i), "password": "", "github_id": "legacy-duplicate"}).Error)
		}
		assert.Error(t, MigrateAuthDataStorage(db), "same tenant duplicate fails atomically")
		assert.Equal(t, "legacy-duplicate", rawAuthField(t, db, "users", "github_id", 1))
		assert.Equal(t, "legacy-duplicate", rawAuthField(t, db, "users", "github_id", 2))
		require.NoError(t, db.Table("users").Where("id = ?", 2).Update("github_id", "legacy-second").Error)
		require.NoError(t, db.Callback().Update().Before("gorm:update").Register("auth_migration_fail", func(tx *gorm.DB) {
			if tx.Statement.Table == "users" {
				if where, ok := tx.Statement.Clauses["WHERE"]; ok && where.Expression != nil {
					tx.AddError(errors.New("fixture write failure"))
				}
			}
		}))
		assert.Error(t, MigrateAuthDataStorage(db))
		assert.Equal(t, "legacy-duplicate", rawAuthField(t, db, "users", "github_id", 1))
		require.NoError(t, db.Callback().Update().Remove("auth_migration_fail"))
		legacyPrefix := common.AuthDataSealedPrefix + "literal-provider-subject"
		require.NoError(t, db.Table("users").Create(map[string]any{"id": 3, "username": "legacy-prefix", "aff_code": "legacy-prefix", "password": "", "github_id": legacyPrefix}).Error)
		require.NoError(t, MigrateAuthDataStorage(db))
		requireAuthSealed(t, rawAuthField(t, db, "users", "github_id", 1), "legacy-duplicate")
		var restored User
		require.NoError(t, userSubjectQuery(db, "github_id", "legacy-duplicate", 0).First(&restored).Error)
		assert.Equal(t, 1, restored.Id)
		restored = User{}
		require.NoError(t, userSubjectQuery(db, "github_id", legacyPrefix, 0).First(&restored).Error)
		assert.Equal(t, legacyPrefix, restored.GitHubId, "legacy prefix-like provider subjects retain their exact identity")
	})
}

func TestAuthDataKeyDeploymentAndFallbackDatabaseMatrix(t *testing.T) {
	authDataMatrix(t, func(t *testing.T, db *gorm.DB) {
		t.Setenv("TOTP_ENCRYPTION_KEY", "")
		require.NoError(t, initAuthDataKey(db))
		require.NoError(t, loadAuthDataKey(db))
		var fallback AuthDataSecret
		require.NoError(t, db.Where(&AuthDataSecret{Key: authDataLegacyKeyName}).First(&fallback).Error)
		assert.Len(t, fallback.Value, 64)
		require.NoError(t, initAuthDataKey(db))
		factor := TwoFA{UserId: 42, Secret: "SECRET-AT-REST"}
		require.NoError(t, db.Create(&factor).Error)
		t.Setenv("TOTP_ENCRYPTION_KEY", fallback.Value)
		require.NoError(t, db.Where(&AuthDataSecret{Key: authDataLegacyKeyName}).Delete(&AuthDataSecret{}).Error)
		require.NoError(t, initAuthDataKey(db))
		var count int64
		require.NoError(t, db.Model(&AuthDataSecret{}).Where(&AuthDataSecret{Key: authDataLegacyKeyName}).Count(&count).Error)
		assert.Zero(t, count, "environment key is never copied into the database")
		t.Setenv("TOTP_ENCRYPTION_KEY", strings.Repeat("ff", 32))
		assert.Error(t, initAuthDataKey(db))
		assert.Error(t, loadAuthDataKey(db))
		t.Setenv("TOTP_ENCRYPTION_KEY", "")
		assert.Error(t, initAuthDataKey(db), "encrypted data never silently generates a replacement key")
		t.Setenv("TOTP_ENCRYPTION_KEY", fallback.Value)
		require.NoError(t, initAuthDataKey(db))
		require.NoError(t, db.First(&factor, factor.Id).Error)
		assert.Equal(t, "SECRET-AT-REST", factor.Secret)
	})
}

func TestAuthDataReplicaKeyLoadNeverCreatesSchemaOrFallback(t *testing.T) {
	authDataMatrix(t, func(t *testing.T, db *gorm.DB) {
		t.Setenv("TOTP_ENCRYPTION_KEY", authDataFixtureKey)
		assert.Error(t, loadAuthDataKey(db))
		assert.False(t, db.Migrator().HasTable(&AuthDataSecret{}))
	})
}

func TestAuthDataProviderSubjectsMaskedInJSON(t *testing.T) {
	raw, err := common.Marshal(User{GitHubId: "github-private-identity", TelegramId: "telegram-private-identity"})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "private-identity")
	assert.Contains(t, string(raw), "\"github_id\":\"***\"")
}

func TestAuthDataProductionStartupMigrationDatabaseMatrix(t *testing.T) {
	authDataMatrix(t, func(t *testing.T, db *gorm.DB) {
		t.Setenv("TOTP_ENCRYPTION_KEY", authDataFixtureKey)
		previousLogDB, previousLogType := LOG_DB, common.LogDatabaseType()
		LOG_DB = db
		common.SetLogDatabaseType(common.MainDatabaseType())
		initCol()
		t.Cleanup(func() {
			LOG_DB = previousLogDB
			common.SetLogDatabaseType(previousLogType)
			initCol()
		})
		require.NoError(t, db.Table("users").Create(map[string]any{
			"id": 1, "username": "startup-auth-owner", "aff_code": "startup-auth-owner", "password": "",
			"status": common.UserStatusEnabled, "auth_version": 1, "subsite_id": 7, "github_id": "startup-legacy-subject",
		}).Error)
		require.NoError(t, db.Table("two_fas").Create(map[string]any{"id": 1, "user_id": 1, "secret": "JBSWY3DPEHPK3PXP", "is_enabled": true}).Error)
		require.NoError(t, db.Table("auth_flows").Create(map[string]any{
			"id": 1, "token_hash": "startup-legacy-flow", "purpose": AuthFlowPurposeOAuth,
			"payload": "startup-legacy-provider-token", "expires_at": time.Now().Add(time.Minute),
		}).Error)
		var firstCiphertext string
		for attempt := range 2 {
			require.NoError(t, migrateDB(), "real production migration includes key and backfill bootstrap")
			require.NoError(t, LoadAuthDataKey(), "replica can read the completed installation")
			var owner User
			require.NoError(t, userSubjectQuery(db, "github_id", "startup-legacy-subject", 7).First(&owner).Error)
			assert.Equal(t, 1, owner.Id)
			requireAuthSealed(t, rawAuthField(t, db, "two_fas", "secret", 1), "JBSWY3DPEHPK3PXP")
			requireAuthSealed(t, rawAuthField(t, db, "auth_flows", "payload", 1), "startup-legacy-provider-token")
			stored := rawAuthField(t, db, "users", "github_id", 1)
			requireAuthSealed(t, stored, "startup-legacy-subject")
			if attempt == 0 {
				firstCiphertext = stored
			} else {
				assert.Equal(t, firstCiphertext, stored, "repeat production startup preserves ciphertext")
			}
		}
	})
}
