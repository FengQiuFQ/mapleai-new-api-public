package model

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPrepareTokenCredential(t *testing.T) {
	raw := "credential-fixture-0123456789abcdef"
	t.Run("stores hashes and display fragments without the credential", func(t *testing.T) {
		token := Token{}
		require.NoError(t, PrepareTokenCredential(&token, raw))
		require.Equal(t, TokenCredentialDigest(raw), token.KeyHash)
		require.Equal(t, "h:"+TokenCredentialDigest(raw), token.Key)
		require.Equal(t, "cred", token.KeyPrefix)
		require.Equal(t, "cdef", token.KeySuffix)
		require.EqualValues(t, 1, token.CredentialVersion)
		require.NotContains(t, token.Key, raw)
		require.Empty(t, token.GetFullKey())
		require.Equal(t, "cred**********cdef", token.GetMaskedKey())
	})
	t.Run("team hash uses a separate authentication domain", func(t *testing.T) {
		personal := Token{}
		team := Token{TeamID: 7, CredentialVersion: 9}
		require.NoError(t, PrepareTokenCredential(&personal, raw))
		require.NoError(t, PrepareTokenCredential(&team, raw))
		require.NotEqual(t, personal.KeyHash, team.KeyHash)
		require.Equal(t, personal.Key, team.Key)
		require.EqualValues(t, 9, team.CredentialVersion)
	})
	t.Run("short credentials do not expose their complete value in fragments", func(t *testing.T) {
		token := Token{KeyPrefix: "stale", KeySuffix: "stale"}
		require.NoError(t, PrepareTokenCredential(&token, "short"))
		require.Empty(t, token.KeyPrefix)
		require.Empty(t, token.KeySuffix)
	})
	t.Run("invalid input leaves the existing credential unchanged", func(t *testing.T) {
		require.ErrorIs(t, PrepareTokenCredential(nil, raw), ErrTokenSecretInvalid)
		for _, invalid := range []string{"", "h:opaque-id", "line\nbreak", "line\rbreak", "zero\x00byte", strings.Repeat("x", 129)} {
			token := Token{Key: "existing", KeyHash: "hash", CredentialVersion: 4}
			require.ErrorIs(t, PrepareTokenCredential(&token, invalid), ErrTokenSecretInvalid)
			require.Equal(t, "existing", token.Key)
			require.Equal(t, "hash", token.KeyHash)
			require.EqualValues(t, 4, token.CredentialVersion)
		}
	})
}

func TestTokenCredentialDigest(t *testing.T) {
	require.Equal(t, "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824", TokenCredentialDigest("hello"))
	require.Equal(t, TokenCredentialDigest("hello"), tokenCacheCredentialID("h:"+TokenCredentialDigest("hello")))
	require.Equal(t, TokenCredentialDigest("hello"), tokenCacheCredentialID("hello"))
}

func TestTokenCredentialLookupRejectsPreheatedRevokedCredential(t *testing.T) {
	db := tokenAdmissionFixture(t, "sqlite")
	useUserCacheMiniRedis(t)
	raw := "preheated-credential-fixture-0123456789"
	token := Token{UserId: 7, Name: "preheated credential", Key: raw}
	require.NoError(t, token.Insert())
	_, err := GetTokenByKey(raw, false)
	require.NoError(t, err)
	_, err = cacheGetTokenByKey(raw)
	require.NoError(t, err)
	const replacement = "replacement-credential-fixture-0123456789"
	require.NoError(t, PrepareTokenCredential(&token, replacement))
	require.NoError(t, db.Save(&token).Error)
	_, err = cacheGetTokenByKey(raw)
	require.NoError(t, err, "stale metadata exists to exercise the authentication boundary")
	_, err = GetTokenByKey(raw, false)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	current, err := GetTokenByKey(replacement, false)
	require.NoError(t, err)
	require.Equal(t, token.Id, current.Id)
	_, err = GetTokenByKey(token.Key, false)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	require.Equal(t, getTokenCacheKey(replacement), getTokenCacheKey(token.Key))
}

func TestTokenCredentialCoreDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := tokenAdmissionFixture(t, dialect)
			table := db.NamingStrategy.TableName("Token")
			require.NoError(t, db.Migrator().DropTable(&Token{}))
			legacy := struct {
				Id   int    `gorm:"primaryKey"`
				Key  string `gorm:"type:varchar(128);uniqueIndex"`
				Name string
			}{Key: "old-credential-fixture", Name: "legacy owner key"}
			require.NoError(t, db.Table(table).Migrator().CreateTable(&legacy))
			require.NoError(t, db.Table(table).Create(&legacy).Error)
			for range 2 {
				require.NoError(t, db.AutoMigrate(&Token{}))
			}
			var preserved Token
			require.NoError(t, db.First(&preserved, legacy.Id).Error)
			require.Equal(t, legacy.Key, preserved.Key)
			require.Equal(t, legacy.Name, preserved.Name)
			require.Empty(t, preserved.KeyHash)
			require.Empty(t, preserved.KeyPrefix)
			require.Empty(t, preserved.KeySuffix)
			require.EqualValues(t, 1, preserved.CredentialVersion)

			fresh := Token{Name: "fresh hashed key"}
			require.NoError(t, PrepareTokenCredential(&fresh, "credential-fixture-0123456789abcdef"))
			require.NoError(t, db.Create(&fresh).Error)
			var stored Token
			require.NoError(t, db.First(&stored, fresh.Id).Error)
			require.Equal(t, fresh.KeyHash, stored.KeyHash)
			require.Equal(t, fresh.KeyPrefix, stored.KeyPrefix)
			require.Equal(t, fresh.KeySuffix, stored.KeySuffix)
			require.Equal(t, fresh.Key, stored.Key)

			rollback := errors.New("fixture transaction rollback")
			require.ErrorIs(t, db.Transaction(func(tx *gorm.DB) error {
				changed := stored
				require.NoError(t, PrepareTokenCredential(&changed, "replacement-fixture-0123456789abcdef"))
				require.NoError(t, tx.Model(&changed).Updates(map[string]any{"key": changed.Key, "key_hash": changed.KeyHash, "key_prefix": changed.KeyPrefix, "key_suffix": changed.KeySuffix}).Error)
				return rollback
			}), rollback)
			var afterRollback Token
			require.NoError(t, db.First(&afterRollback, fresh.Id).Error)
			require.Equal(t, stored.KeyHash, afterRollback.KeyHash)
			require.Equal(t, stored.Key, afterRollback.Key)
		})
	}
}
