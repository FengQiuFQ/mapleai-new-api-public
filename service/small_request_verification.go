package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

const VerificationScopeSmallRequest = "ops.small"

type SmallRequestOperationContext struct {
	Action   string `json:"action"`
	RecordID int64  `json:"record_id"`
	Digest   string `json:"digest"`
}

func SmallRequestOperation(action string, id int64, body []byte) VerificationOperation {
	digest := sha256.Sum256(body)
	context, _ := common.Marshal(SmallRequestOperationContext{Action: action, RecordID: id, Digest: hex.EncodeToString(digest[:])})
	return VerificationOperation{Scope: VerificationScopeSmallRequest, Context: context}
}
func BindSmallRequestOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	var context SmallRequestOperationContext
	if !verificationFieldsMatch(fields, "action", "record_id", "digest") || common.Unmarshal(operation.Context, &context) != nil || len(context.Digest) != 64 || context.Digest != strings.ToLower(context.Digest) {
		return nil, ErrVerificationContextInvalid
	}
	if _, err := hex.DecodeString(context.Digest); err != nil {
		return nil, ErrVerificationContextInvalid
	}
	switch context.Action {
	case "detail", "export":
		if context.RecordID <= 0 {
			return nil, ErrVerificationContextInvalid
		}
	case "configure", "clear":
		if context.RecordID != 0 {
			return nil, ErrVerificationContextInvalid
		}
	default:
		return nil, ErrVerificationContextInvalid
	}
	return context, nil
}
