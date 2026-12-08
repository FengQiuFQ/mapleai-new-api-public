package service

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// Orders retain a one-way merchant binding so historical refunds cannot move
// to a newly configured merchant or gateway.
func PaymentRefundStripeBinding(key string) string {
	if strings.TrimSpace(key) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("stripe|" + key))
	return hex.EncodeToString(sum[:])
}

func PaymentRefundEpayBinding(address, id, key, signType string) string {
	if address == "" || id == "" || key == "" || strings.EqualFold(signType, operation_setting.EpaySignTypeRSA) {
		return ""
	}
	sum := sha256.Sum256([]byte("epay|" + strings.TrimRight(address, "/") + "|" + id + "|" + key))
	return hex.EncodeToString(sum[:])
}
