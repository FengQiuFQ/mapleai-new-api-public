package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTeamAndWalletProofsBindExactOperation(t *testing.T) {
	wallet := TeamWalletContext{TeamID: 7, Action: "withdraw", Amount: 50, RefID: "withdraw-one"}
	raw, err := common.Marshal(wallet)
	require.NoError(t, err)
	first, err := BindVerificationOperation(VerificationOperation{Scope: VerificationScopeTeamWallet, Context: raw})
	require.NoError(t, err)
	for _, changed := range []TeamWalletContext{{TeamID: 8, Action: wallet.Action, Amount: wallet.Amount, RefID: wallet.RefID}, {TeamID: 7, Action: "deposit", Amount: 50, RefID: wallet.RefID}, {TeamID: 7, Action: wallet.Action, Amount: 51, RefID: wallet.RefID}, {TeamID: 7, Action: wallet.Action, Amount: wallet.Amount, RefID: "another"}, {TeamID: 7, Action: wallet.Action, Amount: wallet.Amount, RefID: wallet.RefID, Note: "changed"}} {
		body, err := common.Marshal(changed)
		require.NoError(t, err)
		binding, err := BindVerificationOperation(VerificationOperation{Scope: VerificationScopeTeamWallet, Context: body})
		require.NoError(t, err)
		assert.NotEqual(t, first.ContextHash, binding.ContextHash)
	}
	grant := TeamKeyContext{TeamID: 7, Action: "create", Grant: TeamTokenGrant{Name: "project", Status: 1, ExpiredTime: -1, RemainQuota: 50}}
	raw, err = common.Marshal(grant)
	require.NoError(t, err)
	before, err := BindVerificationOperation(VerificationOperation{Scope: VerificationScopeTeamKey, Context: raw})
	require.NoError(t, err)
	grant.Grant.UnlimitedQuota = true
	raw, err = common.Marshal(grant)
	require.NoError(t, err)
	after, err := BindVerificationOperation(VerificationOperation{Scope: VerificationScopeTeamKey, Context: raw})
	require.NoError(t, err)
	assert.NotEqual(t, before.ContextHash, after.ContextHash)
	for _, test := range []struct{ scope, context string }{
		{VerificationScopeTeamWallet, `{"team_id":7,"action":"withdraw","amount":-1,"ref_id":"one","note":""}`},
		{VerificationScopeTeamWallet, `{"team_id":7,"action":"withdraw","amount":1,"ref_id":"one","note":"","extra":true}`},
		{VerificationScopeTeamWallet, `{"team_id":7,"action":"withdraw","amount":1,"ref_id":"one"}`},
		{VerificationScopeTeamOwnership, `{"team_id":7,"action":"dissolve","target_id":8}`},
		{VerificationScopeRegistrationInvitationManage, `{"action":"policy","required":null}`},
		{VerificationScopeRegistrationInvitationManage, `{"action":"delete","invitation_id":7,"expected_version":1,"required":false}`},
		{VerificationScopeCryptoWalletManage, `{"action":"wallet_import","resource":"global","revision":0,"digest":"secret"}`},
	} {
		t.Run(test.scope+test.context, func(t *testing.T) {
			_, err := BindVerificationOperation(VerificationOperation{Scope: test.scope, Context: []byte(test.context)})
			require.ErrorIs(t, err, ErrVerificationContextInvalid)
		})
	}
}

func TestSensitiveManagementScopesPreserveFactorPolicy(t *testing.T) {
	for _, scope := range []string{VerificationScopeTeamWallet, VerificationScopeTeamOwnership, VerificationScopeTeamKey, VerificationScopeRegistrationInvitationManage, VerificationScopeCryptoWalletManage} {
		methods, err := securityVerificationPolicy(scope, model.UserVerificationState{Role: common.RoleRootUser, HasPassword: true})
		require.NoError(t, err)
		require.Len(t, methods, 1)
		assert.Equal(t, VerificationMethodPassword, methods[0].Method)
		methods, err = securityVerificationPolicy(scope, model.UserVerificationState{Role: common.RoleRootUser, HasPassword: true, HasTwoFA: true})
		require.NoError(t, err)
		require.Len(t, methods, 1)
		assert.Equal(t, VerificationMethodTwoFA, methods[0].Method)
	}
	for _, scope := range []string{VerificationScopeRegistrationInvitationManage, VerificationScopeCryptoWalletManage} {
		_, err := securityVerificationPolicy(scope, model.UserVerificationState{Role: common.RoleCommonUser, HasPassword: true})
		require.ErrorIs(t, err, ErrVerificationForbidden)
	}
	_, err := securityVerificationPolicy(VerificationScopeRegistrationInvitationManage, model.UserVerificationState{Role: common.RoleAdminUser, HasPassword: true})
	require.NoError(t, err)
	_, err = securityVerificationPolicy(VerificationScopeCryptoWalletManage, model.UserVerificationState{Role: common.RoleAdminUser, HasPassword: true})
	require.ErrorIs(t, err, ErrVerificationForbidden)
}
