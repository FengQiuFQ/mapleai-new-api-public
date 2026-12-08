package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"io"
	"net/http"
	"strconv"
)

func subsiteInteractiveMain(c *gin.Context) {
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok || service.ValidateStepUpIdentity(identity) != nil {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "Please sign in again"})
		return
	}
	if _, tenant := service.SubsiteTenantFromContext(c.Request.Context()); tenant {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": model.ErrSubsiteForbidden.Error()})
		return
	}
	user, err := model.GetUserById(identity.UserID, false)
	if err != nil || user.SubsiteID != 0 || user.Status != common.UserStatusEnabled {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	c.Set("subsite_actor_id", identity.UserID)
	c.Next()
}

func subsiteOwner(c *gin.Context) {
	site, err := model.GetSubsiteByOwner(c.GetInt("subsite_actor_id"))
	if err != nil {
		subsiteResult(c, nil, model.ErrSubsiteForbidden)
		c.Abort()
		return
	}
	if c.Request.Method != http.MethodGet && site.Status != model.SubsiteActive {
		subsiteResult(c, nil, model.ErrSubsiteInactive)
		c.Abort()
		return
	}
	c.Set("managed_subsite", site)
	c.Next()
}

func subsitePlatformAdmin(c *gin.Context) {
	user, err := model.GetUserById(c.GetInt("subsite_actor_id"), false)
	if err != nil || user.Role < common.RoleAdminUser {
		subsiteResult(c, nil, model.ErrSubsiteForbidden)
		c.Abort()
		return
	}
	c.Next()
}

func managedSubsite(c *gin.Context) *model.Subsite {
	return c.MustGet("managed_subsite").(*model.Subsite)
}

func subsiteID(c *gin.Context, key string) int {
	id, err := strconv.Atoi(c.Param(key))
	if err != nil || id <= 0 {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		c.Abort()
		return 0
	}
	return id
}

func subsitePageQuery(c *gin.Context) *common.PageInfo {
	page := common.GetPageQuery(c)
	page.Page = max(1, min(page.Page, 1000000))
	page.PageSize = max(1, min(page.PageSize, 100))
	return page
}

func subsiteResult(c *gin.Context, data any, err error) {
	if err == nil {
		c.Header("Cache-Control", "no-store")
		common.ApiSuccess(c, data)
		return
	}
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, model.ErrSubsiteForbidden):
		status = http.StatusForbidden
	case errors.Is(err, model.ErrSubsiteApplyDisabled):
		status = http.StatusForbidden
	case errors.Is(err, model.ErrSubsiteApplyBalance), errors.Is(err, model.ErrWalletInsufficient):
		status = http.StatusPaymentRequired
	case errors.Is(err, model.ErrSubsiteInvalid), errors.Is(err, service.ErrSubsiteDomainInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, gorm.ErrRecordNotFound):
		status = http.StatusNotFound
	case errors.Is(err, model.ErrSubsiteConflict), errors.Is(err, model.ErrSubsiteInactive), errors.Is(err, model.ErrSubsiteDomainUnverified), errors.Is(err, model.ErrSubsiteApplyConsent), errors.Is(err, model.ErrWalletConflict), errors.Is(err, model.ErrWalletQuotaLimitExceeded):
		status = http.StatusConflict
	}
	if status == http.StatusInternalServerError {
		common.ApiErrorStatus(c, status, common.NewMessage("Please try again later."))
		return
	}
	common.ApiErrorStatus(c, status, err)
}

func subsiteBind(c *gin.Context, input any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil || common.Unmarshal(raw, input) != nil {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return false
	}
	digest := sha256.Sum256(raw)
	c.Set("subsite_body_digest", hex.EncodeToString(digest[:]))
	return true
}

func requireSubsiteProof(c *gin.Context, siteID int, action string, target int, revision int64, input any) bool {
	digest := c.GetString("subsite_body_digest")
	if digest == "" {
		encoded, err := common.Marshal(input)
		if err != nil {
			subsiteResult(c, nil, err)
			return false
		}
		sum := sha256.Sum256(encoded)
		digest = hex.EncodeToString(sum[:])
	}
	context, err := common.Marshal(service.SubsiteManageContext{SubsiteID: siteID, Action: action, TargetID: target, Revision: revision, Digest: digest})
	if err != nil {
		subsiteResult(c, nil, err)
		return false
	}
	return middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopeSubsiteManage, Context: context}) != nil
}
