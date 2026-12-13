package model

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	TokenCreateVerificationAuto = "auto"
	TokenCreateVerificationOn   = "on"
	TokenCreateVerificationOff  = "off"
)

var (
	ErrTokenCreateVerificationMode        = errors.New("API key verification mode must be auto, on or off")
	ErrTokenCreateVerificationUnavailable = errors.New("this account has no available API key verification factor")
	ErrTokenCreateVerificationRequired    = errors.New("additional verification is required for this API key operation")
	ErrTokenCreateVerificationConflict    = errors.New("API key verification preferences changed; reload and try again")
)

type TokenCreateVerificationPreference struct {
	UserID    int    `json:"-" gorm:"primaryKey;autoIncrement:false"`
	SubsiteID int    `json:"-" gorm:"primaryKey;autoIncrement:false"`
	Mode      string `json:"mode" gorm:"type:varchar(8);not null"`
	Version   int64  `json:"version" gorm:"not null"`
}

// Availability describes enabled mechanisms, not device readiness. An enrolled
// locked TOTP still makes auto protection required; it is never silently absent.
type TokenCreateVerificationAvailability struct {
	PasswordEnabled bool
	PasskeyEnabled  bool
}

type TokenCreateVerificationFactors struct {
	Password    bool `json:"password"`
	TwoFA       bool `json:"two_fa"`
	Passkey     bool `json:"passkey"`
	TwoFALocked bool `json:"two_fa_locked"`
}

func (f TokenCreateVerificationFactors) Available() bool { return f.Password || f.TwoFA || f.Passkey }
func (f TokenCreateVerificationFactors) Required(mode string) bool {
	switch mode {
	case TokenCreateVerificationOn:
		return f.Available()
	case TokenCreateVerificationOff:
		return false
	default:
		return f.TwoFA || f.Passkey
	}
}

func NormalizeTokenCreateVerificationMode(value string) (string, error) {
	switch mode := strings.ToLower(strings.TrimSpace(value)); mode {
	case TokenCreateVerificationAuto, TokenCreateVerificationOn, TokenCreateVerificationOff:
		return mode, nil
	default:
		return "", ErrTokenCreateVerificationMode
	}
}
func TokenCreateVerificationStrength(mode string) int {
	switch mode {
	case TokenCreateVerificationOn:
		return 2
	case TokenCreateVerificationOff:
		return 0
	default:
		return 1
	}
}

func tokenCreatePreferenceTx(tx *gorm.DB, userID, subsiteID int) (TokenCreateVerificationPreference, error) {
	row := TokenCreateVerificationPreference{UserID: userID, SubsiteID: subsiteID, Mode: TokenCreateVerificationAuto}
	err := tx.Where("user_id = ? AND subsite_id = ?", userID, subsiteID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return row, nil
	}
	if err != nil {
		return row, err
	}
	if row.Mode != TokenCreateVerificationOn && row.Mode != TokenCreateVerificationOff {
		row.Mode = TokenCreateVerificationAuto
	}
	return row, nil
}

func tokenCreateFactorsTx(tx *gorm.DB, userID, subsiteID int, enabled TokenCreateVerificationAvailability) (TokenCreateVerificationFactors, error) {
	state, err := getUserVerificationState(tx, userID, false)
	if err != nil {
		return TokenCreateVerificationFactors{}, err
	}
	if state.SubsiteID != subsiteID {
		return TokenCreateVerificationFactors{}, ErrUserSessionInactive
	}
	return TokenCreateVerificationFactors{Password: enabled.PasswordEnabled && state.HasPassword, TwoFA: state.HasTwoFA, Passkey: enabled.PasskeyEnabled && state.HasPasskey, TwoFALocked: state.TwoFALocked}, nil
}

type TokenCreateVerificationState struct {
	TokenCreateVerificationPreference
	Factors      TokenCreateVerificationFactors `json:"factors"`
	Required     bool                           `json:"required"`
	Configurable bool                           `json:"configurable"`
}

func GetTokenCreateVerificationState(ctx context.Context, identity AuthSessionIdentity, enabled TokenCreateVerificationAvailability) (*TokenCreateVerificationState, error) {
	var state TokenCreateVerificationState
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := ValidateAuthSessionWithTx(tx, identity); err != nil {
			return err
		}
		preference, err := tokenCreatePreferenceTx(tx, identity.UserID, identity.SubsiteID)
		if err != nil {
			return err
		}
		factors, err := tokenCreateFactorsTx(tx, identity.UserID, identity.SubsiteID, enabled)
		if err != nil {
			return err
		}
		state = TokenCreateVerificationState{TokenCreateVerificationPreference: preference, Factors: factors, Required: factors.Required(preference.Mode), Configurable: factors.Available()}
		return nil
	})
	return &state, err
}

type TokenCreateAuthorization struct {
	Identity          AuthSessionIdentity
	PreferenceVersion int64
	Authorization     *AuthFlowAuthorization
	Availability      TokenCreateVerificationAvailability
	ConsoleSession    bool `json:"-"`
}

// WithTokenCreateVerification serializes preference updates, factor mutations
// and issuance under the same current user/session lock. The caller creates or
// rotates the credential inside fn, never after this transaction returns.
func WithTokenCreateVerification(ctx context.Context, authorization *TokenCreateAuthorization, fn func(*gorm.DB) error) error {
	if authorization == nil || fn == nil {
		return ErrTokenCreateVerificationRequired
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := ValidateAuthSessionWithTx(tx, authorization.Identity); err != nil {
			return err
		}
		if authorization.ConsoleSession {
			if _, machine := ParseAccessTokenSessionID(authorization.Identity.SessionID); machine {
				return ErrUserSessionInactive
			}
			return fn(tx)
		}
		preference, err := tokenCreatePreferenceTx(tx, authorization.Identity.UserID, authorization.Identity.SubsiteID)
		if err != nil {
			return err
		}
		if preference.Version != authorization.PreferenceVersion {
			return ErrTokenCreateVerificationConflict
		}
		factors, err := tokenCreateFactorsTx(tx, authorization.Identity.UserID, authorization.Identity.SubsiteID, authorization.Availability)
		if err != nil {
			return err
		}
		proof := authorization.Authorization
		if proof != nil {
			if proof.AuthSessionIdentity != authorization.Identity || proof.ProofID <= 0 || proof.Scope != "token.create" || !tokenCreateFactorAllowed(factors, proof.Method) {
				return ErrTokenCreateVerificationRequired
			}
		} else if factors.Required(preference.Mode) {
			return ErrTokenCreateVerificationRequired
		}
		if proof != nil {
			if err := ConsumePreparedProofWithTx(tx, proof); err != nil {
				return err
			}
		}
		return fn(tx)
	})
}

func tokenCreateFactorAllowed(factors TokenCreateVerificationFactors, method string) bool {
	switch method {
	case "password":
		return factors.Password
	case "2fa":
		return factors.TwoFA && !factors.TwoFALocked
	case "passkey":
		return factors.Passkey
	default:
		return false
	}
}

type TokenCreateVerificationChange struct {
	State   TokenCreateVerificationState `json:"state"`
	From    string                       `json:"from"`
	Changed bool                         `json:"changed"`
	Relaxed bool                         `json:"relaxed"`
	Method  string                       `json:"method,omitempty"`
}

func SetTokenCreateVerificationPreference(ctx context.Context, identity AuthSessionIdentity, mode string, version int64, proof *AuthFlowAuthorization, enabled TokenCreateVerificationAvailability) (*TokenCreateVerificationChange, error) {
	target, err := NormalizeTokenCreateVerificationMode(mode)
	if err != nil || version < 0 {
		if err == nil {
			err = ErrTokenCreateVerificationConflict
		}
		return nil, err
	}
	var change TokenCreateVerificationChange
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := ValidateAuthSessionWithTx(tx, identity); err != nil {
			return err
		}
		current, err := tokenCreatePreferenceTx(tx, identity.UserID, identity.SubsiteID)
		if err != nil {
			return err
		}
		if current.Version != version {
			return ErrTokenCreateVerificationConflict
		}
		factors, err := tokenCreateFactorsTx(tx, identity.UserID, identity.SubsiteID, enabled)
		if err != nil {
			return err
		}
		if !factors.Available() && target != TokenCreateVerificationAuto {
			return ErrTokenCreateVerificationUnavailable
		}
		if proof != nil {
			if proof.AuthSessionIdentity != identity || proof.ProofID <= 0 || proof.Scope != "token.create.preference" || !tokenCreateFactorAllowed(factors, proof.Method) {
				return ErrTokenCreateVerificationRequired
			}
			change.Method = proof.Method
		}
		if proof != nil {
			if err := ConsumePreparedProofWithTx(tx, proof); err != nil {
				return err
			}
		}
		change.From = current.Mode
		change.Relaxed = TokenCreateVerificationStrength(target) < TokenCreateVerificationStrength(current.Mode)
		if change.Relaxed && factors.Available() && proof == nil {
			return ErrTokenCreateVerificationRequired
		}
		change.Changed = current.Mode != target
		if change.Changed {
			next := TokenCreateVerificationPreference{UserID: identity.UserID, SubsiteID: identity.SubsiteID, Mode: target, Version: current.Version + 1}
			if current.Version == 0 {
				result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&next)
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 1 {
					return ErrTokenCreateVerificationConflict
				}
			} else {
				result := tx.Model(&TokenCreateVerificationPreference{}).Where("user_id = ? AND subsite_id = ? AND version = ?", identity.UserID, identity.SubsiteID, current.Version).Updates(map[string]any{"mode": target, "version": next.Version})
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 1 {
					return ErrTokenCreateVerificationConflict
				}
			}
			current = next
		}
		change.State = TokenCreateVerificationState{TokenCreateVerificationPreference: current, Factors: factors, Required: factors.Required(current.Mode), Configurable: factors.Available()}
		return nil
	})
	return &change, err
}

// ConsumePreparedProofWithTx claims a verified proof in the caller's transaction.
// A callback failure rolls this write back, leaving the same operation retryable.
func ConsumePreparedProofWithTx(tx *gorm.DB, proof *AuthFlowAuthorization) error {
	if proof == nil || proof.ProofID <= 0 || proof.ContextHash == "" {
		return ErrAuthFlowInvalid
	}
	now := time.Now()
	result := tx.Model(&AuthFlow{}).Where("id = ? AND purpose = ? AND user_id = ? AND subsite_id = ? AND session_id = ? AND consumed_at IS NULL AND expires_at > ?", proof.ProofID, AuthFlowPurposeSecurityProof, proof.UserID, proof.SubsiteID, proof.SessionID, now).Update("consumed_at", now)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrAuthFlowConsumed
	}
	return nil
}
