package service

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestTokenSecretOperationBindsExactVersionActionAndBody(t *testing.T) {
	operation := TokenSecretOperation(17, 4, "seal", []byte(`{"version":1}`))
	bound, err := BindVerificationOperation(operation)
	require.NoError(t, err)
	require.NotEmpty(t, bound.ContextHash)
	for _, changed := range []VerificationOperation{
		TokenSecretOperation(18, 4, "seal", []byte(`{"version":1}`)),
		TokenSecretOperation(17, 5, "seal", []byte(`{"version":1}`)),
		TokenSecretOperation(17, 4, "read", []byte(`{"version":1}`)),
		TokenSecretOperation(17, 4, "seal", []byte(`{"version":1} `)),
	} {
		next, err := BindVerificationOperation(changed)
		require.NoError(t, err)
		require.NotEqual(t, bound.ContextHash, next.ContextHash)
	}
}

func TestTokenSecretOperationRejectsMalformedAndUnexpectedContext(t *testing.T) {
	valid := TokenSecretOperation(17, 4, "read", []byte(`{}`))
	for _, invalid := range []string{
		strings.Replace(string(valid.Context), `"token_id":17`, `"token_id":0`, 1),
		strings.Replace(string(valid.Context), `"credential_version":4`, `"credential_version":0`, 1),
		strings.Replace(string(valid.Context), `"read"`, `"export"`, 1),
		strings.TrimSuffix(string(valid.Context), "}") + `,"extra":true}`,
		`{"token_id":17,"credential_version":4,"action":"read","digest":"` + strings.Repeat("G", 64) + `"}`,
	} {
		_, err := BindVerificationOperation(VerificationOperation{Scope: VerificationScopeTokenSecretManage, Context: []byte(invalid)})
		require.ErrorIs(t, err, ErrVerificationContextInvalid, invalid)
	}
}

func TestTokenSecretVerificationRejectsMachineIdentityBeforeLookup(t *testing.T) {
	identity := AuthIdentity{UserID: 7, SessionID: model.AccessTokenSessionID(13), UserAuthVersion: 1, SessionVersion: 1}
	_, err := GetVerificationRequirements(identity, VerificationScopeTokenSecretManage)
	require.ErrorIs(t, err, ErrVerificationForbidden)
	_, err = securityVerificationPolicy(VerificationScopeTokenSecretManage, model.UserVerificationState{Status: common.UserStatusEnabled, HasPassword: true})
	require.NoError(t, err)
}
