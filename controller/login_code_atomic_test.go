package controller

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestLoginTwoFACodeConsumptionRollsBackWithSession(t *testing.T) {
	for _, backup := range []bool{false, true} {
		t.Run(fmt.Sprintf("backup=%t", backup), func(t *testing.T) {
			user, _ := setupSecurityEnrollmentTest(t)
			factor := &model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}
			require.NoError(t, model.DB.Create(factor).Error)
			challenge, err := service.StartLoginVerification(user, "password", nil)
			require.NoError(t, err)
			code, err := totp.GenerateCode(factor.Secret, time.Now())
			require.NoError(t, err)
			var recovery model.TwoFABackupCode
			if backup {
				code = "ABCD-1234"
				hash, err := common.HashBackupCode(code)
				require.NoError(t, err)
				recovery = model.TwoFABackupCode{UserId: user.Id, CodeHash: hash}
				require.NoError(t, model.DB.Create(&recovery).Error)
			}
			failure := errors.New("fixture session storage failure")
			require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("atomic_login_session_failure", func(tx *gorm.DB) {
				if tx.Statement.Table == "user_sessions" {
					tx.AddError(failure)
				}
			}))
			t.Cleanup(func() { _ = model.DB.Callback().Create().Remove("atomic_login_session_failure") })
			bundle, _, err := service.VerifyLoginCode(challenge.FlowToken, code, "127.0.0.1", "atomic-code-test")
			require.ErrorIs(t, err, failure)
			require.Nil(t, bundle)
			stored, err := model.GetTwoFAByUserId(user.Id)
			require.NoError(t, err)
			require.Zero(t, stored.LastTOTPCounter, "failed session creation must roll back the replay marker")
			if backup {
				require.NoError(t, model.DB.First(&recovery, recovery.Id).Error)
				require.False(t, recovery.IsUsed, "failed session creation must preserve the recovery code")
			}
			_, err = model.GetAuthFlow(challenge.FlowToken, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeLoginVerification})
			require.NoError(t, err, "the same challenge must remain usable after a rollback")
			require.NoError(t, model.DB.Callback().Create().Remove("atomic_login_session_failure"))
			bundle, _, err = service.VerifyLoginCode(challenge.FlowToken, code, "127.0.0.1", "atomic-code-test")
			require.NoError(t, err)
			require.NotEmpty(t, bundle.AccessToken)
			retry, err := service.StartLoginVerification(user, "password", nil)
			require.NoError(t, err)
			bundle, _, err = service.VerifyLoginCode(retry.FlowToken, code, "127.0.0.1", "atomic-code-test")
			require.ErrorIs(t, err, service.ErrVerificationFailed)
			require.Nil(t, bundle)
			count, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
			require.NoError(t, err)
			require.EqualValues(t, 2, count)
		})
	}
}

func TestLoginTOTPReplayAcrossChallengesIsAtomicAndIndependentOfPayment(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	factor := &model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}
	require.NoError(t, model.DB.Create(factor).Error)
	code, err := totp.GenerateCode(factor.Secret, time.Now())
	require.NoError(t, err)
	challenges := make([]*service.LoginChallenge, 2)
	for i := range challenges {
		challenges[i], err = service.StartLoginVerification(user, "password", nil)
		require.NoError(t, err)
	}
	var group sync.WaitGroup
	results := make(chan error, len(challenges))
	for _, challenge := range challenges {
		group.Add(1)
		go func(token string) {
			defer group.Done()
			_, _, err := service.VerifyLoginCode(token, code, "127.0.0.1", "atomic-code-test")
			results <- err
		}(challenge.FlowToken)
	}
	group.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else {
			require.ErrorIs(t, err, service.ErrVerificationFailed)
		}
	}
	require.Equal(t, 1, successes)
	other := &model.User{Username: "another-factor-user", AffCode: "another-factor-user", Status: common.UserStatusEnabled, Role: common.RoleCommonUser, Group: "default", AuthVersion: 1}
	require.NoError(t, model.DB.Create(other).Error)
	require.NoError(t, model.DB.Create(&model.TwoFA{UserId: other.Id, Secret: factor.Secret, IsEnabled: true}).Error)
	challenge, err := service.StartLoginVerification(other, "password", nil)
	require.NoError(t, err)
	_, _, err = service.VerifyLoginCode(challenge.FlowToken, code, "127.0.0.1", "atomic-code-test")
	require.NoError(t, err, "another account with the same fixture secret has its own replay marker")
	stored, err := model.GetTwoFAByUserId(user.Id)
	require.NoError(t, err)
	require.Positive(t, stored.LastTOTPCounter)
	count, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
}

func TestLoginTOTPAndSensitiveVerificationShareReplayProtection(t *testing.T) {
	for _, loginFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("login_first=%t", loginFirst), func(t *testing.T) {
			user, _ := setupSecurityEnrollmentTest(t)
			factor := &model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}
			require.NoError(t, model.DB.Create(factor).Error)
			code, err := totp.GenerateCode(factor.Secret, time.Now())
			require.NoError(t, err)
			challenge, err := service.StartLoginVerification(user, "password", nil)
			require.NoError(t, err)
			login := func() error {
				_, _, err := service.VerifyLoginCode(challenge.FlowToken, code, "127.0.0.1", "atomic-code-test")
				return err
			}
			sensitive := func() error {
				fresh, err := model.GetTwoFAByUserId(user.Id)
				if err != nil {
					return err
				}
				return service.VerifyTwoFactorCode(fresh, code)
			}
			first, second := sensitive, login
			if loginFirst {
				first, second = login, sensitive
			}
			require.NoError(t, first())
			require.ErrorIs(t, second(), service.ErrVerificationFailed)
		})
	}
}

func TestTwoFACodeProofRejectsChangedCredentialAndRollsBackUsageFailure(t *testing.T) {
	for _, mutation := range []string{"secret", "locked", "storage"} {
		t.Run(mutation, func(t *testing.T) {
			user, _ := setupSecurityEnrollmentTest(t)
			factor := &model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}
			require.NoError(t, model.DB.Create(factor).Error)
			hash, err := common.HashBackupCode("ABCD-1234")
			require.NoError(t, err)
			backup := model.TwoFABackupCode{UserId: user.Id, CodeHash: hash}
			require.NoError(t, model.DB.Create(&backup).Error)
			proof, err := model.PrepareTwoFACode(factor, "ABCD-1234")
			require.NoError(t, err)
			switch mutation {
			case "secret":
				require.NoError(t, model.DB.Model(factor).Update("secret", "NEWFACTORSECRET").Error)
			case "locked":
				require.NoError(t, model.DB.Model(factor).Update("locked_until", time.Now().Add(time.Minute)).Error)
			case "storage":
				require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register("atomic_factor_failure", func(tx *gorm.DB) {
					if tx.Statement.Table == "two_fas" {
						tx.AddError(errors.New("fixture usage storage failure"))
					}
				}))
				t.Cleanup(func() { _ = model.DB.Callback().Update().Remove("atomic_factor_failure") })
			}
			err = model.DB.Transaction(func(tx *gorm.DB) error { return model.ConsumeTwoFACodeWithTx(tx, proof) })
			require.Error(t, err)
			require.NoError(t, model.DB.First(&backup, backup.Id).Error)
			require.False(t, backup.IsUsed)
		})
	}
}
