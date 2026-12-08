package service

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

const LoginVerificationTTL = 5 * time.Minute

type LoginChallenge struct {
	RequireVerification bool                       `json:"require_verification"`
	FlowToken           string                     `json:"flow_token"`
	ExpiresAt           int64                      `json:"expires_at"`
	Methods             []VerificationMethodOption `json:"methods"`
}

// LegacyGitHubMigration is a GitHub binding rewrite from the stored login name
// to the numeric account ID. On the login path it waits for the login
// verification and is written in the transaction that issues the session.
type LegacyGitHubMigration struct {
	GitHubID string
	LegacyID string
}

// loginFlowPayload stays comparable; completion compares it with the bound copy.
type loginFlowPayload struct {
	AuthVersion     int64  `json:"auth_version"`
	LoginMethod     string `json:"login_method"`
	TwoFAVerified   bool   `json:"two_fa_verified,omitempty"`
	PasskeyVerified bool   `json:"passkey_verified,omitempty"`
	// The GitHub binding rewrite waiting for this verification, if any.
	PendingGitHubID       string `json:"pending_github_id,omitempty"`
	PendingGitHubLegacyID string `json:"pending_github_legacy_id,omitempty"`
}

// LoginVerification is server-owned state read from a primary-authenticated flow.
// It is never constructed from a user ID or an authentication claim in a request.
type LoginVerification struct {
	Flow    *model.AuthFlow
	State   *model.UserVerificationState
	payload loginFlowPayload
}

func StartLoginVerification(user *model.User, loginMethod string, migration *LegacyGitHubMigration) (*LoginChallenge, error) {
	if user == nil || user.Id <= 0 || user.AuthVersion <= 0 || loginMethod == "" {
		return nil, model.ErrAuthFlowInvalid
	}
	state, err := model.GetUserVerificationState(user.Id)
	if err != nil {
		return nil, err
	}
	if state.SubsiteID != user.SubsiteID || state.Status != common.UserStatusEnabled || state.AuthVersion != user.AuthVersion {
		return nil, model.ErrUserSessionInactive
	}
	payload := loginFlowPayload{AuthVersion: state.AuthVersion, LoginMethod: loginMethod, PasskeyVerified: loginMethod == VerificationMethodPasskey}
	methods, err := remainingLoginFactors(*state, payload)
	if err != nil || len(methods) == 0 {
		if err == nil && migration != nil {
			// The rewrite is written only after a verification, so a login that
			// no longer requires one cannot carry it.
			return nil, ErrVerificationUnavailable
		}
		return nil, err
	}
	available := false
	for _, method := range methods {
		available = available || method.Available
	}
	if !available {
		return nil, ErrVerificationUnavailable
	}
	if migration != nil {
		payload.PendingGitHubID, payload.PendingGitHubLegacyID = migration.GitHubID, migration.LegacyID
	}
	encoded, err := common.Marshal(payload)
	if err != nil {
		return nil, err
	}
	expiresAt := time.Now().Add(LoginVerificationTTL)
	token, _, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose: model.AuthFlowPurposeLoginVerification, UserId: user.Id, SubsiteID: user.SubsiteID,
		Payload: string(encoded), ExpiresAt: expiresAt,
	})
	if err != nil {
		return nil, err
	}
	return &LoginChallenge{RequireVerification: true, FlowToken: token, ExpiresAt: expiresAt.Unix(), Methods: methods}, nil
}

func RequireLoginVerification(token, method string) (*LoginVerification, error) {
	flow, err := model.GetAuthFlow(token, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeLoginVerification})
	if err != nil {
		return nil, err
	}
	var payload loginFlowPayload
	if err := common.UnmarshalJsonStr(flow.Payload, &payload); err != nil || payload.AuthVersion <= 0 || payload.LoginMethod == "" {
		return nil, model.ErrAuthFlowInvalid
	}
	state, err := model.GetUserVerificationState(flow.UserId)
	if err != nil {
		return nil, err
	}
	if state.SubsiteID != flow.SubsiteID || state.Status != common.UserStatusEnabled || state.AuthVersion != payload.AuthVersion {
		return nil, model.ErrUserSessionInactive
	}
	if err := requireLoginVerificationMethod(state, method); err != nil {
		return nil, err
	}
	if method == VerificationMethodTwoFA && payload.TwoFAVerified || method == VerificationMethodPasskey && payload.PasskeyVerified {
		return nil, ErrProofMethod
	}
	return &LoginVerification{Flow: flow, State: state, payload: payload}, nil
}

func remainingLoginFactors(state model.UserVerificationState, payload loginFlowPayload) ([]VerificationMethodOption, error) {
	methods, err := securityVerificationPolicy(VerificationScopeLogin, state)
	if err != nil {
		return nil, err
	}
	remaining := make([]VerificationMethodOption, 0, len(methods))
	for _, method := range methods {
		if method.Method == VerificationMethodTwoFA && payload.TwoFAVerified || method.Method == VerificationMethodPasskey && payload.PasskeyVerified {
			continue
		}
		remaining = append(remaining, method)
	}
	return remaining, nil
}

func requireLoginVerificationMethod(state *model.UserVerificationState, method string) error {
	methods, err := securityVerificationPolicy(VerificationScopeLogin, *state)
	if err != nil {
		return err
	}
	for _, option := range methods {
		if option.Method != method {
			continue
		}
		if !option.Available {
			return ErrVerificationUnavailable
		}
		return nil
	}
	return ErrProofMethod
}

func VerifyLoginCode(token, code, ip, userAgent string) (*AuthBundle, *LegacyGitHubMigration, error) {
	verification, err := RequireLoginVerification(token, VerificationMethodTwoFA)
	if err != nil {
		return nil, nil, err
	}
	twoFA, err := model.GetTwoFAByUserId(verification.State.UserID)
	if err != nil {
		return nil, nil, err
	}
	if twoFA != nil && twoFA.IsLocked() {
		return nil, nil, ErrVerificationLocked
	}
	proof, err := model.PrepareTwoFACode(twoFA, code)
	if errors.Is(err, model.ErrTwoFACodeInvalid) {
		return nil, nil, ErrVerificationFailed
	}
	if err != nil {
		return nil, nil, err
	}
	return completeLoginVerification(token, verification, VerificationMethodTwoFA, ip, userAgent, proof)
}

// CompleteLoginVerification must only run after a concrete factor ceremony.
// Recheck the bound version and method while consuming the flow and creating the
// session atomically; a different request cannot reuse this authorization. The
// returned migration is non-nil when the flow's pending GitHub binding rewrite
// was written together with the session.
func CompleteLoginVerification(token string, verification *LoginVerification, method, ip, userAgent string) (*AuthBundle, *LegacyGitHubMigration, error) {
	return completeLoginVerification(token, verification, method, ip, userAgent, nil)
}

func completeLoginVerification(token string, verification *LoginVerification, method, ip, userAgent string, proof *model.TwoFACodeProof) (*AuthBundle, *LegacyGitHubMigration, error) {
	if verification == nil || verification.Flow == nil || verification.State == nil {
		return nil, nil, model.ErrAuthFlowInvalid
	}
	session, refreshSecret, err := newLoginSession(verification.State.UserID, verification.payload.AuthVersion, verification.payload.LoginMethod, ip, userAgent)
	if err != nil {
		return nil, nil, err
	}
	session.SubsiteID = verification.Flow.SubsiteID
	var migration *LegacyGitHubMigration
	var remaining []VerificationMethodOption
	nextToken, nextFlow, err := model.AdvanceUserSessionFromLoginFlow(token, session, func(tx *gorm.DB, flow *model.AuthFlow, state *model.UserVerificationState) (*model.AuthFlowCreate, error) {
		var payload loginFlowPayload
		if flow.Id != verification.Flow.Id || common.UnmarshalJsonStr(flow.Payload, &payload) != nil || payload != verification.payload {
			return nil, model.ErrAuthFlowInvalid
		}
		if err := requireLoginVerificationMethod(state, method); err != nil {
			return nil, err
		}
		if method == VerificationMethodTwoFA {
			if err := model.ConsumeTwoFACodeWithTx(tx, proof); err != nil {
				if errors.Is(err, model.ErrTwoFACodeInvalid) {
					return nil, ErrVerificationFailed
				}
				return nil, err
			}
			payload.TwoFAVerified = true
		} else if method == VerificationMethodPasskey {
			payload.PasskeyVerified = true
		}
		remaining, err = remainingLoginFactors(*state, payload)
		if err != nil {
			return nil, err
		}
		if len(remaining) > 0 {
			encoded, err := common.Marshal(payload)
			if err != nil {
				return nil, err
			}
			return &model.AuthFlowCreate{Purpose: model.AuthFlowPurposeLoginVerification, UserId: state.UserID, SubsiteID: state.SubsiteID, Payload: string(encoded), ExpiresAt: flow.ExpiresAt}, nil
		}
		if payload.PendingGitHubID == "" {
			return nil, nil
		}
		// A binding that was relinked while the challenge was open is left as it
		// is and the login continues without the rewrite.
		written, err := model.MigrateLegacyGitHubBindingWithTx(tx, state.UserID, payload.PendingGitHubLegacyID, payload.PendingGitHubID)
		if err != nil {
			return nil, err
		}
		if written {
			migration = &LegacyGitHubMigration{GitHubID: payload.PendingGitHubID, LegacyID: payload.PendingGitHubLegacyID}
		}
		return nil, nil
	})
	if err != nil {
		return nil, nil, err
	}
	if nextFlow != nil {
		return &AuthBundle{Challenge: &LoginChallenge{RequireVerification: true, FlowToken: nextToken, ExpiresAt: nextFlow.ExpiresAt.Unix(), Methods: remaining}}, nil, nil
	}
	bundle, err := issueAuthBundle(session, session.SID+"."+refreshSecret, true)
	if err != nil {
		_, _ = model.RevokeUserSession(session.UserID, session.SID, "token_issue_failed")
		return nil, nil, err
	}
	return bundle, migration, nil
}
