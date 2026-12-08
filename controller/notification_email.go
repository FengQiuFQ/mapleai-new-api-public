package controller

import (
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func ListNotificationEmails(c *gin.Context) {
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok {
		writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
		return
	}
	rows, err := model.ListNotificationEmails(identity.UserID)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	common.ApiSuccess(c, rows)
}

func SendNotificationEmailVerification(c *gin.Context) {
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok {
		writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
		return
	}
	var request struct {
		Email string `json:"email"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		writeSecurityOperationError(c, service.ErrAccountEmailInvalid)
		return
	}
	flow, err := service.StartNotificationEmail(identity, request.Email, service.AccountMailLanguage(c, identity.UserID))
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	common.ApiSuccess(c, flow)
}

func ConfirmNotificationEmail(c *gin.Context) {
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok {
		writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
		return
	}
	var request struct {
		FlowToken string `json:"flow_token"`
		Code      string `json:"code"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil || request.FlowToken == "" {
		writeSecurityOperationError(c, model.ErrAuthFlowInvalid)
		return
	}
	if err := model.ConfirmNotificationEmail(identity, request.FlowToken, request.Code); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func SetNotificationEmail(c *gin.Context) {
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok {
		writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		writeSecurityOperationError(c, model.ErrAuthFlowInvalid)
		return
	}
	var request struct {
		Enabled *bool `json:"enabled"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil || request.Enabled == nil {
		writeSecurityOperationError(c, model.ErrAuthFlowInvalid)
		return
	}
	if err := model.UpdateNotificationEmail(identity, id, *request.Enabled, false); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func DeleteNotificationEmail(c *gin.Context) {
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok {
		writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		writeSecurityOperationError(c, model.ErrAuthFlowInvalid)
		return
	}
	if err := model.UpdateNotificationEmail(identity, id, false, true); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}
