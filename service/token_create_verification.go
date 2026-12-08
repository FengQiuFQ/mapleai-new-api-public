package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

const (
	VerificationScopeTokenCreate           = "token.create"
	VerificationScopeTokenCreatePreference = "token.create.preference"
)

type TokenCreateVerificationContext struct {
	Action             string  `json:"action"`
	Digest             string  `json:"digest"`
	PreferenceVersion  int64   `json:"preference_version"`
	TokenIDs           []int   `json:"token_ids"`
	CredentialVersions []int64 `json:"credential_versions"`
}

type TokenCreatePreferenceContext struct {
	Mode            string `json:"mode"`
	ExpectedVersion int64  `json:"expected_version"`
}

func TokenCreateVerificationAvailability() model.TokenCreateVerificationAvailability {
	return model.TokenCreateVerificationAvailability{PasswordEnabled: common.PasswordLoginEnabled, PasskeyEnabled: system_setting.PasskeySettingsSnapshot().Enabled}
}

// Unlike operational administrator scopes, the user's preference permits any
// currently available local factor. A locked factor is not silently downgraded
// to "absent" when deciding whether auto protection is required.
func TokenCreateVerificationMethods(state model.UserVerificationState) ([]VerificationMethodOption, error) {
	methods := []VerificationMethodOption{}
	if state.HasPassword && common.PasswordLoginEnabled {
		methods = append(methods, VerificationMethodOption{Method: VerificationMethodPassword, Available: true})
	}
	if state.HasTwoFA {
		option := VerificationMethodOption{Method: VerificationMethodTwoFA, Available: !state.TwoFALocked}
		if state.TwoFALocked {
			option.Reason = ErrVerificationLocked.Error()
		}
		methods = append(methods, option)
	}
	if state.HasPasskey && system_setting.PasskeySettingsSnapshot().Enabled {
		methods = append(methods, VerificationMethodOption{Method: VerificationMethodPasskey, Available: true})
	}
	if len(methods) == 0 {
		return nil, ErrVerificationUnavailable
	}
	return methods, nil
}

func BindTokenCreateVerificationOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	if operation.Scope == VerificationScopeTokenCreatePreference {
		var context TokenCreatePreferenceContext
		if !verificationFieldsMatch(fields, "mode", "expected_version") || common.Unmarshal(operation.Context, &context) != nil || context.ExpectedVersion < 0 {
			return nil, ErrVerificationContextInvalid
		}
		mode, err := model.NormalizeTokenCreateVerificationMode(context.Mode)
		if err != nil || mode != context.Mode {
			return nil, ErrVerificationContextInvalid
		}
		return context, nil
	}
	if operation.Scope != VerificationScopeTokenCreate {
		return nil, ErrProofScope
	}
	var context TokenCreateVerificationContext
	if !verificationFieldsMatch(fields, "action", "digest", "preference_version", "token_ids", "credential_versions") || common.Unmarshal(operation.Context, &context) != nil || context.PreferenceVersion < 0 || len(context.Digest) != 64 || strings.ToLower(context.Digest) != context.Digest {
		return nil, ErrVerificationContextInvalid
	}
	if _, err := hex.DecodeString(context.Digest); err != nil {
		return nil, ErrVerificationContextInvalid
	}
	if context.Action == "create" {
		if len(context.TokenIDs) != 0 || len(context.CredentialVersions) != 0 {
			return nil, ErrVerificationContextInvalid
		}
		context.TokenIDs = []int{}
		context.CredentialVersions = []int64{}
	} else if context.Action == "rotate" {
		if len(context.TokenIDs) == 0 || len(context.TokenIDs) > 100 || len(context.CredentialVersions) != len(context.TokenIDs) {
			return nil, ErrVerificationContextInvalid
		}
		type target struct {
			id      int
			version int64
		}
		targets := make([]target, len(context.TokenIDs))
		for i, id := range context.TokenIDs {
			targets[i] = target{id: id, version: context.CredentialVersions[i]}
		}
		slices.SortFunc(targets, func(a, b target) int {
			if a.id < b.id {
				return -1
			}
			if a.id > b.id {
				return 1
			}
			return 0
		})
		for i, target := range targets {
			context.TokenIDs[i] = target.id
			context.CredentialVersions[i] = target.version
		}
		for i, id := range context.TokenIDs {
			if id <= 0 || context.CredentialVersions[i] <= 0 || i > 0 && id == context.TokenIDs[i-1] {
				return nil, ErrVerificationContextInvalid
			}
		}
	} else {
		return nil, ErrVerificationContextInvalid
	}
	return context, nil
}

func TokenCreateOperation(action string, ids []int, version int64, body []byte, credentialVersions ...int64) VerificationOperation {
	digest := sha256.Sum256(body)
	if ids == nil {
		ids = []int{}
	}
	if credentialVersions == nil {
		credentialVersions = []int64{}
	}
	context, _ := common.Marshal(TokenCreateVerificationContext{Action: action, TokenIDs: ids, CredentialVersions: credentialVersions, PreferenceVersion: version, Digest: hex.EncodeToString(digest[:])})
	return VerificationOperation{Scope: VerificationScopeTokenCreate, Context: context}
}
func TokenCreatePreferenceOperation(mode string, version int64) VerificationOperation {
	context, _ := common.Marshal(TokenCreatePreferenceContext{Mode: mode, ExpectedVersion: version})
	return VerificationOperation{Scope: VerificationScopeTokenCreatePreference, Context: context}
}
