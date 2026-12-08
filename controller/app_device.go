package controller

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func AppDeviceCode(c *gin.Context) {
	setAuthNoStore(c)
	var input struct {
		Client     string `json:"client"`
		DeviceName string `json:"device_name"`
	}
	if c.ShouldBindJSON(&input) != nil {
		writeAppDeviceInvalid(c)
		return
	}
	code, err := service.CreateAppDeviceCode(c.Request.Context(), input.Client, input.DeviceName)
	if err != nil {
		writeAppDeviceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": code})
}

func AppDeviceToken(c *gin.Context) {
	setAuthNoStore(c)
	var input struct {
		DeviceCode string `json:"device_code"`
	}
	if c.ShouldBindJSON(&input) != nil || len(input.DeviceCode) > 128 {
		writeAppDeviceInvalid(c)
		return
	}
	result, bundle, err := service.PollAppDevice(input.DeviceCode, service.SubsiteTenantID(c.Request.Context()), c.ClientIP(), c.Request.UserAgent())
	if err != nil {
		writeAppDeviceError(c, err)
		return
	}
	if result.Error != "" {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "", "code": "APP_DEVICE_" + strings.ToUpper(result.Error), "data": gin.H{"error": result.Error, "interval": result.Interval}})
		return
	}
	service.WriteRefreshCookie(c, bundle.RefreshToken)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"user": buildSelfUserData(result.User), "access_token": bundle.AccessToken, "access_expires_at": bundle.AccessExpiresAt, "token_type": bundle.TokenType, "session": bundle.Session}})
}

func InspectAppDevice(c *gin.Context) {
	setAuthNoStore(c)
	if _, ok := requireAppDeviceSession(c); !ok {
		return
	}
	code := service.NormalizeAppDeviceUserCode(c.Query("code"))
	if code == "" {
		writeAppDeviceInvalid(c)
		return
	}
	row, err := model.FindAppDeviceAuthorization(service.AppDeviceHash(code), service.SubsiteTenantID(c.Request.Context()), time.Now().Unix())
	if err != nil {
		writeAppDeviceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"request_id": row.DeviceHash, "user_code": code, "client": row.Client, "device_name": row.DeviceName, "expires_at": row.ExpiresAt, "operation": service.AppDeviceApprovalOperation(row.DeviceHash)}})
}

func ApproveAppDevice(c *gin.Context) { decideAppDevice(c, true) }
func DenyAppDevice(c *gin.Context)    { decideAppDevice(c, false) }

func decideAppDevice(c *gin.Context, approve bool) {
	setAuthNoStore(c)
	identity, ok := requireAppDeviceSession(c)
	if !ok {
		return
	}
	var input struct {
		RequestID string `json:"request_id"`
	}
	if c.ShouldBindJSON(&input) != nil || len(input.RequestID) != 64 {
		writeAppDeviceInvalid(c)
		return
	}
	var proof *model.AuthFlowAuthorization
	if approve {
		proof = middleware.PrepareSecurityProof(c, service.AppDeviceApprovalOperation(input.RequestID))
		if proof == nil {
			return
		}
	}
	if err := service.DecideAppDevice(input.RequestID, identity, approve, proof); err != nil {
		writeAppDeviceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"approved": approve}})
}

func writeAppDeviceInvalid(c *gin.Context) {
	c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "APP_DEVICE_INVALID", "message": "Device authorization is invalid or has expired."})
}

func requireAppDeviceSession(c *gin.Context) (service.AuthIdentity, bool) {
	identity, ok := requireBrowserSession(c)
	if !ok {
		return identity, false
	}
	if _, machine := model.ParseAccessTokenSessionID(identity.SessionID); machine {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "code": "AUTH_SESSION_REQUIRED", "message": "a dashboard login session is required"})
		return service.AuthIdentity{}, false
	}
	return identity, true
}

func writeAppDeviceError(c *gin.Context, err error) {
	if errors.Is(err, model.ErrAppDeviceInvalid) {
		writeAppDeviceInvalid(c)
		return
	}
	if errors.Is(err, service.ErrVerificationUnavailable) || errors.Is(err, service.ErrVerificationContextInvalid) || errors.Is(err, service.ErrProofContext) || errors.Is(err, model.ErrAuthFlowInvalid) || errors.Is(err, model.ErrUserSessionInactive) {
		writeSecurityOperationError(c, err)
		return
	}
	writeAuthSessionError(c, err)
}
