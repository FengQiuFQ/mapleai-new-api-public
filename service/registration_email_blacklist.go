package service

import (
	"encoding/json"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const VerificationScopeEmailBlacklistManage = "admin.email-blacklist.manage"

type EmailBlacklistContext struct {
	Action  string   `json:"action"`
	Emails  []string `json:"emails,omitempty"`
	UserIDs []int    `json:"user_ids,omitempty"`
}

func bindEmailBlacklistOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	var context EmailBlacklistContext
	if common.Unmarshal(operation.Context, &context) != nil || len(fields) != 2 {
		return nil, ErrVerificationContextInvalid
	}
	var err error
	switch context.Action {
	case "policy":
		if _, present := fields["emails"]; !present || context.Emails == nil {
			return nil, ErrVerificationContextInvalid
		}
		context.Emails, err = model.NormalizeRegistrationEmailBlacklist(context.Emails)
	case "disable":
		if _, present := fields["user_ids"]; !present {
			return nil, ErrVerificationContextInvalid
		}
		context.UserIDs, err = model.NormalizeBatchDisableUserIDs(context.UserIDs)
	default:
		return nil, ErrVerificationContextInvalid
	}
	if err != nil {
		return nil, ErrVerificationContextInvalid
	}
	return context, nil
}
