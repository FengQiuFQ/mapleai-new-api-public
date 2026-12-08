package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/QuantumNous/new-api/common"
	"strings"
)

const VerificationScopeBackupManage = "backup.manage"

type BackupManageContext struct {
	Action   string `json:"action"`
	RecordID string `json:"record_id"`
	Revision int64  `json:"revision"`
	Digest   string `json:"digest"`
}

func BindBackupOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	var value BackupManageContext
	if !verificationFieldsMatch(fields, "action", "record_id", "revision", "digest") || common.Unmarshal(operation.Context, &value) != nil || value.Revision < 0 || len(value.Digest) != 64 || strings.ToLower(value.Digest) != value.Digest {
		return nil, ErrVerificationContextInvalid
	}
	if _, err := hex.DecodeString(value.Digest); err != nil {
		return nil, ErrVerificationContextInvalid
	}
	switch value.Action {
	case "s3_config", "github_config", "schedule", "test_s3", "test_github", "create", "delete", "download", "restore":
	default:
		return nil, ErrVerificationContextInvalid
	}
	if value.RecordID != "" {
		if len(value.RecordID) != 32 {
			return nil, ErrVerificationContextInvalid
		}
		if _, err := hex.DecodeString(value.RecordID); err != nil {
			return nil, ErrVerificationContextInvalid
		}
	}
	return value, nil
}
func BackupManageOperation(action, id string, revision int64, body []byte) (VerificationOperation, error) {
	digest := sha256.Sum256(body)
	raw, err := common.Marshal(BackupManageContext{Action: action, RecordID: id, Revision: revision, Digest: hex.EncodeToString(digest[:])})
	if err != nil {
		return VerificationOperation{}, err
	}
	operation := VerificationOperation{Scope: VerificationScopeBackupManage, Context: raw}
	var fields map[string]json.RawMessage
	_ = common.Unmarshal(raw, &fields)
	if _, err := BindBackupOperation(operation, fields); err != nil {
		return VerificationOperation{}, err
	}
	return operation, nil
}
