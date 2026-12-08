package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestAdminRecoveryDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			if selected := os.Getenv("TEST_SECURITY_DIALECT"); selected != "" && selected != dialect {
				t.Skip("isolated dialect runner")
			}
			for _, test := range []struct {
				name                string
				clear, noTOTP, fail bool
			}{
				{"retain_passkeys", false, false, false}, {"clear_passkeys", true, false, false},
				{"passkey_only", true, true, false}, {"rollback", true, false, true},
			} {
				t.Run(test.name, func(t *testing.T) {
					db := subsiteIdentityDatabase(t, dialect)
					require.NoError(t, db.AutoMigrate(&User{}, &TwoFA{}, &TwoFABackupCode{}, &PasskeyCredential{}, &UserSession{}, &AuthFlow{}, &UserAccessToken{}))
					user := User{Username: "recovery-admin", AffCode: "recovery-admin", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AuthVersion: 7}
					require.NoError(t, db.Create(&user).Error)
					if !test.noTOTP {
						require.NoError(t, db.Create(&TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
						require.NoError(t, db.Create(&TwoFABackupCode{UserId: user.Id, CodeHash: "backup-fixture"}).Error)
					}
					require.NoError(t, db.Create(&PasskeyCredential{UserID: user.Id, CredentialID: "recovery-passkey", PublicKey: "fixture"}).Error)
					require.NoError(t, db.Create(&UserSession{SID: "recovery-session", UserID: user.Id, Version: 1, UserAuthVersion: 7, Status: UserSessionStatusActive, ExpiresAt: time.Now().Add(time.Hour).Unix()}).Error)
					_, _, err := CreateAuthFlow(AuthFlowCreate{Purpose: AuthFlowPurposeSecurityProof, UserId: user.Id, ExpiresAt: time.Now().Add(time.Minute)})
					require.NoError(t, err)
					require.NoError(t, db.Create(&UserAccessToken{UserId: user.Id, Name: "recovery-pat", TokenHash: fmt.Sprintf("%064d", user.Id)}).Error)
					if test.fail {
						require.NoError(t, db.Callback().Update().Before("gorm:update").Register("recovery_flow_failure", func(tx *gorm.DB) {
							if tx.Statement.Table == "auth_flows" {
								tx.AddError(errors.New("fixture flow storage failure"))
							}
						}))
					}
					result, err := ResetAdminFactorsForRecovery(db, user.Id, test.clear)
					var stored User
					require.NoError(t, db.First(&stored, user.Id).Error)
					var passkeys, factors, backups, tokens, active, openFlows int64
					require.NoError(t, db.Model(&PasskeyCredential{}).Count(&passkeys).Error)
					require.NoError(t, db.Model(&TwoFA{}).Count(&factors).Error)
					require.NoError(t, db.Model(&TwoFABackupCode{}).Count(&backups).Error)
					require.NoError(t, db.Model(&UserAccessToken{}).Count(&tokens).Error)
					require.NoError(t, db.Model(&UserSession{}).Where("status = ?", UserSessionStatusActive).Count(&active).Error)
					require.NoError(t, db.Model(&AuthFlow{}).Where("consumed_at IS NULL").Count(&openFlows).Error)
					if test.fail {
						require.Error(t, err)
						assert.Nil(t, result)
						assert.EqualValues(t, 7, stored.AuthVersion)
						assert.EqualValues(t, 1, passkeys)
						assert.EqualValues(t, 1, factors)
						assert.EqualValues(t, 1, backups)
						assert.EqualValues(t, 1, tokens)
						assert.EqualValues(t, 1, active)
						assert.EqualValues(t, 1, openFlows)
						return
					}
					require.NoError(t, err)
					assert.EqualValues(t, 8, stored.AuthVersion)
					assert.Zero(t, factors)
					assert.Zero(t, backups)
					assert.Zero(t, tokens)
					assert.Zero(t, active)
					assert.Zero(t, openFlows)
					if test.clear {
						assert.Zero(t, passkeys)
					} else {
						assert.EqualValues(t, 1, passkeys)
					}
					assert.EqualValues(t, 1, result.SessionsRevoked)
					assert.EqualValues(t, 1, result.TokensRevoked)
					assert.EqualValues(t, 1, result.AuthorizationsRevoked)
				})
			}
			for _, change := range []string{"common", "disabled", "tenant", "deleted", "missing"} {
				t.Run(change, func(t *testing.T) {
					db := subsiteIdentityDatabase(t, dialect)
					require.NoError(t, db.AutoMigrate(&User{}, &PasskeyCredential{}))
					user := User{Username: "recovery-rejected", AffCode: "recovery-rejected", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AuthVersion: 7}
					switch change {
					case "common":
						user.Role = common.RoleCommonUser
					case "disabled":
						user.Status = common.UserStatusDisabled
					case "tenant":
						user.SubsiteID = 9
					}
					require.NoError(t, db.Create(&user).Error)
					require.NoError(t, db.Create(&PasskeyCredential{UserID: user.Id, CredentialID: "recovery-retained", PublicKey: "fixture"}).Error)
					if change == "deleted" {
						require.NoError(t, db.Delete(&user).Error)
					}
					id := user.Id
					if change == "missing" {
						id += 1000
					}
					result, err := ResetAdminFactorsForRecovery(db, id, true)
					assert.ErrorIs(t, err, ErrAdminRecoveryIdentity)
					assert.Nil(t, result)
					var count int64
					require.NoError(t, db.Model(&PasskeyCredential{}).Count(&count).Error)
					assert.EqualValues(t, 1, count)
				})
			}
		})
	}
}

// The driver completed the commit but its acknowledgement was lost. Recovery
// reports the uncertainty and never retries the durable operation.
type adminRecoveryUnknownCommitPool struct{ *sql.DB }

func (p adminRecoveryUnknownCommitPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := p.DB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &adminRecoveryUnknownCommitTx{tx}, nil
}

type adminRecoveryUnknownCommitTx struct{ *sql.Tx }

func (t adminRecoveryUnknownCommitTx) Commit() error {
	if err := t.Tx.Commit(); err != nil {
		return err
	}
	return errors.New("fixture acknowledgement lost")
}

func TestAdminRecoveryUnknownCommitDoesNotReplay(t *testing.T) {
	db := subsiteIdentityDatabase(t, "sqlite")
	require.NoError(t, db.AutoMigrate(&User{}, &TwoFA{}, &TwoFABackupCode{}, &PasskeyCredential{}, &UserSession{}, &AuthFlow{}, &UserAccessToken{}))
	user := User{Username: "recovery-unknown", AffCode: "recovery-unknown", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AuthVersion: 3}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, db.Create(&TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	originalPool := db.Statement.ConnPool
	db.Statement.ConnPool = adminRecoveryUnknownCommitPool{sqlDB}
	result, err := ResetAdminFactorsForRecovery(db, user.Id, false)
	db.Statement.ConnPool = originalPool
	assert.ErrorIs(t, err, ErrAdminRecoveryCommitUnknown)
	assert.Nil(t, result)
	var stored User
	require.NoError(t, db.First(&stored, user.Id).Error)
	assert.EqualValues(t, 4, stored.AuthVersion)
	var count int64
	require.NoError(t, db.Model(&TwoFA{}).Count(&count).Error)
	assert.Zero(t, count)
}
