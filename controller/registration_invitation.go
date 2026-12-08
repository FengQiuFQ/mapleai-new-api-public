package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func registrationInvitationAdmin(c *gin.Context) bool {
	c.Header("Cache-Control", "no-store")
	if c.GetInt("id") <= 0 || c.GetInt("role") < common.RoleAdminUser {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Administrator permission required"))
		return false
	}
	return true
}

func registrationInvitationError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	message := "Failed to process registration invitation"
	switch {
	case errors.Is(err, model.ErrRegistrationInvitationConflict):
		status, message = http.StatusConflict, model.ErrRegistrationInvitationConflict.Error()
	case errors.Is(err, model.ErrRegistrationInvitationInput):
		status, message = http.StatusBadRequest, model.ErrRegistrationInvitationInput.Error()
	case errors.Is(err, model.ErrRegistrationInvitationRequired), errors.Is(err, model.ErrRegistrationInvitationInvalid):
		status, message = http.StatusBadRequest, err.Error()
	}
	common.ApiErrorStatus(c, status, common.NewMessage(message))
}

func registrationInvitationProof(c *gin.Context, context map[string]any) bool {
	raw, err := common.Marshal(context)
	if err != nil {
		registrationInvitationError(c, err)
		return false
	}
	return middleware.RequireSecurityProof(c, service.VerificationOperation{
		Scope: service.VerificationScopeRegistrationInvitationManage, Context: raw,
	}) != nil
}

func GetRegistrationInvitationPolicy(c *gin.Context) {
	if !registrationInvitationAdmin(c) {
		return
	}
	common.ApiSuccess(c, gin.H{"required": model.RegistrationInvitationRequired()})
}

func SetRegistrationInvitationPolicy(c *gin.Context) {
	if !registrationInvitationAdmin(c) {
		return
	}
	if c.GetInt("role") < common.RoleRootUser {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Super administrator permission required"))
		return
	}
	var request struct {
		Required *bool `json:"required"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil || request.Required == nil {
		registrationInvitationError(c, model.ErrRegistrationInvitationInput)
		return
	}
	if !registrationInvitationProof(c, map[string]any{"action": "policy", "required": *request.Required}) {
		return
	}
	if err := model.UpdateOptionsBulk(map[string]string{
		model.RegistrationInvitationRequiredOption: strconv.FormatBool(*request.Required),
	}); err != nil {
		registrationInvitationError(c, err)
		return
	}
	recordManageAudit(c, "registration_invitation.policy", map[string]any{"required": *request.Required})
	common.ApiSuccess(c, gin.H{"required": *request.Required})
}

func GetRegistrationInvitations(c *gin.Context) {
	if !registrationInvitationAdmin(c) {
		return
	}
	page := common.GetPageQuery(c)
	rows, total, err := model.ListRegistrationInvitations(c.Query("search"), c.Query("status"), page.GetStartIdx(), page.GetPageSize())
	if err != nil {
		registrationInvitationError(c, err)
		return
	}
	page.SetTotal(int(total))
	page.SetItems(rows)
	c.Header("Cache-Control", "no-store")
	common.ApiSuccess(c, page)
}

func GenerateRegistrationInvitations(c *gin.Context) {
	if !registrationInvitationAdmin(c) {
		return
	}
	var request struct {
		Name      string `json:"name"`
		Count     int    `json:"count"`
		ExpiresAt int64  `json:"expires_at"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		registrationInvitationError(c, model.ErrRegistrationInvitationInput)
		return
	}
	request.Name = strings.TrimSpace(request.Name)
	if !registrationInvitationProof(c, map[string]any{"action": "generate", "name": request.Name,
		"count": request.Count, "expires_at": request.ExpiresAt}) {
		return
	}
	generated, err := model.GenerateRegistrationInvitations(request.Name, request.Count, request.ExpiresAt, c.GetInt("id"))
	if err != nil {
		registrationInvitationError(c, err)
		return
	}
	recordManageAudit(c, "registration_invitation.generate", map[string]any{"count": len(generated), "expires_at": request.ExpiresAt})
	c.Header("Cache-Control", "no-store")
	common.ApiSuccess(c, generated)
}

func UpdateRegistrationInvitation(c *gin.Context) {
	if !registrationInvitationAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		registrationInvitationError(c, model.ErrRegistrationInvitationInput)
		return
	}
	var request struct {
		Name            string `json:"name"`
		Status          string `json:"status"`
		ExpiresAt       int64  `json:"expires_at"`
		ExpectedVersion int64  `json:"expected_version"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		registrationInvitationError(c, model.ErrRegistrationInvitationInput)
		return
	}
	request.Name = strings.TrimSpace(request.Name)
	if !registrationInvitationProof(c, map[string]any{"action": "update", "invitation_id": id,
		"expected_version": request.ExpectedVersion, "name": request.Name, "status": request.Status, "expires_at": request.ExpiresAt}) {
		return
	}
	if err := model.UpdateRegistrationInvitation(id, request.ExpectedVersion, request.Name, request.Status, request.ExpiresAt); err != nil {
		registrationInvitationError(c, err)
		return
	}
	recordManageAudit(c, "registration_invitation.update", map[string]any{"id": id, "status": request.Status, "expires_at": request.ExpiresAt})
	common.ApiSuccess(c, nil)
}

func DeleteRegistrationInvitation(c *gin.Context) {
	if !registrationInvitationAdmin(c) {
		return
	}
	id, idErr := strconv.Atoi(c.Param("id"))
	version, versionErr := strconv.ParseInt(c.Query("expected_version"), 10, 64)
	if idErr != nil || versionErr != nil {
		registrationInvitationError(c, model.ErrRegistrationInvitationInput)
		return
	}
	if !registrationInvitationProof(c, map[string]any{"action": "delete", "invitation_id": id, "expected_version": version}) {
		return
	}
	if err := model.DeleteRegistrationInvitation(id, version); err != nil {
		registrationInvitationError(c, err)
		return
	}
	recordManageAudit(c, "registration_invitation.delete", map[string]any{"id": id})
	common.ApiSuccess(c, nil)
}

// ValidateRegistrationInvitation never reserves a code or reveals its metadata.
// The public route must use the existing critical/IP verification rate limiter.
func ValidateRegistrationInvitation(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if !model.RegistrationInvitationRequired() {
		common.ApiSuccess(c, gin.H{"valid": false, "error_code": "INVITATION_CODE_DISABLED"})
		return
	}
	var request struct {
		Code string `json:"code"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		registrationInvitationError(c, model.ErrRegistrationInvitationInput)
		return
	}
	err := model.ValidateRegistrationInvitation(request.Code)
	if errors.Is(err, model.ErrRegistrationInvitationRequired) || errors.Is(err, model.ErrRegistrationInvitationInvalid) {
		common.ApiSuccess(c, gin.H{"valid": false, "error_code": "INVITATION_CODE_INVALID"})
		return
	}
	if err != nil {
		registrationInvitationError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"valid": true})
}
