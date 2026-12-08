package service

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestCryptoMerchantProofBindsExactBodyAndAction(t *testing.T) {
	base, err := CryptoMerchantOperation("configure", "", []byte(`{"configuration":{},"secret":"fixture-secret","clear_secret":false}`))
	require.NoError(t, err)
	first, err := BindVerificationOperation(base)
	require.NoError(t, err)
	require.NotContains(t, string(base.Context), "fixture-secret")
	changed, err := CryptoMerchantOperation("configure", "", []byte(`{"configuration":{},"secret":"changed","clear_secret":false}`))
	require.NoError(t, err)
	second, err := BindVerificationOperation(changed)
	require.NoError(t, err)
	require.NotEqual(t, first.ContextHash, second.ContextHash)
	retry, err := CryptoMerchantOperation("retry", strings.Repeat("1", 32), []byte(`{}`))
	require.NoError(t, err)
	retry2, err := CryptoMerchantOperation("retry", strings.Repeat("2", 32), []byte(`{}`))
	require.NoError(t, err)
	third, err := BindVerificationOperation(retry)
	require.NoError(t, err)
	fourth, err := BindVerificationOperation(retry2)
	require.NoError(t, err)
	require.NotEqual(t, third.ContextHash, fourth.ContextHash)
	for _, input := range []struct{ action, id, body string }{
		{"retry", strings.Repeat("1", 32), `{"provider_checked":true}`},
		{"close_review", strings.Repeat("1", 32), `{"provider_checked":false}`},
		{"close_review", strings.Repeat("1", 32), `{"provider_checked":true,"extra":1}`},
		{"configure", "", `{"configuration":{},"secret":"x"}`},
		{"configure", strings.Repeat("1", 32), `{"configuration":{},"secret":"x","clear_secret":false}`},
		{"retry", "INVALID", `{}`},
		{"unknown", "", `{}`},
		{"retry", strings.Repeat("1", 32), `null`},
	} {
		_, err := CryptoMerchantOperation(input.action, input.id, []byte(input.body))
		require.Error(t, err, input.action+input.body)
	}
}

func TestCryptoMerchantPolicyRequiresMainSiteRoot(t *testing.T) {
	for _, scope := range []string{VerificationScopeCryptoMerchantManage, VerificationScopePaymentEventReplay, VerificationScopeRequestCapture, VerificationScopeSmallRequest} {
		for _, state := range []model.UserVerificationState{
			{Role: common.RoleCommonUser, HasPassword: true},
			{Role: common.RoleAdminUser, HasPassword: true},
			{Role: common.RoleRootUser, SubsiteID: 7, HasPassword: true},
		} {
			_, err := securityVerificationPolicy(scope, state)
			require.ErrorIs(t, err, ErrVerificationForbidden)
		}
		methods, err := securityVerificationPolicy(scope, model.UserVerificationState{Role: common.RoleRootUser, HasPassword: true})
		require.NoError(t, err)
		require.Equal(t, VerificationMethodPassword, methods[0].Method)
		methods, err = securityVerificationPolicy(scope, model.UserVerificationState{Role: common.RoleRootUser, HasPassword: true, HasTwoFA: true})
		require.NoError(t, err)
		require.Len(t, methods, 1)
		require.Equal(t, VerificationMethodTwoFA, methods[0].Method)
	}
}
