package service

import (
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const (
	VerificationScopeTeamWallet         = "team.wallet"
	VerificationScopeTeamOwnership      = "team.ownership"
	VerificationScopeTeamKey            = "team.key"
	VerificationScopeCryptoWalletManage = "crypto.wallet.manage"
)

type TeamWalletContext struct {
	TeamID int    `json:"team_id"`
	Action string `json:"action"`
	Amount int    `json:"amount"`
	RefID  string `json:"ref_id"`
	Note   string `json:"note"`
}
type TeamOwnershipContext struct {
	TeamID   int    `json:"team_id"`
	Action   string `json:"action"`
	TargetID int    `json:"target_id"`
}
type TeamKeyContext struct {
	TeamID  int            `json:"team_id"`
	Action  string         `json:"action"`
	TokenID int            `json:"token_id"`
	Grant   TeamTokenGrant `json:"grant"`
}
type CryptoWalletManageContext struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Revision int64  `json:"revision"`
	Digest   string `json:"digest"`
}

func bindTeamOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	switch operation.Scope {
	case VerificationScopeTeamWallet:
		var context TeamWalletContext
		if !verificationFieldsMatch(fields, "team_id", "action", "amount", "ref_id", "note") || common.Unmarshal(operation.Context, &context) != nil || context.TeamID <= 0 || context.Amount <= 0 || context.Amount > common.MaxWalletQuota || context.Action != "deposit" && context.Action != "withdraw" || strings.TrimSpace(context.RefID) == "" || len(context.RefID) > 128 || len(context.Note) > 500 {
			return nil, ErrVerificationContextInvalid
		}
		return context, nil
	case VerificationScopeTeamOwnership:
		var context TeamOwnershipContext
		if !verificationFieldsMatch(fields, "team_id", "action", "target_id") || common.Unmarshal(operation.Context, &context) != nil || context.TeamID <= 0 || context.Action != "transfer" && context.Action != "dissolve" || context.Action == "transfer" && context.TargetID <= 0 || context.Action == "dissolve" && context.TargetID != 0 {
			return nil, ErrVerificationContextInvalid
		}
		return context, nil
	case VerificationScopeTeamKey:
		var context TeamKeyContext
		var grantFields map[string]json.RawMessage
		if !verificationFieldsMatch(fields, "team_id", "action", "token_id", "grant") || common.Unmarshal(operation.Context, &context) != nil || common.Unmarshal(fields["grant"], &grantFields) != nil {
			return nil, ErrVerificationContextInvalid
		}
		// Null and an empty list both mean no explicit route override; a null
		// IP constraint means no allowlist, matching the ordinary Token contract.
		if raw, ok := grantFields["allow_ips"]; ok && string(raw) == "null" {
			grantFields["allow_ips"] = json.RawMessage(`""`)
		}
		if raw, ok := grantFields["auto_groups"]; ok && string(raw) == "null" {
			grantFields["auto_groups"] = json.RawMessage(`[]`)
		}
		if _, exists := grantFields["admission"]; !exists {
			grantFields["admission"] = json.RawMessage(`{}`)
		} else {
			var policyFields map[string]json.RawMessage
			if common.Unmarshal(grantFields["admission"], &policyFields) != nil || !verificationFieldsMatch(policyFields, "concurrency_limit", "queue_max_waiting", "queue_timeout_seconds", "requests_per_minute", "quota_5h", "quota_1d", "quota_7d", "ip_blacklist", "auto_block_datacenter_ips") {
				return nil, ErrVerificationContextInvalid
			}
		}
		if !verificationFieldsMatch(grantFields, "name", "status", "expired_time", "remain_quota", "unlimited_quota", "group", "auto_groups", "cross_group_retry", "model_limits_enabled", "model_limits", "allow_ips", "admission") || context.TeamID <= 0 || context.Action != "create" && context.Action != "update" || context.Action == "create" && context.TokenID != 0 || context.Action == "update" && context.TokenID <= 0 || context.Grant.RemainQuota < 0 || context.Grant.RemainQuota > common.MaxWalletQuota || context.Grant.ExpiredTime < -1 || strings.TrimSpace(context.Grant.Name) == "" {
			return nil, ErrVerificationContextInvalid
		}
		if err := model.NormalizeTokenAdmissionPolicy(&context.Grant.Admission); err != nil {
			return nil, ErrVerificationContextInvalid
		}
		return context, nil
	}
	return nil, ErrProofScope
}

func bindCryptoWalletOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	var context CryptoWalletManageContext
	if !verificationFieldsMatch(fields, "action", "resource", "revision", "digest") || common.Unmarshal(operation.Context, &context) != nil || context.Revision < 0 || len(context.Resource) > 96 || len(context.Digest) != 64 || strings.ToLower(context.Digest) != context.Digest {
		return nil, ErrVerificationContextInvalid
	}
	if _, err := hex.DecodeString(context.Digest); err != nil {
		return nil, ErrVerificationContextInvalid
	}
	switch context.Action {
	case "configure", "wallet_import", "wallet_unlock", "wallet_lock", "wallet_rotate", "sweep", "reconcile", "revoke", "shared_confirm", "shared_cancel":
	default:
		return nil, ErrVerificationContextInvalid
	}
	validResource := context.Resource == "global"
	if chain, ok := strings.CutPrefix(context.Resource, "chain:"); ok {
		validResource = chain != "" && chain == strings.ToLower(chain)
		for i, char := range chain {
			if !(char >= 'a' && char <= 'z' || i > 0 && (char >= '0' && char <= '9' || char == '-' || char == '_')) {
				validResource = false
			}
		}
	}
	for _, prefix := range []string{"deposit:", "sweep:", "shared_order:"} {
		if suffix, ok := strings.CutPrefix(context.Resource, prefix); ok {
			id, err := strconv.ParseInt(suffix, 10, 64)
			validResource = err == nil && id > 0 && strconv.FormatInt(id, 10) == suffix
		}
	}
	if !validResource {
		return nil, ErrVerificationContextInvalid
	}
	return context, nil
}
