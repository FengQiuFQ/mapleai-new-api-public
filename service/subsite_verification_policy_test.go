package service

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubsiteManagementRequiresEnrolledStrongFactor(t *testing.T) {
	for _, state := range []model.UserVerificationState{{Role: common.RoleRootUser}, {Role: common.RoleRootUser, HasPassword: true}, {Role: common.RoleCommonUser, HasPassword: true}} {
		_, err := securityVerificationPolicy(VerificationScopeSubsiteManage, state)
		require.ErrorIs(t, err, ErrVerificationUnavailable)
	}
	for _, state := range []model.UserVerificationState{{HasPassword: true, HasTwoFA: true}, {HasPasskey: true}, {HasTwoFA: true, HasPasskey: true}, {HasTwoFA: true, TwoFALocked: true}} {
		methods, err := securityVerificationPolicy(VerificationScopeSubsiteManage, state)
		require.NoError(t, err)
		require.NotEmpty(t, methods)
		for _, method := range methods {
			assert.Contains(t, []string{VerificationMethodTwoFA, VerificationMethodPasskey}, method.Method)
			if state.TwoFALocked && method.Method == VerificationMethodTwoFA {
				assert.False(t, method.Available)
			}
		}
	}
}

func TestSubsiteManagementProofBindsCompleteOperation(t *testing.T) {
	operation := SubsiteManageContext{SubsiteID: 7, Action: "transfer", TargetID: 11, Revision: 2, Digest: strings.Repeat("a", 64)}
	bind := func(input SubsiteManageContext) VerificationBinding {
		raw, err := common.Marshal(input)
		require.NoError(t, err)
		binding, err := BindVerificationOperation(VerificationOperation{Scope: VerificationScopeSubsiteManage, Context: raw})
		require.NoError(t, err)
		return binding
	}
	before := bind(operation)
	for field := 0; field < 5; field++ {
		changed := operation
		switch field {
		case 0:
			changed.SubsiteID++
		case 1:
			changed.Action = "reclaim"
		case 2:
			changed.TargetID++
		case 3:
			changed.Revision++
		case 4:
			changed.Digest = strings.Repeat("b", 64)
		}
		assert.NotEqual(t, before.ContextHash, bind(changed).ContextHash)
	}
	for _, raw := range []string{
		`{"subsite_id":7,"action":"transfer","target_id":11,"revision":2}`,
		`{"subsite_id":7,"action":"unknown","target_id":11,"revision":2,"digest":"` + strings.Repeat("a", 64) + `"}`,
		`{"subsite_id":7,"action":"transfer","target_id":11,"revision":2,"digest":"` + strings.Repeat("A", 64) + `"}`,
		`{"subsite_id":7,"action":"transfer","target_id":11,"revision":2,"digest":"` + strings.Repeat("a", 64) + `","extra":true}`,
	} {
		_, err := BindVerificationOperation(VerificationOperation{Scope: VerificationScopeSubsiteManage, Context: []byte(raw)})
		require.ErrorIs(t, err, ErrVerificationContextInvalid)
	}
}
