package controller

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type Verify2FARequest struct {
	Code      string `json:"code" binding:"required"`
	FlowToken string `json:"flow_token,omitempty"`
}

func Setup2FA(c *gin.Context) {
	authorization := middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopeTwoFASetup})
	if authorization == nil {
		return
	}
	identity, _ := middleware.GetStepUpIdentity(c)
	setup, err := service.StartTwoFASetup(identity, authorization)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	recordUserSecurityAudit(c, identity.UserID, "user.2fa_setup", nil)
	common.ApiSuccess(c, setup)
}

func Enable2FA(c *gin.Context) {
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok {
		writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
		return
	}
	var req Verify2FARequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := service.FinishTwoFASetup(identity, req.FlowToken, req.Code); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	bundle, err := service.AdvanceCurrentSessionToUserVersion(identity, "twofa_enabled")
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	recordUserSecurityAudit(c, identity.UserID, "user.2fa_enable", nil)
	common.ApiSuccess(c, authRotationData(bundle))
}

// Disable2FA 禁用2FA
func Disable2FA(c *gin.Context) {
	if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopeTwoFADisable}) == nil {
		return
	}
	identity, _ := middleware.GetStepUpIdentity(c)
	userId := identity.UserID
	if err := model.DisableTwoFAForSession(identity); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	bundle, err := service.AdvanceCurrentSessionToUserVersion(identity, "twofa_disabled")
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}

	// 记录操作日志
	recordUserSecurityAudit(c, userId, "user.2fa_disable_self", nil)

	common.ApiSuccessT(c, "Two-factor authentication disabled", authRotationData(bundle))
}

// Get2FAStatus 获取用户2FA状态
func Get2FAStatus(c *gin.Context) {
	userId := c.GetInt("id")

	twoFA, err := model.GetTwoFAByUserId(userId)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}

	status := map[string]any{
		"enabled": false,
		"locked":  false,
	}

	if twoFA != nil {
		status["enabled"] = twoFA.IsEnabled
		status["locked"] = twoFA.IsLocked()
		if twoFA.IsEnabled {
			// 获取剩余备用码数量
			backupCount, err := model.GetUnusedBackupCodeCount(userId)
			if err != nil {
				common.SysLog(common.LogText("failed to count backup codes: %s", err.Error()))
			} else {
				status["backup_codes_remaining"] = backupCount
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    status,
	})
}

// RegenerateBackupCodes 重新生成备用码
func RegenerateBackupCodes(c *gin.Context) {
	if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopeTwoFABackupCodes}) == nil {
		return
	}
	identity, _ := middleware.GetStepUpIdentity(c)
	userId := identity.UserID
	// 生成新的备用码
	backupCodes, err := common.GenerateBackupCodes()
	if err != nil {
		common.ApiErrorT(c, "Failed to regenerate backup codes")
		common.SysLog(common.LogText("failed to generate backup codes: %s", err.Error()))
		return
	}

	// 保存新的备用码并原子推进用户鉴权版本
	if err := model.ReplaceBackupCodesForSession(identity, backupCodes); err != nil {
		common.ApiErrorT(c, "Failed to save backup codes")
		common.SysLog(common.LogText("failed to save backup codes: %s", err.Error()))
		return
	}
	bundle, err := service.AdvanceCurrentSessionToUserVersion(identity, "twofa_backup_codes_regenerated")
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}

	// 记录操作日志
	recordUserSecurityAudit(c, userId, "user.2fa_backup_codes", nil)

	data := authRotationData(bundle)
	data["backup_codes"] = backupCodes
	common.ApiSuccessT(c, "Backup codes regenerated successfully", data)
}

// Verify2FALogin 登录时验证2FA
func Verify2FALogin(c *gin.Context) {
	VerifyLogin(c)
}

// Admin2FAStats 管理员获取2FA统计信息
func Admin2FAStats(c *gin.Context) {
	stats, err := model.GetTwoFAStats()
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    stats,
	})
}

// AdminDisable2FA 管理员强制禁用用户2FA
func AdminDisable2FA(c *gin.Context) {
	userIdStr := c.Param("id")
	userId, err := strconv.Atoi(userIdStr)
	if err != nil || userId <= 0 {
		common.ApiErrorT(c, "Invalid user ID")
		return
	}
	var request struct {
		Reason string `json:"reason"`
	}
	if common.DecodeJson(c.Request.Body, &request) != nil {
		common.ApiErrorT(c, "A reset reason between 1 and 500 characters is required.")
		return
	}
	reason, err := model.NormalizeTwoFAResetReason(request.Reason)
	if err != nil {
		common.ApiErrorT(c, "A reset reason between 1 and 500 characters is required.")
		return
	}

	// 检查目标用户权限
	targetUser, err := model.GetUserById(userId, false)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiErrorT(c, "User does not exist")
		return
	}
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}

	myRole := c.GetInt("role")
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok || userId == identity.UserID || targetUser.SubsiteID != identity.SubsiteID || !canManageTargetRole(myRole, targetUser.Role) {
		common.ApiErrorT(c, "No permission to change the 2FA settings of users at the same or higher level")
		return
	}
	authorization := requireAdminUserProof(c, service.VerificationScopeAdminUserTwoFADisable, service.AdminUserTwoFAResetContext{UserID: userId, Reason: reason})
	if authorization == nil {
		return
	}

	reset, err := model.AdminResetTwoFA(authorization, userId, reason)
	if err != nil {
		if errors.Is(err, model.ErrTwoFANotEnabled) {
			common.ApiErrorT(c, "Two-factor authentication is not enabled.")
			return
		}
		if errors.Is(err, model.ErrAdminTwoFAResetForbidden) {
			writeSecurityOperationError(c, service.ErrVerificationForbidden)
			return
		}
		writeSecurityOperationError(c, err)
		return
	}
	incomplete := reset.IncompleteSteps
	if reset.TargetUser.Email == "" {
		incomplete = append(incomplete, "notification")
	} else if err := service.NotifyAccountSecurityChangeForUser(userId, service.AccountMailLanguage(c, userId), reset.TargetUser.Email, "email.security.admin_totp_reset", map[string]any{
		"Reason": reason, "Time": time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		common.SysLog(common.LogText("failed to deliver administrative TOTP reset notice: %s", err.Error()))
		incomplete = append(incomplete, "notification")
	}
	params := model.AuditFields{
		"target_user_id": userId, "username": reset.TargetUser.Username, "reason": reason,
		"verification_method": authorization.Method, "passkeys_preserved": true,
		"sessions_revoked": reset.SessionsRevoked, "authorizations_revoked": reset.AuthorizationsRevoked,
		"incomplete_steps": append([]string{}, incomplete...),
	}
	if err := model.RecordAuditLog(c, model.AuditLog{
		UserId: identity.UserID, Username: c.GetString("username"), ActorRole: myRole,
		Category: model.AuditCategoryOperation, Action: "user.2fa_disable", Status: http.StatusOK, Success: true,
		Content: auditContentEN("user.2fa_disable", params),
		Other:   model.AuditOther{Op: &model.AuditOperation{Action: "user.2fa_disable", Params: params}, AdminInfo: auditOperatorInfo(c)},
	}); err != nil {
		incomplete = append(incomplete, "audit")
	}
	markAuditLogged(c)
	data := map[string]any{
		"reset_completed": true, "passkeys_preserved": true, "sessions_revoked": reset.SessionsRevoked,
		"authorizations_revoked": reset.AuthorizationsRevoked, "incomplete_steps": incomplete,
	}
	if len(incomplete) > 0 {
		common.ApiSuccessT(c, "TOTP was reset. Some follow-up steps need attention; do not repeat the reset.", data)
		return
	}
	common.ApiSuccessT(c, "Two-factor authentication reset", data)
}
