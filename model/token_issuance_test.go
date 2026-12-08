package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTokenIssuanceCustomKeyCreationPolicy(t *testing.T) {
	for _, raw := range []string{"short", strings.Repeat("a", 24), "sk-" + strings.Repeat("x", 44) + "t", "fixture.with.invalid.characters", strings.Repeat("8fQ", 13), strings.Repeat("9", 129)} {
		require.False(t, ValidateCustomTokenKey(raw), raw)
	}
	for _, raw := range []string{"d7609c8b3e1f5a42", "aB93_MkL01-jQ68eN5rU2cF7X4vZt0Pw", strings.Repeat("a", 16) + common.GetUUID()} {
		require.True(t, ValidateCustomTokenKey(raw), raw)
	}
	for _, id := range []string{"", "issue_request-1", strings.Repeat("x", 128)} {
		require.True(t, ValidateTokenCreationRequestID(id))
	}
	for _, id := range []string{"a:b", "white space", strings.Repeat("x", 129)} {
		require.False(t, ValidateTokenCreationRequestID(id))
	}
}

func TestTokenIssuanceDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := tokenCreateVerificationFixture(t, dialect)
			require.NoError(t, db.AutoMigrate(&Token{}, &TeamToken{}, &TokenSecret{}, &TokenCreationRequest{}))
			previousRedis := common.RedisEnabled
			common.RedisEnabled = false
			t.Cleanup(func() { common.RedisEnabled = previousRedis })
			ctx := context.Background()
			identity := tokenCreateAccount(t, db, TokenCreateVerificationFactors{})
			auth := &TokenCreateAuthorization{Identity: identity, Availability: TokenCreateVerificationAvailability{PasswordEnabled: true, PasskeyEnabled: true}}
			issue := func(requestID, digest, raw string, max int, failAfter bool) (*Token, bool, error) {
				var token *Token
				var replay bool
				err := WithTokenCreateVerification(ctx, auth, func(tx *gorm.DB) error {
					var issueErr error
					candidate := &Token{UserId: identity.UserID, SubsiteID: identity.SubsiteID, Name: "issuance", Status: 1, ExpiredTime: -1, UnlimitedQuota: true}
					token, replay, issueErr = IssueTokenWithReceipt(tx, candidate, requestID, digest, raw, max)
					if issueErr == nil && failAfter {
						return errors.New("fixture rollback")
					}
					return issueErr
				})
				return token, replay, err
			}
			t.Run("receipt replay returns metadata and never mints another secret", func(t *testing.T) {
				raw := "first-issuance-secret-" + dialect
				first, replay, err := issue("first", "grant-one", raw, 100, false)
				require.NoError(t, err)
				require.False(t, replay)
				require.NotEqual(t, raw, first.Key)
				require.Equal(t, TokenCredentialDigest(raw), first.KeyHash)
				// Replay succeeds even at the account cap and ignores the newly generated candidate.
				again, replay, err := issue("first", "grant-one", "candidate-that-must-not-be-issued", 0, false)
				require.NoError(t, err)
				require.True(t, replay)
				require.Equal(t, first.Id, again.Id)
				require.Equal(t, first.Key, again.Key)
				_, err = GetTokenByKey("candidate-that-must-not-be-issued", false)
				require.Error(t, err)
				_, _, err = issue("first", "grant-different", "another-candidate", 100, false)
				require.ErrorIs(t, err, ErrTokenCreationConflict)
				var receipts []TokenCreationRequest
				require.NoError(t, db.Find(&receipts).Error)
				encoded, err := common.Marshal(receipts)
				require.NoError(t, err)
				require.NotContains(t, string(encoded), raw)
				require.NoError(t, db.Delete(first).Error)
				_, _, err = issue("first", "grant-one", "must-not-recreate-deleted-key", 100, false)
				require.ErrorIs(t, err, ErrTokenCredentialChanged)
			})
			t.Run("rollback leaves neither key nor receipt", func(t *testing.T) {
				var beforeKeys, beforeReceipts, afterKeys, afterReceipts int64
				require.NoError(t, db.Model(&Token{}).Count(&beforeKeys).Error)
				require.NoError(t, db.Model(&TokenCreationRequest{}).Count(&beforeReceipts).Error)
				_, _, err := issue("rollback", "rollback-grant", "rollback-secret-fixture", 100, true)
				require.Error(t, err)
				require.NoError(t, db.Model(&Token{}).Count(&afterKeys).Error)
				require.NoError(t, db.Model(&TokenCreationRequest{}).Count(&afterReceipts).Error)
				require.Equal(t, beforeKeys, afterKeys)
				require.Equal(t, beforeReceipts, afterReceipts)
			})
			t.Run("concurrent issuance observes one shared account limit", func(t *testing.T) {
				var existing int64
				require.NoError(t, db.Model(&Token{}).Where("user_id = ? AND team_id = 0", identity.UserID).Count(&existing).Error)
				var workers sync.WaitGroup
				results := make(chan error, 8)
				for i := range 8 {
					workers.Add(1)
					go func(index int) {
						defer workers.Done()
						_, _, err := issue(fmt.Sprintf("concurrent_%d", index), "concurrent-grant", fmt.Sprintf("concurrent-secret-%s-%d", dialect, index), int(existing)+1, false)
						results <- err
					}(i)
				}
				workers.Wait()
				close(results)
				succeeded := 0
				for err := range results {
					if err == nil {
						succeeded++
					} else {
						require.ErrorIs(t, err, ErrTokenCreationLimit)
					}
				}
				require.Equal(t, 1, succeeded)
			})
			t.Run("legacy weak keys remain valid for authentication", func(t *testing.T) {
				raw := strings.Repeat("z", 24)
				require.False(t, ValidateCustomTokenKey(raw))
				legacy := Token{UserId: identity.UserID, SubsiteID: identity.SubsiteID, Name: "legacy", Key: raw, Status: 1, ExpiredTime: -1, UnlimitedQuota: true}
				require.NoError(t, db.Create(&legacy).Error)
				found, err := GetTokenByKey(raw, false)
				require.NoError(t, err)
				require.Equal(t, legacy.Id, found.Id)
			})
		})
	}
}
