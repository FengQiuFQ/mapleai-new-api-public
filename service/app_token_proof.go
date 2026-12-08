package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"gorm.io/gorm"
)

const VerificationScopeAppTokenCreateApprove = "app.token.create.approve"

type AppTokenApprovalContext struct {
	RequestID string                `json:"request_id"`
	Operation VerificationOperation `json:"operation"`
}

type AppTokenProofStart struct {
	RequestID       string `json:"request_id"`
	VerificationURI string `json:"verification_uri"`
	PollURI         string `json:"poll_uri"`
	ExpiresAt       int64  `json:"expires_at"`
	Interval        int64  `json:"interval"`
}

type AppTokenProofView struct {
	RequestID string                `json:"request_id"`
	ExpiresAt int64                 `json:"expires_at"`
	Operation VerificationOperation `json:"operation"`
}

type AppTokenProofPoll struct {
	Error    string         `json:"error,omitempty"`
	Interval int64          `json:"interval"`
	Proof    *SecurityProof `json:"proof,omitempty"`
}

func bindAppTokenApproval(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	var input AppTokenApprovalContext
	if !verificationFieldsMatch(fields, "request_id", "operation") || common.Unmarshal(operation.Context, &input) != nil || len(input.RequestID) != 43 || strings.ContainsAny(input.RequestID, "+/=") {
		return nil, ErrVerificationContextInvalid
	}
	if decoded, err := base64.RawURLEncoding.DecodeString(input.RequestID); err != nil || len(decoded) != 32 {
		return nil, ErrVerificationContextInvalid
	}
	var operationFields map[string]json.RawMessage
	if common.Unmarshal(fields["operation"], &operationFields) != nil || !verificationFieldsMatch(operationFields, "scope", "context") {
		return nil, ErrVerificationContextInvalid
	}
	var contextFields map[string]json.RawMessage
	if common.Unmarshal(input.Operation.Context, &contextFields) != nil {
		return nil, ErrVerificationContextInvalid
	}
	normalized, err := BindTokenCreateVerificationOperation(input.Operation, contextFields)
	context, ok := normalized.(TokenCreateVerificationContext)
	if err != nil || !ok || input.Operation.Scope != VerificationScopeTokenCreate || context.Action != "create" {
		return nil, ErrVerificationContextInvalid
	}
	return struct {
		RequestID string                         `json:"request_id"`
		Operation TokenCreateVerificationContext `json:"operation"`
	}{input.RequestID, context}, nil
}

func appTokenApprovalOperation(requestID string, original VerificationOperation) VerificationOperation {
	context, _ := common.Marshal(AppTokenApprovalContext{RequestID: requestID, Operation: original})
	return VerificationOperation{Scope: VerificationScopeAppTokenCreateApprove, Context: context}
}

func StartAppTokenProof(ctx context.Context, identity AuthIdentity, operation VerificationOperation) (*AppTokenProofStart, error) {
	if _, machine := model.ParseAccessTokenSessionID(identity.SessionID); machine {
		return nil, ErrVerificationForbidden
	}
	if _, err := BindVerificationOperation(operation); err != nil {
		return nil, err
	}
	var input TokenCreateVerificationContext
	if operation.Scope != VerificationScopeTokenCreate || common.Unmarshal(operation.Context, &input) != nil || input.Action != "create" {
		return nil, ErrVerificationContextInvalid
	}
	base := strings.TrimRight(system_setting.ServerAddress, "/")
	if tenant, ok := SubsiteTenantFromContext(ctx); ok {
		base = "https://" + tenant.Domain
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, ErrVerificationUnavailable
	}
	payload, err := common.Marshal(operation)
	if err != nil {
		return nil, err
	}
	expiresAt := time.Now().Add(10 * time.Minute).Truncate(time.Second)
	requestID, err := model.CreateAppTokenProof(ctx, &model.AppTokenProof{Identity: identity, Operation: string(payload), PreferenceVersion: input.PreferenceVersion, Status: "pending", PollInterval: 5}, expiresAt)
	if err != nil {
		return nil, err
	}
	return &AppTokenProofStart{RequestID: requestID, VerificationURI: base + "/app-token-proof?request_id=" + url.QueryEscape(requestID), PollURI: "/api/app/token/proof/poll", ExpiresAt: expiresAt.Unix(), Interval: 5}, nil
}

func InspectAppTokenProof(ctx context.Context, requestID string, browser AuthIdentity) (*AppTokenProofView, error) {
	if _, machine := model.ParseAccessTokenSessionID(browser.SessionID); machine {
		return nil, ErrVerificationForbidden
	}
	var view AppTokenProofView
	err := model.WithAppTokenProof(ctx, requestID, browser.SubsiteID, TokenCreateVerificationAvailability(), func(tx *gorm.DB, flow *model.AuthFlow, request *model.AppTokenProof) error {
		if request.Status != "pending" || browser.UserID != request.Identity.UserID || browser.UserAuthVersion != request.Identity.UserAuthVersion {
			return ErrVerificationForbidden
		}
		if err := model.ValidateAuthSessionWithTx(tx, browser); err != nil {
			return err
		}
		var operation VerificationOperation
		if common.UnmarshalJsonStr(request.Operation, &operation) != nil {
			return model.ErrAuthFlowInvalid
		}
		view = AppTokenProofView{RequestID: requestID, ExpiresAt: flow.ExpiresAt.Unix(), Operation: appTokenApprovalOperation(requestID, operation)}
		return nil
	})
	return &view, err
}

func DecideAppTokenProof(ctx context.Context, requestID string, browser AuthIdentity, approve bool, proof *model.AuthFlowAuthorization) error {
	if _, machine := model.ParseAccessTokenSessionID(browser.SessionID); machine {
		return ErrVerificationForbidden
	}
	return model.WithAppTokenProof(ctx, requestID, browser.SubsiteID, TokenCreateVerificationAvailability(), func(tx *gorm.DB, flow *model.AuthFlow, request *model.AppTokenProof) error {
		if request.Status != "pending" || browser.UserID != request.Identity.UserID || browser.UserAuthVersion != request.Identity.UserAuthVersion {
			return ErrVerificationForbidden
		}
		if err := model.ValidateAuthSessionWithTx(tx, browser); err != nil {
			return err
		}
		request.Status = "denied"
		if !approve {
			return nil
		}
		var operation VerificationOperation
		if common.UnmarshalJsonStr(request.Operation, &operation) != nil {
			return model.ErrAuthFlowInvalid
		}
		binding, err := BindVerificationOperation(appTokenApprovalOperation(requestID, operation))
		if err != nil {
			return err
		}
		if proof == nil || proof.AuthSessionIdentity != browser || proof.Scope != binding.Scope || proof.ContextHash != binding.ContextHash {
			return ErrProofContext
		}
		if err := model.ConsumePreparedProofWithTx(tx, proof); err != nil {
			return err
		}
		var original model.AuthFlow
		if err := tx.First(&original, proof.ProofID).Error; err != nil {
			return err
		}
		if original.ExpiresAt.Before(flow.ExpiresAt) {
			flow.ExpiresAt = original.ExpiresAt
		}
		request.Status, request.Method, request.Browser = "approved", proof.Method, browser
		return nil
	})
}

func PollAppTokenProof(ctx context.Context, requestID string, identity AuthIdentity, cancel bool) (*AppTokenProofPoll, error) {
	result := &AppTokenProofPoll{}
	err := model.WithAppTokenProof(ctx, requestID, identity.SubsiteID, TokenCreateVerificationAvailability(), func(tx *gorm.DB, flow *model.AuthFlow, request *model.AppTokenProof) error {
		if request.Identity != identity {
			return model.ErrAuthFlowInvalid
		}
		result.Interval = request.PollInterval
		if cancel && (request.Status == "pending" || request.Status == "approved") {
			request.Status = "cancelled"
		}
		if request.Status == "denied" || request.Status == "cancelled" {
			result.Error = "access_denied"
			if request.Status == "cancelled" {
				result.Error = "cancelled"
			}
			return nil
		}
		now := time.Now()
		if request.NextPollAt > now.Unix() {
			request.PollInterval += 5
			result.Error, result.Interval = "slow_down", request.PollInterval
		} else if request.Status == "pending" {
			result.Error = "authorization_pending"
		}
		if result.Error != "" {
			request.NextPollAt = now.Unix() + request.PollInterval
			return nil
		}
		if request.Status != "approved" {
			return model.ErrAuthFlowInvalid
		}
		var operation VerificationOperation
		if common.UnmarshalJsonStr(request.Operation, &operation) != nil {
			return model.ErrAuthFlowInvalid
		}
		binding, err := BindVerificationOperation(operation)
		if err != nil {
			return err
		}
		token, expiry, err := issueSecurityProofWithTx(tx, identity, request.Method, binding, flow.ExpiresAt)
		if err != nil {
			return err
		}
		flow.ConsumedAt = &now
		result.Proof = &SecurityProof{ProofToken: token, ExpiresAt: expiry, Scope: binding.Scope, Method: request.Method}
		return nil
	})
	if errors.Is(err, model.ErrAuthFlowInvalid) || errors.Is(err, model.ErrAuthFlowExpired) || errors.Is(err, model.ErrAuthFlowConsumed) {
		result.Error, err = "expired_token", nil
	} else if errors.Is(err, model.ErrUserSessionInactive) || errors.Is(err, model.ErrTokenCreateVerificationConflict) || errors.Is(err, model.ErrTokenCreateVerificationRequired) || errors.Is(err, gorm.ErrRecordNotFound) {
		result.Error, err = "access_denied", nil
	}
	if result.Error != "" || err != nil {
		result.Proof = nil
	}
	return result, err
}
