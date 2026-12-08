package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

const VerificationScopeCryptoMerchantManage = "crypto.merchant.manage"

type CryptoMerchantContext struct {
	Action  string `json:"action"`
	OrderID string `json:"order_id"`
	Digest  string `json:"digest"`
}

func bindCryptoMerchantOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	var context CryptoMerchantContext
	if !verificationFieldsMatch(fields, "action", "order_id", "digest") || common.Unmarshal(operation.Context, &context) != nil || len(context.Digest) != 64 || strings.ToLower(context.Digest) != context.Digest {
		return nil, ErrVerificationContextInvalid
	}
	if _, err := hex.DecodeString(context.Digest); err != nil {
		return nil, ErrVerificationContextInvalid
	}
	switch context.Action {
	case "configure":
		if context.OrderID != "" {
			return nil, ErrVerificationContextInvalid
		}
	case "retry", "close_review":
		if len(context.OrderID) != 32 || strings.ToLower(context.OrderID) != context.OrderID {
			return nil, ErrVerificationContextInvalid
		}
		if _, err := hex.DecodeString(context.OrderID); err != nil {
			return nil, ErrVerificationContextInvalid
		}
	default:
		return nil, ErrVerificationContextInvalid
	}
	return context, nil
}

// Only the digest enters the verification flow; credentials stay in the bounded
// request body and are never persisted in proof state or returned to the browser.
func CryptoMerchantOperation(action, orderID string, body []byte) (VerificationOperation, error) {
	var fields map[string]json.RawMessage
	if len(body) > 16384 || common.GetJsonType(body) != "object" || common.Unmarshal(body, &fields) != nil {
		return VerificationOperation{}, ErrVerificationContextInvalid
	}
	switch action {
	case "configure":
		if !verificationFieldsMatch(fields, "configuration", "secret", "clear_secret") {
			return VerificationOperation{}, ErrVerificationContextInvalid
		}
	case "retry":
		if len(fields) != 0 {
			return VerificationOperation{}, ErrVerificationContextInvalid
		}
	case "close_review":
		var checked bool
		if !verificationFieldsMatch(fields, "provider_checked") || common.Unmarshal(fields["provider_checked"], &checked) != nil || !checked {
			return VerificationOperation{}, ErrVerificationContextInvalid
		}
	}
	digest := sha256.Sum256(body)
	context, err := common.Marshal(CryptoMerchantContext{Action: action, OrderID: orderID, Digest: hex.EncodeToString(digest[:])})
	if err != nil {
		return VerificationOperation{}, err
	}
	operation := VerificationOperation{Scope: VerificationScopeCryptoMerchantManage, Context: context}
	_, err = BindVerificationOperation(operation)
	return operation, err
}
