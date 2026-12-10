package service

import (
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

const VerificationScopeSubsiteManage = "subsite.manage"

type SubsiteManageContext struct {
	SubsiteID int    `json:"subsite_id"`
	Action    string `json:"action"`
	TargetID  int    `json:"target_id"`
	Revision  int64  `json:"revision"`
	Digest    string `json:"digest"`
}

func BindSubsiteOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	var input SubsiteManageContext
	if !verificationFieldsMatch(fields, "subsite_id", "action", "target_id", "revision", "digest") || common.Unmarshal(operation.Context, &input) != nil || input.SubsiteID < 0 || input.TargetID < 0 || input.Revision < 0 || len(input.Digest) != 64 || input.Digest != strings.ToLower(input.Digest) {
		return nil, ErrVerificationContextInvalid
	}
	if _, err := hex.DecodeString(input.Digest); err != nil {
		return nil, ErrVerificationContextInvalid
	}
	if !slices.Contains([]string{"create", "review", "lifecycle", "policy", "distribution", "transfer", "commission", "redeem_issue", "redeem_revoke", "bonus_clawback", "user_policy", "user_status", "user_rate", "domain_status", "domain_delete", "autosync", "refund_request", "refund_cancel", "reclaim", "channel_create", "channel_update", "channel_delete", "user_key_disable", "user_password_reset", "security_update", "usage_export", "fulfillment_retry"}, input.Action) {
		return nil, ErrVerificationContextInvalid
	}
	return input, nil
}
