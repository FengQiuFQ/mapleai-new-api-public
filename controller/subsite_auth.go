package controller

import (
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
)

// Provider account identifiers are meaningful only inside the site where the
// authorization ceremony started. Generic providers retain their existing
// per-provider uniqueness constraint in addition to this tenant boundary.
func findOAuthUserInSubsite(provider oauth.Provider, providerUserID string, subsiteID int) (*model.User, error) {
	if custom, ok := provider.(*oauth.GenericOAuthProvider); ok {
		user, err := model.GetUserByOAuthBindingInSubsite(custom.GetProviderId(), providerUserID, subsiteID)
		if err == nil && user.DeletedAt.Valid {
			return nil, &OAuthUserDeletedError{}
		}
		return user, err
	}
	query := model.QueryUserByProviderSubject(model.DB.Unscoped(), provider.ProviderUserIDColumn(), providerUserID, subsiteID)
	var user model.User
	if err := query.First(&user).Error; err != nil {
		return nil, err
	}
	if user.DeletedAt.Valid {
		return nil, &OAuthUserDeletedError{}
	}
	return &user, nil
}
