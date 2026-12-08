package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/require"
)

func bindCreateOperation(t *testing.T, operation VerificationOperation) (any, error) {
	t.Helper()
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(operation.Context, &fields))
	return BindTokenCreateVerificationOperation(operation, fields)
}

func TestTokenCreateVerificationOperationBinding(t *testing.T) {
	create := TokenCreateOperation("create", nil, 3, []byte(`{"name":"fixture"}`))
	bound, err := bindCreateOperation(t, create)
	require.NoError(t, err)
	context := bound.(TokenCreateVerificationContext)
	require.Empty(t, context.TokenIDs)
	require.Empty(t, context.CredentialVersions)
	require.Equal(t, int64(3), context.PreferenceVersion)
	require.Len(t, context.Digest, 64)
	other := TokenCreateOperation("create", nil, 3, []byte(`{ "name":"fixture"}`))
	otherBound, err := bindCreateOperation(t, other)
	require.NoError(t, err)
	require.NotEqual(t, context.Digest, otherBound.(TokenCreateVerificationContext).Digest, "proofs bind the exact transmitted bytes")
	rotation := TokenCreateOperation("rotate", []int{9, 4}, 2, []byte(`{}`), 7, 3)
	bound, err = bindCreateOperation(t, rotation)
	require.NoError(t, err)
	require.Equal(t, []int{4, 9}, bound.(TokenCreateVerificationContext).TokenIDs)
	require.Equal(t, []int64{3, 7}, bound.(TokenCreateVerificationContext).CredentialVersions)
	invalid := []VerificationOperation{
		TokenCreateOperation("other", nil, 0, []byte(`{}`)),
		TokenCreateOperation("create", []int{1}, 0, []byte(`{}`)),
		TokenCreateOperation("create", nil, -1, []byte(`{}`)),
		TokenCreateOperation("create", nil, 0, []byte(`{}`), 1),
		TokenCreateOperation("rotate", nil, 0, []byte(`{}`)),
		TokenCreateOperation("rotate", []int{1}, 0, []byte(`{}`)),
		TokenCreateOperation("rotate", []int{0}, 0, []byte(`{}`), 1),
		TokenCreateOperation("rotate", []int{1}, 0, []byte(`{}`), 0),
		TokenCreateOperation("rotate", []int{1, 1}, 0, []byte(`{}`), 1, 2),
	}
	for _, operation := range invalid {
		_, err = bindCreateOperation(t, operation)
		require.ErrorIs(t, err, ErrVerificationContextInvalid)
	}
	for _, mutation := range []func(map[string]json.RawMessage){
		func(fields map[string]json.RawMessage) { fields["extra"] = json.RawMessage(`true`) },
		func(fields map[string]json.RawMessage) { delete(fields, "preference_version") },
		func(fields map[string]json.RawMessage) {
			fields["digest"] = json.RawMessage(`"` + strings.Repeat("A", 64) + `"`)
		},
		func(fields map[string]json.RawMessage) {
			fields["digest"] = json.RawMessage(`"` + strings.Repeat("g", 64) + `"`)
		},
	} {
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(create.Context, &fields))
		mutation(fields)
		raw, err := json.Marshal(fields)
		require.NoError(t, err)
		_, err = BindTokenCreateVerificationOperation(VerificationOperation{Scope: VerificationScopeTokenCreate, Context: raw}, fields)
		require.ErrorIs(t, err, ErrVerificationContextInvalid)
	}
}

func TestTokenCreateVerificationPreferenceBinding(t *testing.T) {
	for _, mode := range []string{"auto", "on", "off"} {
		bound, err := bindCreateOperation(t, TokenCreatePreferenceOperation(mode, 4))
		require.NoError(t, err)
		require.Equal(t, TokenCreatePreferenceContext{Mode: mode, ExpectedVersion: 4}, bound)
	}
	for _, operation := range []VerificationOperation{TokenCreatePreferenceOperation("ON", 0), TokenCreatePreferenceOperation("off", -1), TokenCreatePreferenceOperation("other", 0)} {
		_, err := bindCreateOperation(t, operation)
		require.ErrorIs(t, err, ErrVerificationContextInvalid)
	}
}

func TestTokenCreateVerificationLocalFactorPolicy(t *testing.T) {
	oldPassword := common.PasswordLoginEnabled
	passkeys := system_setting.GetPasskeySettings()
	oldPasskey := passkeys.Enabled
	common.PasswordLoginEnabled = true
	passkeys.Enabled = true
	t.Cleanup(func() { common.PasswordLoginEnabled = oldPassword; passkeys.Enabled = oldPasskey })
	methods, err := TokenCreateVerificationMethods(model.UserVerificationState{HasPassword: true, HasTwoFA: true, HasPasskey: true})
	require.NoError(t, err)
	require.Equal(t, []VerificationMethodOption{{Method: VerificationMethodPassword, Available: true}, {Method: VerificationMethodTwoFA, Available: true}, {Method: VerificationMethodPasskey, Available: true}}, methods)
	methods, err = TokenCreateVerificationMethods(model.UserVerificationState{HasTwoFA: true, TwoFALocked: true})
	require.NoError(t, err)
	require.Len(t, methods, 1)
	require.False(t, methods[0].Available)
	require.NotEmpty(t, methods[0].Reason)
	common.PasswordLoginEnabled = false
	passkeys.Enabled = false
	_, err = TokenCreateVerificationMethods(model.UserVerificationState{HasPassword: true, HasPasskey: true})
	require.ErrorIs(t, err, ErrVerificationUnavailable)
	_, err = TokenCreateVerificationMethods(model.UserVerificationState{})
	require.ErrorIs(t, err, ErrVerificationUnavailable)
}
