package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

const VerificationScopeTokenSecretManage = "token.secret.manage"

type TokenSecretContext struct {
	TokenID           int    `json:"token_id"`
	Action            string `json:"action"`
	CredentialVersion int64  `json:"credential_version"`
	Digest            string `json:"digest"`
}

func BindTokenSecretOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	var context TokenSecretContext
	if !verificationFieldsMatch(fields, "token_id", "action", "credential_version", "digest") || common.Unmarshal(operation.Context, &context) != nil || context.TokenID <= 0 || context.CredentialVersion < 1 || len(context.Digest) != 64 || strings.ToLower(context.Digest) != context.Digest {
		return nil, ErrVerificationContextInvalid
	}
	if _, err := hex.DecodeString(context.Digest); err != nil {
		return nil, ErrVerificationContextInvalid
	}
	switch context.Action {
	case "read", "seal", "delete", "rotate", "claim":
	default:
		return nil, ErrVerificationContextInvalid
	}
	return context, nil
}

func TokenSecretOperation(tokenID int, version int64, action string, body []byte) VerificationOperation {
	context, _ := common.Marshal(TokenSecretContext{TokenID: tokenID, Action: action, CredentialVersion: version, Digest: tokenSecretDigest(body)})
	return VerificationOperation{Scope: VerificationScopeTokenSecretManage, Context: context}
}

func tokenSecretDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}
