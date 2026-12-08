package middleware

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// CheckTokenAdmissionIP applies the explicit blacklist to every authenticated
// gateway endpoint, including read-only endpoints. Existing allowlists still run.
func CheckTokenAdmissionIP(c *gin.Context, token *model.Token) bool {
	if token == nil || token.Admission.CheckClientIP(c.ClientIP()) != nil {
		abortWithOpenAiMessage(c, http.StatusForbidden, "Client IP is blocked for this API key")
		return false
	}
	return true
}

// BeginTokenAdmission belongs after normal token/user/tenant/group validation
// and before the execution handler. The caller defers release through the full
// HTTP/SSE/WebSocket handler so a disconnect cannot release a still-draining turn.
func BeginTokenAdmission(c *gin.Context, token *model.Token) (func(), bool) {
	if !CheckTokenAdmissionIP(c, token) {
		return nil, false
	}
	if !token.Admission.HasExecutionLimits() {
		recordTokenAdmissionSample(c, token)
		return func() {}, true
	}
	var user model.User
	err := model.DB.WithContext(c.Request.Context()).First(&user, token.UserId).Error
	if err != nil {
		abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "API key admission is temporarily unavailable")
		return nil, false
	}
	userGroup, userAuthVersion := user.Group, user.AuthVersion
	revalidate := func(ctx context.Context) error {
		var current model.User
		err := model.DB.WithContext(ctx).First(&current, token.UserId).Error
		if err != nil {
			return err
		}
		if current.Status != common.UserStatusEnabled || current.SubsiteID != token.SubsiteID || current.Group != userGroup || current.AuthVersion != userAuthVersion {
			return model.ErrTokenAdmissionChanged
		}
		if err := service.ValidateSubsiteIdentity(ctx, current.SubsiteID); err != nil {
			return model.ErrTokenAdmissionChanged
		}
		if token.Group != "" && token.Group != "auto" && !service.IsRequestSelectableGroup(c, current.Group, token.Group) {
			return model.ErrTokenAdmissionChanged
		}
		if _, err := model.AuthorizeTeamToken(token.Id); err != nil {
			return model.ErrTokenAdmissionChanged
		}
		return nil
	}
	reservation, err := model.AcquireTokenAdmission(c.Request.Context(), token, revalidate)
	if err != nil {
		status := http.StatusServiceUnavailable
		message := "API key admission is temporarily unavailable"
		if model.IsTokenAdmissionLimit(err) {
			status = http.StatusTooManyRequests
			message = err.Error()
			c.Header("Retry-After", "1")
		}
		if errors.Is(err, model.ErrTokenAdmissionChanged) {
			status = http.StatusUnauthorized
			message = "API key permissions changed; retry the request"
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusRequestTimeout
			message = "API key request was cancelled while waiting"
		}
		abortWithOpenAiMessage(c, status, message)
		return nil, false
	}
	c.Request = c.Request.WithContext(reservation.Context)
	recordTokenAdmissionSample(c, token)
	return reservation.Release, true
}

func recordTokenAdmissionSample(c *gin.Context, token *model.Token) {
	if token.Admission.AutoBlockDatacenterIPs {
		sampleCtx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		_ = model.RecordTokenAdmissionIP(sampleCtx, token.Id, c.ClientIP())
		cancel()
	}
}
