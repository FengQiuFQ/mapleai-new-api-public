package controller

import (
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func writeAppTokenProofError(c *gin.Context, err error) {
	if errors.Is(err, model.ErrTokenCreateVerificationConflict) || errors.Is(err, model.ErrTokenCreateVerificationRequired) {
		tokenCreateVerificationError(c, err)
		return
	}
	writeSecurityOperationError(c, err)
}

func StartAppTokenProof(c *gin.Context) {
	identity, ok := requireAppDeviceSession(c)
	if !ok {
		return
	}
	setAuthNoStore(c)
	var input struct {
		Operation service.VerificationOperation `json:"operation"`
	}
	if common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &input) != nil {
		writeSecurityOperationError(c, service.ErrVerificationContextInvalid)
		return
	}
	result, err := service.StartAppTokenProof(c.Request.Context(), identity, input.Operation)
	if err != nil {
		writeAppTokenProofError(c, err)
		return
	}
	recordUserSecurityAudit(c, identity.UserID, "app.token.proof.start", map[string]any{"scope": "token.create"})
	common.ApiSuccess(c, result)
}

func InspectAppTokenProof(c *gin.Context) {
	identity, ok := requireAppDeviceSession(c)
	if !ok {
		return
	}
	setAuthNoStore(c)
	result, err := service.InspectAppTokenProof(c.Request.Context(), c.Query("request_id"), identity)
	if err != nil {
		writeAppTokenProofError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func ApproveAppTokenProof(c *gin.Context) { decideAppTokenProof(c, true) }
func DenyAppTokenProof(c *gin.Context)    { decideAppTokenProof(c, false) }

func decideAppTokenProof(c *gin.Context, approve bool) {
	identity, ok := requireAppDeviceSession(c)
	if !ok {
		return
	}
	setAuthNoStore(c)
	var input struct {
		RequestID string `json:"request_id"`
	}
	if common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &input) != nil {
		writeSecurityOperationError(c, service.ErrVerificationContextInvalid)
		return
	}
	view, err := service.InspectAppTokenProof(c.Request.Context(), input.RequestID, identity)
	if err != nil {
		writeAppTokenProofError(c, err)
		return
	}
	var proof *model.AuthFlowAuthorization
	if approve {
		proof = middleware.PrepareSecurityProof(c, view.Operation)
		if proof == nil {
			return
		}
	}
	if err := service.DecideAppTokenProof(c.Request.Context(), input.RequestID, identity, approve, proof); err != nil {
		writeAppTokenProofError(c, err)
		return
	}
	recordUserSecurityAudit(c, identity.UserID, "app.token.proof.decide", map[string]any{"approved": approve, "scope": "token.create"})
	common.ApiSuccess(c, gin.H{"approved": approve})
}

func PollAppTokenProof(c *gin.Context)   { pollAppTokenProof(c, false) }
func CancelAppTokenProof(c *gin.Context) { pollAppTokenProof(c, true) }

func pollAppTokenProof(c *gin.Context, cancel bool) {
	identity, ok := requireAppDeviceSession(c)
	if !ok {
		return
	}
	setAuthNoStore(c)
	var input struct {
		RequestID string `json:"request_id"`
	}
	if common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &input) != nil {
		writeSecurityOperationError(c, service.ErrVerificationContextInvalid)
		return
	}
	result, err := service.PollAppTokenProof(c.Request.Context(), input.RequestID, identity, cancel)
	if err != nil {
		writeAppTokenProofError(c, err)
		return
	}
	if cancel {
		recordUserSecurityAudit(c, identity.UserID, "app.token.proof.cancel", map[string]any{"result": result.Error})
	}
	if result.Error != "" {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "", "code": "APP_TOKEN_PROOF_" + strings.ToUpper(result.Error), "data": result})
		return
	}
	recordUserSecurityAudit(c, identity.UserID, "app.token.proof.redeem", map[string]any{"scope": result.Proof.Scope, "method": result.Proof.Method})
	common.ApiSuccess(c, result.Proof)
}

func RegisterAppTokenProofRoutes(app *gin.RouterGroup) {
	proof := app.Group("/token/proof")
	// Native callers present their real session bearer, not browser Origin.
	proof.POST("/start", middleware.CriticalRateLimit(), middleware.UserCriticalRateLimit("app-token-proof"), StartAppTokenProof)
	proof.POST("/poll", middleware.AppDevicePollRateLimit(), PollAppTokenProof)
	proof.POST("/cancel", middleware.AppDeviceInspectRateLimit(), CancelAppTokenProof)
	browser := proof.Group("", middleware.SessionCookieOriginGuard(), middleware.AppDeviceInspectRateLimit())
	browser.GET("/authorization", InspectAppTokenProof)
	browser.POST("/approve", ApproveAppTokenProof)
	browser.POST("/deny", DenyAppTokenProof)
}
