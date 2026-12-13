package model

import (
	"encoding/base64"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestTokenCredentialDatabaseMatrix(t *testing.T) {
	require.NoError(t, common.ConfigureAuthDataKey("1919191919191919191919191919191919191919191919191919191919191919"))
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("mysql fixture not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("postgres fixture not configured")
				}
				driver = postgres.Open(dsn)
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "token_credential_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			previousDB, previousRedis, previousMain, previousLog := DB, common.RedisEnabled, common.MainDatabaseType(), common.LogDatabaseType()
			DB = db
			common.RedisEnabled = false
			common.SetDatabaseTypes(common.DatabaseType(dialect), previousLog)
			t.Cleanup(func() {
				DB = previousDB
				common.RedisEnabled = previousRedis
				common.SetDatabaseTypes(previousMain, previousLog)
				_ = sqlDB.Close()
			})
			models := []any{&User{}, &UserSession{}, &Token{}, &TeamToken{}, &TokenSecret{}}
			for _, entity := range models {
				require.False(t, db.Migrator().HasTable(entity))
				require.NoError(t, db.AutoMigrate(entity))
				defer db.Migrator().DropTable(entity)
			}
			user := User{Username: "credential-owner", AffCode: "credential-owner", Status: common.UserStatusEnabled, AuthVersion: 1}
			require.NoError(t, db.Create(&user).Error)
			session := UserSession{UserID: user.Id, SID: "credential-browser", RefreshHash: "fixture-refresh", LoginMethod: "password", Status: UserSessionStatusActive, Version: 1, UserAuthVersion: 1, ExpiresAt: time.Now().Add(time.Hour).Unix()}
			require.NoError(t, db.Create(&session).Error)
			auth := &AuthFlowAuthorization{AuthSessionIdentity: AuthSessionIdentity{UserID: user.Id, SessionID: session.SID, UserAuthVersion: 1, SessionVersion: 1}, ProofID: 1, Method: "password"}
			legacyRaw := "legacy-key-" + dialect + "-long-random-fixture"
			legacy := Token{UserId: user.Id, Name: "legacy", Key: legacyRaw, Status: 1, UnlimitedQuota: true, ExpiredTime: -1}
			require.NoError(t, db.Create(&legacy).Error)
			teamRaw := "legacy-team-key-" + dialect + "-random-fixture"
			team := Token{UserId: user.Id, Name: "legacy team", Key: teamRaw, Status: 1, UnlimitedQuota: true, ExpiredTime: -1}
			require.NoError(t, db.Create(&team).Error)
			require.NoError(t, db.Create(&TeamToken{TokenID: team.Id, TeamID: 42, UserID: user.Id, Revoked: true}).Error)
			for range 2 {
				require.NoError(t, MigrateTokenCredentials(db))
			}
			t.Run("legacy compatibility and team scope", func(t *testing.T) {
				row, err := GetTokenByKey(legacyRaw, false)
				require.NoError(t, err)
				require.Equal(t, legacy.Id, row.Id)
				var persisted Token
				require.NoError(t, db.First(&persisted, legacy.Id).Error)
				require.Equal(t, legacyRaw, persisted.Key)
				require.NotEmpty(t, persisted.KeyHash)
				teamRow, err := GetTokenByKey(teamRaw, false)
				require.NoError(t, err)
				require.Equal(t, 42, teamRow.TeamID)
				require.NotEqual(t, TokenCredentialDigest(teamRaw), teamRow.KeyHash)
				items, total, err := SearchUserTokens(user.Id, "", "", 0, 20)
				require.NoError(t, err)
				require.EqualValues(t, 1, total)
				require.Len(t, items, 1)
			})
			t.Run("legacy claim is atomic and one time", func(t *testing.T) {
				raw, err := ClaimLegacyTokenCredential(user.Id, 0, legacy.Id, 1, auth)
				require.NoError(t, err)
				require.Equal(t, legacyRaw, raw)
				raw, err = ClaimLegacyTokenCredential(user.Id, 0, legacy.Id, 1, auth)
				require.ErrorIs(t, err, ErrTokenSecretMissing)
				require.Empty(t, raw)
				var persisted Token
				require.NoError(t, db.First(&persisted, legacy.Id).Error)
				require.NotEqual(t, legacyRaw, persisted.Key)
				_, err = GetTokenByKey(persisted.Key, false)
				require.Error(t, err)
				_, err = GetTokenByKey(legacyRaw, false)
				require.NoError(t, err)
			})
			freshRaw := "fresh-key-" + dialect + "-random-fixture"
			fresh := Token{UserId: user.Id, Name: "fresh", Key: freshRaw, Status: 1, UnlimitedQuota: true, ExpiredTime: -1}
			require.NoError(t, fresh.Insert())
			require.NotEqual(t, freshRaw, fresh.Key)
			require.Empty(t, fresh.GetFullKey())
			require.NotContains(t, fresh.GetMaskedKey(), freshRaw)
			envelope := TokenSecretEnvelope{Version: 1, KDF: TokenSecretKDF{Algo: "PBKDF2-SHA256", Iterations: 310000, Salt: base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))}, Sealed: base64.StdEncoding.EncodeToString(make([]byte, 80))}
			t.Run("opaque seal binds owner version and factor", func(t *testing.T) {
				require.NoError(t, SaveTokenSecret(user.Id, 0, fresh.Id, 1, envelope, auth))
				opaque, err := ReadTokenSecret(user.Id, 0, fresh.Id, 1, auth)
				require.NoError(t, err)
				require.Equal(t, envelope, *opaque)
				wrong := *auth
				wrong.Method = "2fa"
				_, err = ReadTokenSecret(user.Id, 0, fresh.Id, 1, &wrong)
				require.ErrorIs(t, err, ErrTokenSecretFactor)
				require.ErrorIs(t, SaveTokenSecret(user.Id, 0, fresh.Id, 1, envelope, &wrong), ErrTokenSecretFactor)
				require.ErrorIs(t, DeleteTokenSecret(user.Id, 0, fresh.Id, 1, &wrong), ErrTokenSecretFactor)
				_, err = ReadTokenSecret(user.Id, 8, fresh.Id, 1, auth)
				require.Error(t, err)
				_, err = ReadTokenSecret(user.Id, 0, fresh.Id, 2, auth)
				require.ErrorIs(t, err, ErrTokenCredentialChanged)
				require.NoError(t, TokenSecretMetadata([]*Token{&fresh}))
				require.True(t, fresh.HasSealedSecret)
				require.Equal(t, "password", fresh.SealAuthFactor)
			})
			t.Run("rotation revokes old key and previous seal immediately", func(t *testing.T) {
				nextRaw := fmt.Sprintf("rotated-%s-unique-secret-value", dialect)
				changed, err := RotateTokenCredential(user.Id, 0, fresh.Id, 1, nextRaw, auth)
				require.NoError(t, err)
				require.EqualValues(t, 2, changed.CredentialVersion)
				_, err = GetTokenByKey(freshRaw, false)
				require.Error(t, err)
				row, err := GetTokenByKey(nextRaw, false)
				require.NoError(t, err)
				require.Equal(t, fresh.Id, row.Id)
				_, err = GetTokenByKey(changed.Key, false)
				require.Error(t, err)
				_, err = ReadTokenSecret(user.Id, 0, fresh.Id, 2, auth)
				require.ErrorIs(t, err, ErrTokenSecretMissing)
				_, err = RotateTokenCredential(user.Id, 0, fresh.Id, 1, "should-never-become-valid", auth)
				require.ErrorIs(t, err, ErrTokenCredentialChanged)
			})
			t.Run("revoked browser session cannot read or rotate", func(t *testing.T) {
				require.NoError(t, db.Model(&session).Update("status", UserSessionStatusRevoked).Error)
				require.Error(t, SaveTokenSecret(user.Id, 0, fresh.Id, 2, envelope, auth))
				_, err := RotateTokenCredential(user.Id, 0, fresh.Id, 2, "revoked-session-new-secret", auth)
				require.Error(t, err)
			})
		})
	}
}

func TestTokenSecretEnvelopeIterationVersions(t *testing.T) {
	envelope := TokenSecretEnvelope{Version: 1, KDF: TokenSecretKDF{Algo: "PBKDF2-SHA256", Salt: base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))}, Sealed: base64.StdEncoding.EncodeToString(make([]byte, 80))}
	for _, iterations := range []int{310000, 600000} {
		envelope.KDF.Iterations = iterations
		require.NoError(t, ValidateTokenSecretEnvelope(envelope))
	}
	for _, iterations := range []int{0, 1000, 309999, 600001, 620000} {
		envelope.KDF.Iterations = iterations
		require.ErrorIs(t, ValidateTokenSecretEnvelope(envelope), ErrTokenSecretInvalid)
	}
}
