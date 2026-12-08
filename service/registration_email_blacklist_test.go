package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmailBlacklistProofBindsTheExactNormalizedOperation(t *testing.T) {
	bind := func(raw string) (VerificationBinding, error) {
		return BindVerificationOperation(VerificationOperation{Scope: VerificationScopeEmailBlacklistManage, Context: []byte(raw)})
	}
	first, err := bind(`{"action":"disable","user_ids":[8,7,7]}`)
	require.NoError(t, err)
	equivalent, err := bind(`{"action":"disable","user_ids":[7,8]}`)
	require.NoError(t, err)
	assert.Equal(t, first, equivalent)
	changed, err := bind(`{"action":"disable","user_ids":[7,9]}`)
	require.NoError(t, err)
	assert.NotEqual(t, first.ContextHash, changed.ContextHash)
	policy, err := bind(`{"action":"policy","emails":[" A.B+tag@Outlook.com "]}`)
	require.NoError(t, err)
	equivalent, err = bind(`{"action":"policy","emails":["a.b+tag@outlook.com"]}`)
	require.NoError(t, err)
	assert.Equal(t, policy, equivalent)
	changed, err = bind(`{"action":"policy","emails":["a.b+different@outlook.com"]}`)
	require.NoError(t, err)
	assert.NotEqual(t, policy.ContextHash, changed.ContextHash)
	_, err = bind(`{"action":"policy","emails":[]}`)
	require.NoError(t, err, "an explicitly empty list clears the policy")
	for _, raw := range []string{
		`{}`, `{"action":"policy"}`, `{"action":"policy","emails":null}`,
		`{"action":"policy","emails":["bad"]}`,
		`{"action":"policy","emails":[],"extra":true}`,
		`{"action":"delete","emails":[]}`,
		`{"action":"disable","user_ids":[]}`,
		`{"action":"disable","user_ids":[0]}`,
		`{"action":"disable","user_ids":[-1]}`,
		`{"action":"disable","user_ids":[1],"emails":[]}`,
	} {
		_, err := bind(raw)
		require.ErrorIs(t, err, ErrVerificationContextInvalid, raw)
	}
}

func TestEmailBlacklistManagementPreservesFactorAndAdministratorPolicy(t *testing.T) {
	previousPassword := common.PasswordLoginEnabled
	common.PasswordLoginEnabled = true
	t.Cleanup(func() { common.PasswordLoginEnabled = previousPassword })
	for _, role := range []int{common.RoleAdminUser, common.RoleRootUser} {
		methods, err := securityVerificationPolicy(VerificationScopeEmailBlacklistManage, model.UserVerificationState{Role: role, HasPassword: true})
		require.NoError(t, err)
		require.Len(t, methods, 1)
		assert.Equal(t, VerificationMethodPassword, methods[0].Method)
		methods, err = securityVerificationPolicy(VerificationScopeEmailBlacklistManage, model.UserVerificationState{Role: role, HasPassword: true, HasTwoFA: true})
		require.NoError(t, err)
		require.Len(t, methods, 1)
		assert.Equal(t, VerificationMethodTwoFA, methods[0].Method)
	}
	_, err := securityVerificationPolicy(VerificationScopeEmailBlacklistManage, model.UserVerificationState{Role: common.RoleCommonUser, HasPassword: true})
	require.ErrorIs(t, err, ErrVerificationForbidden)
	_, err = securityVerificationPolicy(VerificationScopeEmailBlacklistManage, model.UserVerificationState{Role: common.RoleRootUser, SubsiteID: 3, HasPassword: true})
	require.ErrorIs(t, err, ErrVerificationForbidden)
}
