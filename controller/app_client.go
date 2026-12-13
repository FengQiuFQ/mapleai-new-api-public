package controller

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func EnsureAppClientToken(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Security-Prepare", "/api/token/prepare-create")
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
	var request struct {
		DeviceID   string `json:"device_id"`
		Name       string `json:"name"`
		Group      string `json:"group"`
		RecoveryID string `json:"recovery_id"`
	}
	if err != nil || !utf8.Valid(body) || common.DecodeJsonBody(bytes.NewReader(body), &request) != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	request.Name = strings.TrimSpace(request.Name)
	if request.RecoveryID != "" {
		if _, err := hex.DecodeString(request.RecoveryID); err != nil || len(request.RecoveryID) != 64 || strings.ToLower(request.RecoveryID) != request.RecoveryID {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
	}
	if request.DeviceID == "" || len(request.DeviceID) > 128 || strings.ContainsFunc(request.DeviceID, unicode.IsControl) || request.Name == "" || len(request.Name) > 50 || strings.ContainsFunc(request.Name, unicode.IsControl) || request.Group == "" || !utf8.ValidString(request.Group) || utf8.RuneCountInString(request.Group) > 64 || strings.ContainsFunc(request.Group, unicode.IsControl) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	userGroup, err := getTokenRequestUserGroup(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if _, err := appClientGroups(c, userGroup, request.Group); err != nil {
		common.ApiErrorStatus(c, http.StatusForbidden, err)
		return
	}
	userID, tenantID := c.GetInt("id"), service.SubsiteTenantID(c.Request.Context())
	authorization, ok := requireTokenIssuanceVerification(c, "create", nil, body, func() bool {
		if request.RecoveryID != "" {
			return true
		}
		info, err := model.InspectAppClientToken(c.Request.Context(), userID, tenantID, request.DeviceID, request.Group)
		if err != nil {
			appClientTokenError(c, info, err)
			return false
		}
		return true
	})
	if !ok {
		return
	}
	if request.RecoveryID != "" && authorization.Authorization == nil {
		tokenCreateVerificationError(c, model.ErrTokenCreateVerificationRequired)
		return
	}
	candidate := &model.Token{UserId: userID, SubsiteID: tenantID, Name: request.Name, Group: request.Group,
		Status: common.TokenStatusEnabled, CreatedTime: common.GetTimestamp(), AccessedTime: common.GetTimestamp(), ExpiredTime: -1, UnlimitedQuota: true, AllowUserQuotaQuery: true}
	var result *model.AppClientTokenResult
	err = model.WithTokenCreateVerification(c.Request.Context(), authorization, func(tx *gorm.DB) error {
		var ensureErr error
		result, ensureErr = model.EnsureAppClientToken(tx, candidate, request.DeviceID, request.RecoveryID, operation_setting.GetMaxUserTokens())
		return ensureErr
	})
	if err != nil {
		appClientTokenError(c, result, err)
		return
	}
	params := model.AuditFields{"id": result.ID, "created": result.Created}
	if result.ReplacedID != 0 {
		params["replaced_id"] = result.ReplacedID
	}
	model.RecordAuditLog(c, model.AuditLog{UserId: candidate.UserId, ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation, Action: "app.token.ensure", Success: true, Content: "Application API key issued or reused",
		Other: model.AuditOther{Op: &model.AuditOperation{Action: "app.token.ensure", Params: params}}})
	common.ApiSuccess(c, result)
}

func appClientTokenError(c *gin.Context, result *model.AppClientTokenResult, err error) {
	var code string
	switch {
	case errors.Is(err, model.ErrAppClientTokenInactive):
		code = "token_disabled"
		if result.Status == common.TokenStatusExpired {
			code = "token_expired"
		} else if result.Status == common.TokenStatusExhausted {
			code = "insufficient_quota"
		}
	case errors.Is(err, model.ErrAppClientTokenDeleted):
		code = "token_deleted"
	case errors.Is(err, model.ErrTokenCredentialChanged):
		code = "token_credential_changed"
	case errors.Is(err, model.ErrAppClientRecoveryStale):
		code = "token_recovery_stale"
	case errors.Is(err, model.ErrTokenCreationLimit):
		code = "token_limit_reached"
	case errors.Is(err, model.ErrTokenCreateVerificationRequired), errors.Is(err, model.ErrTokenCreateVerificationConflict), errors.Is(err, model.ErrUserSessionInactive), errors.Is(err, model.ErrAuthFlowConsumed), errors.Is(err, model.ErrAuthFlowExpired), errors.Is(err, model.ErrAuthFlowInvalid):
		tokenCreateVerificationError(c, err)
		return
	default:
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error(), "code": code, "data": result})
}

func appClientGroups(c *gin.Context, userGroup, group string) ([]string, error) {
	if group == "auto" {
		if service.SubsiteTenantID(c.Request.Context()) == 0 {
			if _, ok := service.GetUserUsableGroups(userGroup)["auto"]; !ok {
				return nil, model.ErrSubsiteForbidden
			}
		}
		groups := service.GetRequestAutoGroups(c, userGroup)
		if len(groups) == 0 {
			return nil, model.ErrSubsiteForbidden
		}
		return groups, nil
	}
	if !service.IsRequestSelectableGroup(c, userGroup, group) {
		return nil, model.ErrSubsiteForbidden
	}
	return []string{group}, nil
}

type appClientModelPricing struct {
	model.Pricing
	Input      *float64 `json:"input,omitempty"`
	Output     *float64 `json:"output,omitempty"`
	Unit       string   `json:"unit,omitempty"`
	GroupRatio *float64 `json:"group_ratio,omitempty"`
	Dynamic    bool     `json:"dynamic"`
}

type appClientModel struct {
	ID                 string                `json:"id"`
	DisplayName        string                `json:"display_name"`
	Vendor             string                `json:"vendor,omitempty"`
	Pricing            appClientModelPricing `json:"pricing"`
	GroupRatios        map[string]float64    `json:"group_ratios"`
	RequestGroupRatios map[string]float64    `json:"request_group_ratios"`
}

func GetAppClientModels(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	user, err := model.GetUserById(c.GetInt("id"), false)
	if err != nil || user.SubsiteID != service.SubsiteTenantID(c.Request.Context()) {
		common.ApiErrorStatus(c, http.StatusForbidden, service.ErrAuthTokenInvalid)
		return
	}
	defaultGroup := user.Group
	if _, managed := model.CurrentPricingGroups().Access[user.Group]; managed && user.SubsiteID == 0 {
		groups := service.GetUserAutoGroup(user.Group)
		if len(groups) > 0 {
			defaultGroup = groups[0]
		}
	}
	group := c.DefaultQuery("group", defaultGroup)
	groups, err := appClientGroups(c, user.Group, group)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusForbidden, err)
		return
	}
	groups = service.FilterPubliclyVisibleGroups(user.SubsiteID, groups)
	owned := model.DB.WithContext(c.Request.Context()).Model(&model.Channel{}).Select("id").Where("status = ? AND subsite_id IN ?", common.ChannelStatusEnabled, []int{0, user.SubsiteID})
	var abilities []model.Ability
	if err := model.DB.WithContext(c.Request.Context()).Select([]string{"model", "group"}).Where(map[string]any{"group": groups}).Where("enabled = ? AND channel_id IN (?)", true, owned).Find(&abilities).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	available := make(map[string]map[string]bool)
	for _, ability := range abilities {
		if user.SubsiteID == 0 && !service.UserGroupAllowsModel(user.Group, ability.Model) {
			continue
		}
		if available[ability.Model] == nil {
			available[ability.Model] = make(map[string]bool)
		}
		available[ability.Model][ability.Group] = true
	}
	allowed := make(map[string]string, len(groups))
	tenantRates := make(map[string]*types.SubsiteBillingSnapshot, len(groups))
	for _, route := range groups {
		allowed[route] = ""
		if user.SubsiteID > 0 {
			snapshot, err := service.ResolveSubsiteBilling(c.Request.Context(), user.Id, route, false)
			if err != nil {
				common.ApiError(c, err)
				return
			}
			tenantRates[route] = snapshot
		}
	}
	vendors := make(map[int]string)
	for _, vendor := range model.GetVendors() {
		vendors[vendor.ID] = vendor.Name
	}
	rows := make([]appClientModel, 0, len(available))
	for _, pricing := range filterPricingByUsableGroups(model.GetPricing(), allowed) {
		routes := available[pricing.ModelName]
		pricing.EnableGroup = slices.DeleteFunc(pricing.EnableGroup, func(route string) bool { return !routes[route] })
		for route := range pricing.GroupBillingExpr {
			if !routes[route] {
				delete(pricing.GroupBillingExpr, route)
			}
		}
		configured := helper.HasModelBillingConfig(pricing.ModelName) || strings.TrimSpace(pricing.BillingExpr) != "" || len(pricing.GroupBillingExpr) > 0 || slices.ContainsFunc(pricing.BillingPluginVariants, func(variant model.PricingPluginVariant) bool { return strings.TrimSpace(variant.BillingExpr) != "" })
		if len(pricing.EnableGroup) == 0 || !configured {
			continue
		}
		row := appClientModel{ID: pricing.ModelName, DisplayName: pricing.ModelName, Vendor: vendors[pricing.VendorID], Pricing: appClientModelPricing{Pricing: pricing}, GroupRatios: map[string]float64{}, RequestGroupRatios: map[string]float64{}}
		for _, route := range pricing.EnableGroup {
			if _, ok := allowed[route]; ok {
				info := &relaycommon.RelayInfo{UserId: user.Id, UserGroup: user.Group, PerformanceSubsiteID: user.SubsiteID, UsingGroup: route, OriginModelName: pricing.ModelName, SubsiteBillingSnapshots: tenantRates}
				row.GroupRatios[route] = service.ResolveBillingGroupRatio(info, false).GroupRatio
				row.RequestGroupRatios[route] = service.ResolveBillingGroupRatio(info, true).GroupRatio
			}
		}
		row.Pricing.Dynamic = group == "auto" || pricing.BillingMode == "tiered_expr" || len(pricing.GroupBillingExpr) > 0 || len(pricing.BillingPluginVariants) > 0 || row.GroupRatios[group] != row.RequestGroupRatios[group]
		if !row.Pricing.Dynamic {
			ratio := row.GroupRatios[group]
			row.Pricing.GroupRatio = &ratio
		}
		if pricing.QuotaType == 0 && !row.Pricing.Dynamic && common.QuotaPerUnit > 0 {
			input := pricing.ModelRatio * 1000000 / common.QuotaPerUnit
			output := input * pricing.CompletionRatio
			row.Pricing.Input, row.Pricing.Output, row.Pricing.Unit = &input, &output, "1M tokens"
		}
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b appClientModel) int { return strings.Compare(a.ID, b.ID) })
	common.ApiSuccess(c, rows)
}

func GetAppClientUsageSummary(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	zone, err := time.LoadLocation(c.DefaultQuery("tz", "UTC"))
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	start, startErr := time.ParseInLocation("2006-01-02", c.Query("start"), zone)
	last, endErr := time.ParseInLocation("2006-01-02", c.Query("end"), zone)
	end := last.AddDate(0, 0, 1)
	groupBy := c.DefaultQuery("group_by", "day")
	if startErr != nil || endErr != nil || last.Before(start) || (groupBy != "day" && groupBy != "model") || end.Unix()-start.Unix() > operation_setting.GetLogSetting().MaxRangeSeconds() {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok || identity.SubsiteID != service.SubsiteTenantID(c.Request.Context()) {
		writeAuthSessionError(c, service.ErrAuthTokenInvalid)
		return
	}
	if err := model.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error { return model.ValidateAuthSessionWithTx(tx, identity) }); err != nil {
		writeAuthSessionError(c, service.ErrAuthTokenInvalid)
		return
	}
	result, err := model.GetAppClientUsage(c.Request.Context(), identity.UserID, identity.SubsiteID, start, end, groupBy)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}
