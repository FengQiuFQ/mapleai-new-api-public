package controller

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func tokenCreateIdentity(c *gin.Context) (service.AuthIdentity, bool) {
	c.Header("Cache-Control", "no-store")
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "code": "SECURITY_PROOF_INVALID", "message": "Sign in again to manage API key verification"})
	}
	return identity, ok
}

func tokenCreateVerificationError(c *gin.Context, err error) {
	status := http.StatusBadRequest
	code := "TOKEN_CREATE_VERIFICATION_INVALID"
	switch {
	case errors.Is(err, model.ErrTokenCreateVerificationConflict):
		status = http.StatusConflict
		code = "TOKEN_CREATE_VERIFICATION_CONFLICT"
	case errors.Is(err, model.ErrTokenCreateVerificationRequired):
		status = http.StatusForbidden
		code = "SECURITY_PROOF_REQUIRED"
	case errors.Is(err, model.ErrTokenCreateVerificationUnavailable):
		status = http.StatusConflict
		code = "TOKEN_CREATE_VERIFICATION_UNAVAILABLE"
	case errors.Is(err, model.ErrUserSessionInactive):
		status = http.StatusForbidden
		code = "SECURITY_PROOF_INVALID"
	case errors.Is(err, model.ErrAuthFlowConsumed), errors.Is(err, model.ErrAuthFlowExpired), errors.Is(err, model.ErrAuthFlowInvalid):
		status = http.StatusForbidden
		code = "SECURITY_PROOF_INVALID"
	default:
		if !errors.Is(err, model.ErrTokenCreateVerificationMode) {
			status = http.StatusInternalServerError
			code = "AUTH_INTERNAL_ERROR"
			err = service.ErrVerificationUnavailable
		}
	}
	c.AbortWithStatusJSON(status, gin.H{"success": false, "code": code, "message": err.Error()})
}

func GetTokenCreateVerification(c *gin.Context) {
	identity, ok := tokenCreateIdentity(c)
	if !ok {
		return
	}
	state, err := model.GetTokenCreateVerificationState(c.Request.Context(), identity, service.TokenCreateVerificationAvailability())
	if err != nil {
		tokenCreateVerificationError(c, err)
		return
	}
	common.ApiSuccess(c, state)
}

// PrepareTokenCreateVerification returns a digest-bound operation without
// storing its body, creating a key, or putting a generated credential in a cache.
func PrepareTokenCreateVerification(c *gin.Context) {
	identity, ok := tokenCreateIdentity(c)
	if !ok {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10))
	if err != nil || len(body) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var request map[string]any
	if common.DecodeJsonBody(bytes.NewReader(body), &request) != nil || request == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	state, err := model.GetTokenCreateVerificationState(c.Request.Context(), identity, service.TokenCreateVerificationAvailability())
	if err != nil {
		tokenCreateVerificationError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"state": state, "operation": service.TokenCreateOperation("create", nil, state.Version, body)})
}

// RequireTokenCreateVerification only establishes a server-owned authorization.
// WithTokenCreateVerification must wrap the actual insertion in the controller.
func RequireTokenCreateVerification(c *gin.Context, rawBody []byte) (*model.TokenCreateAuthorization, bool) {
	return RequireTokenIssuanceVerification(c, "create", nil, rawBody)
}

// The web console already has a live authenticated session. App issuance keeps
// its independent proof-bound contract in RequireTokenCreateVerification.
func requireConsoleTokenCreate(c *gin.Context, rawBody []byte) (*model.TokenCreateAuthorization, bool) {
	if identity, ok := middleware.GetSessionAuthIdentity(c); ok && strings.TrimSpace(c.GetHeader("X-Security-Proof")) == "" {
		if _, machine := model.ParseAccessTokenSessionID(identity.SessionID); !machine {
			return &model.TokenCreateAuthorization{Identity: identity, ConsoleSession: true}, true
		}
	}
	return RequireTokenCreateVerification(c, rawBody)
}

// RequireTokenIssuanceVerification shares exactly the same preference policy
// with single/batch rotation. Secret-envelope read/seal still has its own scope.
func RequireTokenIssuanceVerification(c *gin.Context, action string, ids []int, rawBody []byte, credentialVersions ...int64) (*model.TokenCreateAuthorization, bool) {
	return requireTokenIssuanceVerification(c, action, ids, rawBody, nil, credentialVersions...)
}

// An app can report a stale binding before challenging for a request which
// would never succeed. The callback can only stop issuance, not authorize it.
func requireTokenIssuanceVerification(c *gin.Context, action string, ids []int, rawBody []byte, beforeChallenge func() bool, credentialVersions ...int64) (*model.TokenCreateAuthorization, bool) {
	identity, ok := tokenCreateIdentity(c)
	if !ok {
		return nil, false
	}
	if len(rawBody) == 0 || len(rawBody) > 128<<10 {
		common.ApiErrorT(c, "Invalid parameters")
		return nil, false
	}
	available := service.TokenCreateVerificationAvailability()
	state, err := model.GetTokenCreateVerificationState(c.Request.Context(), identity, available)
	if err != nil {
		tokenCreateVerificationError(c, err)
		return nil, false
	}
	operation := service.TokenCreateOperation(action, ids, state.Version, rawBody, credentialVersions...)
	if _, err := service.BindVerificationOperation(operation); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return nil, false
	}
	var proof *model.AuthFlowAuthorization
	hasProof := strings.TrimSpace(c.GetHeader("X-Security-Proof")) != ""
	if state.Required && !hasProof && beforeChallenge != nil && !beforeChallenge() {
		return nil, false
	}
	if state.Required || hasProof {
		proof = middleware.PrepareSecurityProof(c, operation)
		if proof == nil {
			return nil, false
		}
	}
	return &model.TokenCreateAuthorization{Identity: identity, PreferenceVersion: state.Version, Authorization: proof, Availability: available}, true
}

func UpdateTokenCreateVerification(c *gin.Context) {
	identity, ok := tokenCreateIdentity(c)
	if !ok {
		return
	}
	var request service.TokenCreatePreferenceContext
	if common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &request) != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	target, err := model.NormalizeTokenCreateVerificationMode(request.Mode)
	if err != nil {
		tokenCreateVerificationError(c, err)
		return
	}
	available := service.TokenCreateVerificationAvailability()
	state, err := model.GetTokenCreateVerificationState(c.Request.Context(), identity, available)
	if err != nil {
		tokenCreateVerificationError(c, err)
		return
	}
	if request.ExpectedVersion != state.Version {
		tokenCreateVerificationError(c, model.ErrTokenCreateVerificationConflict)
		return
	}
	operation := service.TokenCreatePreferenceOperation(target, request.ExpectedVersion)
	var proof *model.AuthFlowAuthorization
	lowered := model.TokenCreateVerificationStrength(target) < model.TokenCreateVerificationStrength(state.Mode)
	if lowered && state.Configurable || strings.TrimSpace(c.GetHeader("X-Security-Proof")) != "" {
		proof = middleware.PrepareSecurityProof(c, operation)
		if proof == nil {
			return
		}
	}
	change, err := model.SetTokenCreateVerificationPreference(c.Request.Context(), identity, target, request.ExpectedVersion, proof, available)
	if err != nil {
		tokenCreateVerificationError(c, err)
		return
	}
	if change.Changed {
		model.RecordAuditLog(c, model.AuditLog{UserId: identity.UserID, ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation, Action: "token.create_verification.update", Success: true, Content: "API key issuance verification preference updated", Other: model.AuditOther{Op: &model.AuditOperation{Action: "token.create_verification.update", Params: model.AuditFields{"from": change.From, "to": change.State.Mode, "relaxed": change.Relaxed, "method": change.Method}}}})
	}
	common.ApiSuccess(c, change)
}

func RegisterTokenCreateVerificationRoutes(tokens *gin.RouterGroup) {
	tokens.GET("/verification", middleware.DisableCache(), GetTokenCreateVerification)
	tokens.PUT("/verification", middleware.CriticalRateLimit(), middleware.DisableCache(), UpdateTokenCreateVerification)
	tokens.POST("/prepare-create", middleware.CriticalRateLimit(), middleware.DisableCache(), PrepareTokenCreateVerification)
}
