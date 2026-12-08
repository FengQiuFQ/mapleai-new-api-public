package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/QuantumNous/new-api/common"
	"github.com/google/uuid"
	"path/filepath"
	"slices"
	"strings"
)

const VerificationScopeRequestCapture = "ops.capture"

type CaptureOperationContext struct {
	Action   string `json:"action"`
	TaskID   string `json:"task_id"`
	RecordID string `json:"record_id"`
	Part     string `json:"part"`
	Offset   int64  `json:"offset"`
	Digest   string `json:"digest"`
}

func RequestCaptureOperation(action, task, record, part string, offset int64, raw []byte) VerificationOperation {
	sum := sha256.Sum256(raw)
	ctx, _ := common.Marshal(CaptureOperationContext{Action: action, TaskID: task, RecordID: record, Part: part, Offset: offset, Digest: hex.EncodeToString(sum[:])})
	return VerificationOperation{Scope: VerificationScopeRequestCapture, Context: ctx}
}

func BindRequestCaptureOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	var v CaptureOperationContext
	if !verificationFieldsMatch(fields, "action", "task_id", "record_id", "part", "offset", "digest") || common.Unmarshal(operation.Context, &v) != nil || !slices.Contains([]string{"configure", "create", "stop", "delete", "content", "export"}, v.Action) || v.Offset < 0 || v.Digest != strings.ToLower(v.Digest) || len(v.Digest) != 64 {
		return nil, ErrVerificationContextInvalid
	}
	if _, err := hex.DecodeString(v.Digest); err != nil {
		return nil, ErrVerificationContextInvalid
	}
	for _, id := range []string{v.TaskID, v.RecordID} {
		if id != "" {
			if _, err := uuid.Parse(id); err != nil {
				return nil, ErrVerificationContextInvalid
			}
		}
	}
	if len(v.Part) > 128 || v.Part != "" && (filepath.Base(v.Part) != v.Part || !strings.HasSuffix(v.Part, ".txt")) {
		return nil, ErrVerificationContextInvalid
	}
	switch v.Action {
	case "configure", "create":
		if v.TaskID != "" || v.RecordID != "" || v.Part != "" || v.Offset != 0 {
			return nil, ErrVerificationContextInvalid
		}
	case "stop", "delete":
		if v.TaskID == "" || v.RecordID != "" || v.Part != "" || v.Offset != 0 {
			return nil, ErrVerificationContextInvalid
		}
	case "content":
		if v.TaskID == "" || v.RecordID == "" || v.Part == "" {
			return nil, ErrVerificationContextInvalid
		}
	case "export":
		if v.TaskID == "" || v.Part != "" || v.Offset != 0 {
			return nil, ErrVerificationContextInvalid
		}
	}
	return v, nil
}
