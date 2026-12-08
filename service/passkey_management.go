package service

import (
	"github.com/QuantumNous/new-api/model"
)

// RevokePasskey keeps the last-login-method decision with the credential
// deletion, under the same session/user transaction as the auth-version change.
func RevokePasskey(identity AuthIdentity, credentialID int) error {
	enabled, err := AccountLoginMethodsForTenant(identity.SubsiteID)
	if err != nil {
		return err
	}
	return model.RevokePasskeyForSession(identity, credentialID, enabled)
}
