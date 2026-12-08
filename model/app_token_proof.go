package model

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const AuthFlowPurposeAppTokenProof = "app_token_proof"

// AppTokenProof is sealed by AuthFlow's existing payload serializer. Only the
// operation digest is retained; the requested key and original body are absent.
type AppTokenProof struct {
	Identity          AuthSessionIdentity `json:"identity"`
	Browser           AuthSessionIdentity `json:"browser"`
	Operation         string              `json:"operation"`
	PreferenceVersion int64               `json:"preference_version"`
	Status            string              `json:"status"`
	Method            string              `json:"method"`
	PollInterval      int64               `json:"poll_interval"`
	NextPollAt        int64               `json:"next_poll_at"`
}

func validateAppTokenProofWithTx(tx *gorm.DB, request *AppTokenProof) error {
	if _, machine := ParseAccessTokenSessionID(request.Identity.SessionID); machine {
		return ErrUserSessionInactive
	}
	if err := ValidateAuthSessionWithTx(tx, request.Identity); err != nil {
		return err
	}
	preference, err := tokenCreatePreferenceTx(tx, request.Identity.UserID, request.Identity.SubsiteID)
	if err != nil {
		return err
	}
	if preference.Version != request.PreferenceVersion {
		return ErrTokenCreateVerificationConflict
	}
	if request.Browser.SessionID != "" {
		if request.Browser.UserID != request.Identity.UserID || request.Browser.SubsiteID != request.Identity.SubsiteID || request.Browser.UserAuthVersion != request.Identity.UserAuthVersion {
			return ErrUserSessionInactive
		}
		return ValidateAuthSessionWithTx(tx, request.Browser)
	}
	return nil
}

func CreateAppTokenProof(ctx context.Context, request *AppTokenProof, expiresAt time.Time) (string, error) {
	var token string
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := validateAppTokenProofWithTx(tx, request); err != nil {
			return err
		}
		payload, err := common.Marshal(request)
		if err != nil {
			return err
		}
		token, _, err = createAuthFlowWithTx(tx, AuthFlowCreate{Purpose: AuthFlowPurposeAppTokenProof, SubsiteID: request.Identity.SubsiteID, UserId: request.Identity.UserID, SessionId: request.Identity.SessionID, Payload: string(payload), ExpiresAt: expiresAt})
		return err
	})
	return token, err
}

// WithAppTokenProof serializes decisions, cancellation and polling on the same
// flow. Its first statement also obtains SQLite's write lock before any read.
// Callback failure rolls back both the decision and any issued/consumed proof.
func WithAppTokenProof(ctx context.Context, token string, tenant int, enabled TokenCreateVerificationAvailability, fn func(*gorm.DB, *AuthFlow, *AppTokenProof) error) error {
	if len(token) != 43 {
		return ErrAuthFlowInvalid
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		match := AuthFlowMatch{Purpose: AuthFlowPurposeAppTokenProof, SubsiteID: &tenant}
		query := applyAuthFlowMatch(tx.Model(&AuthFlow{}), token, match)
		if err := query.UpdateColumn("expires_at", gorm.Expr("expires_at")).Error; err != nil {
			return err
		}
		var flow AuthFlow
		if err := applyAuthFlowMatch(lockForUpdate(tx), token, match).First(&flow).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAuthFlowInvalid
			}
			return err
		}
		if flow.ConsumedAt != nil {
			return ErrAuthFlowConsumed
		}
		if !flow.ExpiresAt.After(time.Now()) {
			return ErrAuthFlowExpired
		}
		var request AppTokenProof
		if common.UnmarshalJsonStr(flow.Payload, &request) != nil || request.Identity.UserID != flow.UserId || request.Identity.SessionID != flow.SessionId || request.Identity.SubsiteID != flow.SubsiteID {
			return ErrAuthFlowInvalid
		}
		if err := validateAppTokenProofWithTx(tx, &request); err != nil {
			return err
		}
		if err := fn(tx, &flow, &request); err != nil {
			return err
		}
		if request.Method != "" {
			factors, err := tokenCreateFactorsTx(tx, request.Identity.UserID, tenant, enabled)
			if err != nil {
				return err
			}
			if !tokenCreateFactorAllowed(factors, request.Method) {
				return ErrTokenCreateVerificationRequired
			}
		}
		payload, err := common.Marshal(request)
		if err != nil {
			return err
		}
		flow.Payload = string(payload)
		return tx.Save(&flow).Error
	})
}

// CreateAuthFlowWithTx supports ceremonies whose one-time handoff and proof
// issuance must commit together.
func CreateAuthFlowWithTx(tx *gorm.DB, input AuthFlowCreate) (string, *AuthFlow, error) {
	return createAuthFlowWithTx(tx, input)
}
