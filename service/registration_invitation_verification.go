package service

import (
	"encoding/json"
	"github.com/QuantumNous/new-api/common"
	"strings"
	"unicode/utf8"
)

type RegistrationInvitationManageContext struct {
	Action          string `json:"action"`
	Name            string `json:"name"`
	Count           int    `json:"count"`
	ExpiresAt       int64  `json:"expires_at"`
	InvitationID    int    `json:"invitation_id"`
	ExpectedVersion int64  `json:"expected_version"`
	Status          string `json:"status"`
	Required        bool   `json:"required"`
}

func bindRegistrationInvitationOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	var context RegistrationInvitationManageContext
	if common.Unmarshal(operation.Context, &context) != nil {
		return nil, ErrVerificationContextInvalid
	}
	valid := false
	switch context.Action {
	case "generate":
		valid = verificationFieldsMatch(fields, "action", "name", "count", "expires_at") && strings.TrimSpace(context.Name) == context.Name && context.Name != "" && utf8.RuneCountInString(context.Name) <= 80 && context.Count > 0 && context.Count <= 100 && context.ExpiresAt >= 0
	case "update":
		valid = verificationFieldsMatch(fields, "action", "invitation_id", "expected_version", "name", "status", "expires_at") && context.InvitationID > 0 && context.ExpectedVersion >= 1 && strings.TrimSpace(context.Name) == context.Name && context.Name != "" && utf8.RuneCountInString(context.Name) <= 80 && (context.Status == "active" || context.Status == "revoked") && context.ExpiresAt >= 0
	case "delete":
		valid = verificationFieldsMatch(fields, "action", "invitation_id", "expected_version") && context.InvitationID > 0 && context.ExpectedVersion >= 1
	case "policy":
		valid = verificationFieldsMatch(fields, "action", "required")
	}
	if !valid {
		return nil, ErrVerificationContextInvalid
	}
	return context, nil
}
