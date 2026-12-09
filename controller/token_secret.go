package controller

import (
	"bytes"
	"io"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func tokenSecretRequest(c *gin.Context, action string) (*model.Token, []byte, bool) {
	c.Header("Cache-Control", "no-store")
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "Sign in again to manage API key secrets"})
		return nil, nil, false
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return nil, nil, false
	}
	token, err := personalTokenForManagement(c, id, identity.UserID)
	if err != nil {
		common.ApiError(c, err)
		return nil, nil, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 8192))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return nil, nil, false
	}
	if len(body) == 0 {
		body = []byte(`{}`)
	}
	if action == "seal" {
		var envelope model.TokenSecretEnvelope
		if common.DecodeJsonBody(bytes.NewReader(body), &envelope) != nil || model.ValidateTokenSecretEnvelope(envelope) != nil {
			common.ApiError(c, model.ErrTokenSecretInvalid)
			return nil, nil, false
		}
	} else if string(bytes.TrimSpace(body)) != "{}" {
		common.ApiErrorT(c, "Invalid parameters")
		return nil, nil, false
	}
	if err := model.TokenSecretMetadata([]*model.Token{token}); err != nil {
		common.ApiError(c, err)
		return nil, nil, false
	}
	return token, body, true
}

func PrepareTokenSecret(c *gin.Context) {
	action := c.Query("action")
	switch action {
	case "read", "seal", "delete", "rotate", "claim":
	default:
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	token, body, ok := tokenSecretRequest(c, action)
	if !ok {
		return
	}
	if action == "read" && !token.HasSealedSecret || action == "claim" && !token.LegacyKeyAvailable {
		common.ApiError(c, model.ErrTokenSecretMissing)
		return
	}
	data := gin.H{"operation": service.TokenSecretOperation(token.Id, token.CredentialVersion, action, body)}
	if token.HasSealedSecret && (action == "read" || action == "delete" || action == "seal") {
		data["required_method"] = token.SealAuthFactor
	}
	common.ApiSuccess(c, data)
}

func requireTokenSecretProof(c *gin.Context, token *model.Token, action string, body []byte) *model.AuthFlowAuthorization {
	if _, ok := middleware.GetSessionAuthIdentity(c); !ok {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "code": "SECURITY_PROOF_INVALID", "message": "Sign in again to manage API key secrets"})
		return nil
	}
	return middleware.RequireSecurityProof(c, service.TokenSecretOperation(token.Id, token.CredentialVersion, action, body))
}

func ReadTokenSecret(c *gin.Context) {
	token, body, ok := tokenSecretRequest(c, "read")
	if !ok {
		return
	}
	authorization := requireTokenSecretProof(c, token, "read", body)
	if authorization == nil {
		return
	}
	envelope, err := model.ReadTokenSecret(token.UserId, token.SubsiteID, token.Id, token.CredentialVersion, authorization)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordTokenSecretAudit(c, token, "read")
	common.ApiSuccess(c, envelope)
}

func SaveTokenSecret(c *gin.Context) {
	token, body, ok := tokenSecretRequest(c, "seal")
	if !ok {
		return
	}
	var envelope model.TokenSecretEnvelope
	if common.Unmarshal(body, &envelope) != nil {
		common.ApiError(c, model.ErrTokenSecretInvalid)
		return
	}
	authorization := requireTokenSecretProof(c, token, "seal", body)
	if authorization == nil {
		return
	}
	if err := model.SaveTokenSecret(token.UserId, token.SubsiteID, token.Id, token.CredentialVersion, envelope, authorization); err != nil {
		common.ApiError(c, err)
		return
	}
	recordTokenSecretAudit(c, token, "seal")
	common.ApiSuccess(c, nil)
}

func DeleteTokenSecret(c *gin.Context) {
	token, body, ok := tokenSecretRequest(c, "delete")
	if !ok {
		return
	}
	authorization := requireTokenSecretProof(c, token, "delete", body)
	if authorization == nil {
		return
	}
	if err := model.DeleteTokenSecret(token.UserId, token.SubsiteID, token.Id, token.CredentialVersion, authorization); err != nil {
		common.ApiError(c, err)
		return
	}
	recordTokenSecretAudit(c, token, "delete")
	common.ApiSuccess(c, nil)
}

func PrepareTokenRotateVerification(c *gin.Context) {
	token, body, ok := tokenSecretRequest(c, "rotate")
	if !ok {
		return
	}
	identity, ok := tokenCreateIdentity(c)
	if !ok {
		return
	}
	state, err := model.GetTokenCreateVerificationState(c.Request.Context(), identity, service.TokenCreateVerificationAvailability())
	if err != nil {
		tokenCreateVerificationError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"state": state, "operation": service.TokenCreateOperation("rotate", []int{token.Id}, state.Version, body, token.CredentialVersion)})
}

func RotateTokenSecret(c *gin.Context) {
	token, body, ok := tokenSecretRequest(c, "rotate")
	if !ok {
		return
	}
	authorization, ok := RequireTokenIssuanceVerification(c, "rotate", []int{token.Id}, body, token.CredentialVersion)
	if !ok {
		return
	}
	raw, err := common.GenerateKey()
	if err != nil {
		common.ApiErrorT(c, "Failed to generate token")
		return
	}
	changed, err := model.RotateTokenCredentialForIssuance(c.Request.Context(), authorization, token.Id, token.CredentialVersion, raw)
	if err != nil {
		if err == model.ErrTokenCreateVerificationConflict || err == model.ErrTokenCreateVerificationRequired || err == model.ErrUserSessionInactive {
			tokenCreateVerificationError(c, err)
		} else {
			common.ApiError(c, err)
		}
		return
	}
	recordTokenSecretAudit(c, changed, "rotate")
	changed.Key = raw
	autoGroups, _ := changed.GetAutoGroups()
	common.ApiSuccess(c, &tokenResponse{Token: changed, AutoGroups: autoGroups, GroupDisplay: buildTokenGroupDisplay(changed)})
}

func recordTokenSecretAudit(c *gin.Context, token *model.Token, action string) {
	model.RecordAuditLog(c, model.AuditLog{UserId: c.GetInt("id"), ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation, Action: "token.secret." + action, Success: true, Content: "API key secret operation completed", Other: model.AuditOther{Op: &model.AuditOperation{Action: action, Params: model.AuditFields{"token_id": token.Id, "credential_version": token.CredentialVersion}}}})
}

func RegisterTokenSecretRoutes(group *gin.RouterGroup) {
	group.POST("/:id/prepare-rotate", middleware.CriticalRateLimit(), middleware.DisableCache(), PrepareTokenRotateVerification)
	group.POST("/:id/secret/prepare", middleware.CriticalRateLimit(), middleware.DisableCache(), PrepareTokenSecret)
	group.POST("/:id/secret/read", middleware.CriticalRateLimit(), middleware.DisableCache(), ReadTokenSecret)
	group.PUT("/:id/secret", middleware.CriticalRateLimit(), middleware.DisableCache(), SaveTokenSecret)
	group.DELETE("/:id/secret", middleware.CriticalRateLimit(), middleware.DisableCache(), DeleteTokenSecret)
	group.POST("/:id/rotate", middleware.CriticalRateLimit(), middleware.DisableCache(), RotateTokenSecret)
}
