package controller

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func emailBlacklistAdmin(c *gin.Context) bool {
	c.Header("Cache-Control", "no-store")
	if c.GetInt("id") <= 0 || c.GetInt("role") < common.RoleAdminUser || service.SubsiteTenantID(c.Request.Context()) != 0 {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Administrator permission required"))
		return false
	}
	return true
}

func emailBlacklistError(c *gin.Context, err error) {
	if errors.Is(err, model.ErrEmailBlacklistInput) || errors.Is(err, model.ErrBatchDisableUserIDs) {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to process the email blacklist."))
}

func emailBlacklistProof(c *gin.Context, context map[string]any) bool {
	raw, err := common.Marshal(context)
	if err != nil {
		emailBlacklistError(c, err)
		return false
	}
	return middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopeEmailBlacklistManage, Context: raw}) != nil
}

func GetRegistrationEmailBlacklist(c *gin.Context) {
	if !emailBlacklistAdmin(c) {
		return
	}
	emails, err := model.GetRegistrationEmailBlacklist()
	if err != nil {
		emailBlacklistError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"emails": emails, "max": model.MaxRegistrationEmailBlacklistSize})
}

func UpdateRegistrationEmailBlacklist(c *gin.Context) {
	if !emailBlacklistAdmin(c) {
		return
	}
	if c.GetInt("role") < common.RoleRootUser {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Super administrator permission required"))
		return
	}
	var request struct {
		Emails *[]string `json:"emails"`
	}
	if common.DecodeJson(c.Request.Body, &request) != nil || request.Emails == nil {
		emailBlacklistError(c, model.ErrEmailBlacklistInput)
		return
	}
	emails, err := model.NormalizeRegistrationEmailBlacklist(*request.Emails)
	if err != nil {
		emailBlacklistError(c, err)
		return
	}
	if !emailBlacklistProof(c, map[string]any{"action": "policy", "emails": emails}) {
		return
	}
	saved, added, err := model.SetRegistrationEmailBlacklist(emails)
	if err != nil {
		emailBlacklistError(c, err)
		return
	}
	recordManageAudit(c, "registration_email_blacklist.update", map[string]any{"count": len(saved), "added": len(added)})
	common.ApiSuccess(c, gin.H{"emails": saved, "added": added, "max": model.MaxRegistrationEmailBlacklistSize})
}

func FindBlacklistedEmailUsers(c *gin.Context) {
	if !emailBlacklistAdmin(c) {
		return
	}
	var request struct {
		Emails *[]string `json:"emails"`
	}
	if common.DecodeJson(c.Request.Body, &request) != nil || request.Emails == nil {
		emailBlacklistError(c, model.ErrEmailBlacklistInput)
		return
	}
	users, err := model.FindActiveUsersByBlacklistedEmails(c.Request.Context(), *request.Emails)
	if err != nil {
		emailBlacklistError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": users, "total": len(users)})
}

func BatchDisableBlacklistedEmailUsers(c *gin.Context) {
	if !emailBlacklistAdmin(c) {
		return
	}
	var request struct {
		UserIDs []int `json:"user_ids"`
	}
	if common.DecodeJson(c.Request.Body, &request) != nil {
		emailBlacklistError(c, model.ErrBatchDisableUserIDs)
		return
	}
	ids, err := model.NormalizeBatchDisableUserIDs(request.UserIDs)
	if err != nil {
		emailBlacklistError(c, err)
		return
	}
	if !emailBlacklistProof(c, map[string]any{"action": "disable", "user_ids": ids}) {
		return
	}
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok {
		writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
		return
	}
	result, err := model.BatchDisableOrdinaryUsers(c.Request.Context(), identity, ids)
	if err != nil {
		emailBlacklistError(c, err)
		return
	}
	recordManageAudit(c, "registration_email_blacklist.disable_users", map[string]any{"user_ids": result.UserIDs, "affected": result.Affected, "revoked_sessions": result.RevokedSessions, "cache_warning": result.CacheWarning})
	common.ApiSuccess(c, result)
}
