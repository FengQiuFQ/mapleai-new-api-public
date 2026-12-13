package model

import (
	"context"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTokenCopyDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := tokenCreateVerificationFixture(t, dialect)
			require.NoError(t, db.AutoMigrate(&Token{}, &TokenSecret{}, &TokenCreationRequest{}, &TeamToken{}, &AppClientToken{}))
			identity := tokenCreateAccount(t, db, TokenCreateVerificationFactors{Password: true, Passkey: true})
			ctx := context.Background()
			var token *Token
			raw := "direct-fixture-" + dialect + "-long-value"
			authorization := &TokenCreateAuthorization{Identity: identity, ConsoleSession: true}
			require.NoError(t, WithTokenCreateVerification(ctx, authorization, func(tx *gorm.DB) error {
				var err error
				token, _, err = IssueTokenWithReceipt(tx, &Token{UserId: identity.UserID, SubsiteID: identity.SubsiteID, Status: 1, Name: "direct", UnlimitedQuota: true, ExpiredTime: -1}, "direct-fixture", "digest", raw, 100)
				return err
			}))
			t.Run("copy is repeatable but storage and metadata exclude plaintext", func(t *testing.T) {
				for range 2 {
					value, envelope, err := ReadTokenCopy(ctx, identity, token.Id, 1, "")
					require.NoError(t, err)
					require.Equal(t, raw, value)
					require.Nil(t, envelope)
				}
				var stored TokenSecret
				require.NoError(t, db.First(&stored, "token_id = ?", token.Id).Error)
				require.True(t, strings.HasPrefix(stored.Envelope, common.AuthDataSealedPrefix))
				require.NotContains(t, stored.Envelope, raw)
				require.NoError(t, TokenSecretMetadata([]*Token{token}))
				require.False(t, token.HasSealedSecret)
				encoded, err := common.Marshal(token)
				require.NoError(t, err)
				require.NotContains(t, string(encoded), raw)
			})
			t.Run("hash-only restoration checks the original credential", func(t *testing.T) {
				require.NoError(t, db.Where("token_id = ?", token.Id).Delete(&TokenSecret{}).Error)
				_, _, err := ReadTokenCopy(ctx, identity, token.Id, 1, "")
				require.ErrorIs(t, err, ErrTokenCopyUnavailable)
				_, _, err = ReadTokenCopy(ctx, identity, token.Id, 1, "wrong-key")
				require.ErrorIs(t, err, ErrTokenSecretInvalid)
				value, _, err := ReadTokenCopy(ctx, identity, token.Id, 1, "sk-"+raw)
				require.NoError(t, err)
				require.Equal(t, raw, value)
				current, err := GetTokenByKey(raw, false)
				require.NoError(t, err)
				require.Equal(t, token.CredentialVersion, current.CredentialVersion)
			})
			t.Run("ownership tenant and credential version stay enforced", func(t *testing.T) {
				other := identity
				other.SubsiteID++
				_, _, err := ReadTokenCopy(ctx, other, token.Id, 1, "")
				require.Error(t, err)
				other = identity
				other.UserID++
				_, _, err = ReadTokenCopy(ctx, other, token.Id, 1, "")
				require.Error(t, err)
				_, _, err = ReadTokenCopy(ctx, identity, token.Id, 2, "")
				require.ErrorIs(t, err, ErrTokenCredentialChanged)
			})
			t.Run("existing app copy is reused without replacing the device key", func(t *testing.T) {
				binding := AppClientToken{UserID: identity.UserID, SubsiteID: identity.SubsiteID, DeviceHash: "existing-device", Group: token.Group, TokenID: token.Id, CredentialVersion: token.CredentialVersion}
				var err error
				binding.SecretBox, err = common.SealAuthData(binding.sealContext(), raw)
				require.NoError(t, err)
				require.NoError(t, db.Create(&binding).Error)
				require.NoError(t, db.Where("token_id = ?", token.Id).Delete(&TokenSecret{}).Error)
				value, _, err := ReadTokenCopy(ctx, identity, token.Id, 1, "")
				require.NoError(t, err)
				require.Equal(t, raw, value)
				var current AppClientToken
				require.NoError(t, db.First(&current, "token_id = ?", token.Id).Error)
				require.Equal(t, binding.SecretBox, current.SecretBox)
			})
			t.Run("tampered or unencrypted saved data is never returned", func(t *testing.T) {
				require.NoError(t, db.Model(&TokenSecret{}).Where("token_id = ?", token.Id).Update("envelope", raw).Error)
				value, _, err := ReadTokenCopy(ctx, identity, token.Id, 1, "")
				require.ErrorIs(t, err, ErrTokenSecretInvalid)
				require.Empty(t, value)
				_, _, err = ReadTokenCopy(ctx, identity, token.Id, 1, raw)
				require.NoError(t, err)
			})
			t.Run("revoked sessions cannot copy or restore", func(t *testing.T) {
				require.NoError(t, db.Model(&UserSession{}).Where("sid = ?", identity.SessionID).Update("status", UserSessionStatusRevoked).Error)
				value, _, err := ReadTokenCopy(ctx, identity, token.Id, 1, raw)
				require.Error(t, err)
				require.Empty(t, value)
			})
		})
	}
}
