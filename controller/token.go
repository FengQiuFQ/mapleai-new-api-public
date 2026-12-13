package controller

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type tokenAutoGroupsInput struct {
	Set    bool
	Groups []string
}

func (input *tokenAutoGroupsInput) UnmarshalJSON(data []byte) error {
	input.Set = true
	if strings.TrimSpace(string(data)) == "null" {
		input.Groups = nil
		return nil
	}
	return common.Unmarshal(data, &input.Groups)
}

type tokenRequest struct {
	model.Token
	RequestID  string                      `json:"request_id"`
	CustomKey  string                      `json:"custom_key"`
	Admission  *model.TokenAdmissionPolicy `json:"admission"`
	AutoGroups tokenAutoGroupsInput        `json:"auto_groups"`
	// 指针区分“未传”和显式 false：新建时未传即开启，更新时未传则保留原值。
	AllowUserQuotaQuery *bool `json:"allow_user_quota_query"`
}

type tokenResponse struct {
	*model.Token
	AutoGroups   []string           `json:"auto_groups"`
	GroupDisplay *tokenGroupDisplay `json:"group_display,omitempty"`
}

type tokenGroupDisplay struct {
	Label             string `json:"label"`
	Description       string `json:"desc,omitempty"`
	Platform          string `json:"platform,omitempty"`
	FreeFastEnabled   bool   `json:"free_fast_enabled"`
	FreeFastStartTime string `json:"free_fast_start_time,omitempty"`
	FreeFastEndTime   string `json:"free_fast_end_time,omitempty"`
}

// The key's existing route can remain usable after it leaves the public catalog.
// Project only public display fields, never the catalog's internal channel IDs.
func buildTokenGroupDisplay(token *model.Token) *tokenGroupDisplay {
	if token == nil || token.Group == "" || token.Group == "auto" {
		return nil
	}
	display := system_setting.GetGroupDisplay(token.Group)
	label, description := display.Label, setting.GetUsableGroupDescription(token.Group)
	if token.SubsiteID > 0 {
		var row model.SubsiteGroupConfig
		if err := model.DB.Select("display_name", "description").
			Where("subsite_id = ? AND route = ?", token.SubsiteID, token.Group).Take(&row).Error; err != nil {
			return nil
		}
		label, description = row.DisplayName, row.Description
		if label == "" {
			label = token.Group
		}
	} else if display.Description != nil {
		description = *display.Description
	}
	return &tokenGroupDisplay{
		Label: label, Description: description, Platform: display.Platform,
		FreeFastEnabled: display.FreeFastEnabled, FreeFastStartTime: display.FreeFastStartTime,
		FreeFastEndTime: display.FreeFastEndTime,
	}
}

func maxTokenQuota() int {
	quota, err := common.WalletQuotaFromDecimalStrict(
		decimal.NewFromInt(1_000_000_000).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
	)
	if err != nil {
		return common.MaxWalletQuota
	}
	return quota
}

func buildMaskedTokenResponse(token *model.Token) *tokenResponse {
	if token == nil {
		return nil
	}
	maskedToken := *token
	maskedToken.Key = token.GetMaskedKey()
	autoGroups, err := token.GetAutoGroups()
	if err != nil {
		common.SysError(common.LogText("failed to parse auto groups for token %d: %v", token.Id, err))
		autoGroups = nil
	}
	if len(autoGroups) == 0 {
		autoGroups = nil
	}
	return &tokenResponse{Token: &maskedToken, AutoGroups: autoGroups, GroupDisplay: buildTokenGroupDisplay(token)}
}

func buildMaskedTokenResponses(tokens []*model.Token) []*tokenResponse {
	maskedTokens := make([]*tokenResponse, 0, len(tokens))
	for _, token := range tokens {
		maskedTokens = append(maskedTokens, buildMaskedTokenResponse(token))
	}
	return maskedTokens
}

func getTokenRequestUserGroup(c *gin.Context) (string, error) {
	if userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup); userGroup != "" {
		return userGroup, nil
	}
	if userGroup := c.GetString("group"); userGroup != "" {
		return userGroup, nil
	}
	return model.GetUserGroup(c.GetInt("id"), false)
}

func setTokenAutoGroups(c *gin.Context, token *model.Token, groups []string) bool {
	if len(groups) == 0 {
		if err := token.SetAutoGroups(nil); err != nil {
			common.ApiError(c, err)
			return false
		}
		return true
	}

	maxCount := setting.GetMaxTokenAutoGroups()
	if len(groups) > maxCount {
		common.ApiErrorT(c, "A token can select at most {{max}} Auto groups", map[string]any{"max": maxCount})
		return false
	}

	userGroup, err := getTokenRequestUserGroup(c)
	if err != nil {
		common.ApiError(c, err)
		return false
	}
	seen := make(map[string]struct{}, len(groups))
	for _, group := range groups {
		if _, ok := seen[group]; ok {
			common.ApiErrorT(c, "Auto group {{group}} is duplicated", map[string]any{"group": group})
			return false
		}
		seen[group] = struct{}{}
		if !service.IsRequestSelectableGroup(c, userGroup, group) {
			common.ApiErrorT(c, "Auto group {{group}} is unavailable or unauthorized", map[string]any{"group": group})
			return false
		}
	}

	if err := token.SetAutoGroups(groups); err != nil {
		common.ApiError(c, err)
		return false
	}
	return true
}

func GetAllTokens(c *gin.Context) {
	SearchTokens(c)
}

func SearchTokens(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	userId := c.GetInt("id")
	keyword := c.Query("keyword")
	token := c.Query("token")

	pageInfo := common.GetPageQuery(c)
	filter := model.TokenListFilter{}
	if c.Request.Method == http.MethodPost {
		var input *struct {
			Keyword string  `json:"keyword"`
			Token   string  `json:"token"`
			Page    int     `json:"p"`
			Size    int     `json:"size"`
			Status  *int    `json:"status"`
			Group   *string `json:"group"`
		}
		if common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10), &input) != nil || input == nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		keyword, token = input.Keyword, input.Token
		pageInfo = &common.PageInfo{Page: input.Page, PageSize: input.Size}
		if pageInfo.Page < 1 {
			pageInfo.Page = 1
		}
		if pageInfo.PageSize <= 0 {
			pageInfo.PageSize = common.ItemsPerPage
		}
		if pageInfo.PageSize > 100 {
			pageInfo.PageSize = 100
		}
		if pageInfo.Page > int(^uint(0)>>1)/pageInfo.PageSize {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		if input.Status != nil {
			if *input.Status < common.TokenStatusEnabled || *input.Status > common.TokenStatusExhausted {
				common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
				return
			}
			filter.Status = *input.Status
		}
		filter.Group = input.Group
	} else {
		if raw := c.Query("status"); raw != "" {
			status, err := strconv.Atoi(raw)
			if err != nil || status < common.TokenStatusEnabled || status > common.TokenStatusExhausted {
				common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
				return
			}
			filter.Status = status
		}
		if values, ok := c.Request.URL.Query()["group"]; ok && len(values) == 1 {
			filter.Group = &values[0]
		}
	}
	if filter.Group != nil {
		userGroup, err := getTokenRequestUserGroup(c)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		filter.InheritedAutoGroups = service.GetRequestAutoGroups(c, userGroup)
	}

	tokens, total, err := model.SearchUserTokens(userId, keyword, token, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.TokenSecretMetadata(tokens); err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(buildMaskedTokenResponses(tokens))
	common.ApiSuccess(c, pageInfo)
}

func GetToken(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, err := strconv.Atoi(c.Param("id"))
	userId := c.GetInt("id")
	if err != nil {
		common.ApiError(c, err)
		return
	}
	token, err := personalTokenForManagement(c, id, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if c.Query("view") == "models" {
		previewTokenModels(c, token)
		return
	}
	if err := model.TokenSecretMetadata([]*model.Token{token}); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, buildMaskedTokenResponse(token))
}

func GetTokenAutoGroups(c *gin.Context) {
	userGroup, err := getTokenRequestUserGroup(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"groups":    service.FilterPubliclyVisibleGroups(c.GetInt("user_subsite_id"), service.GetRequestAutoGroups(c, userGroup)),
		"max_count": setting.GetMaxTokenAutoGroups(),
	})
}

func GetTokenKey(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "Sign in again to copy API keys"})
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	userId := c.GetInt("id")
	if err != nil {
		common.ApiError(c, err)
		return
	}
	token, err := personalTokenForManagement(c, id, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var request struct {
		Key string `json:"key"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 8192))
	if err != nil || len(bytes.TrimSpace(body)) > 0 && common.DecodeJsonBody(bytes.NewReader(body), &request) != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var raw string
	var envelope *model.TokenSecretEnvelope
	if strings.TrimSpace(c.GetHeader("X-Security-Proof")) != "" {
		authorization := requireTokenSecretProof(c, token, "claim", []byte(`{}`))
		if authorization == nil {
			return
		}
		raw, err = model.ClaimLegacyTokenCredential(userId, token.SubsiteID, id, token.CredentialVersion, authorization)
	} else {
		raw, envelope, err = model.ReadTokenCopy(c.Request.Context(), identity, id, token.CredentialVersion, request.Key)
	}
	if errors.Is(err, model.ErrTokenCopyUnavailable) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TOKEN_KEY_RESTORE_REQUIRED", "message": err.Error(), "data": gin.H{"envelope": envelope}})
		return
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	params := tokenAuditParams(c)
	params["id"], params["name"] = token.Id, token.Name
	common.SetContextKey(c, constant.ContextKeyTokenAuditSucceeded, true)
	common.ApiSuccess(c, gin.H{
		"key": raw,
	})
}

func GetTokenStatus(c *gin.Context) {
	tokenId := c.GetInt("token_id")
	userId := c.GetInt("id")
	token, err := model.GetTokenByIds(tokenId, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	expiredAt := token.ExpiredTime
	if expiredAt == -1 {
		expiredAt = 0
	}
	c.JSON(http.StatusOK, gin.H{
		"object":          "credit_summary",
		"total_granted":   token.RemainQuota,
		"total_used":      0, // not supported currently
		"total_available": token.RemainQuota,
		"expires_at":      expiredAt * 1000,
	})
}

func GetTokenUsage(c *gin.Context) {
	authHeader := c.GetHeader("Authorization")
	if authHeader == "" {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": "No Authorization header",
		})
		return
	}

	parts := strings.Split(authHeader, " ")
	if len(parts) != 2 || strings.ToLower(parts[0]) != "bearer" {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": "Invalid Bearer token",
		})
		return
	}
	tokenKey := parts[1]

	token, err := model.GetTokenByKey(strings.TrimPrefix(tokenKey, "sk-"), false)
	if err != nil {
		common.SysError(common.LogText("failed to get token by key: %s", err.Error()))
		common.ApiErrorI18n(c, i18n.MsgTokenGetInfoFailed)
		return
	}

	expiredAt := token.ExpiredTime
	if expiredAt == -1 {
		expiredAt = 0
	}

	data := gin.H{
		"object":               "token_usage",
		"name":                 token.Name,
		"total_granted":        token.RemainQuota + token.UsedQuota,
		"total_used":           token.UsedQuota,
		"total_available":      token.RemainQuota,
		"unlimited_quota":      token.UnlimitedQuota,
		"model_limits":         token.GetModelLimitsMap(),
		"model_limits_enabled": token.ModelLimitsEnabled,
		"expires_at":           expiredAt,
	}
	// 用户额度只在令牌允许时返回；IP 白名单已由 TokenAuthReadOnly 检查。
	if token.AllowUserQuotaQuery {
		userQuota, err := model.GetUserQuota(token.UserId, false)
		var userUsedQuota int
		if err == nil {
			userUsedQuota, err = model.GetUserUsedQuota(token.UserId)
		}
		if err != nil {
			common.SysError(common.LogText("failed to get user quota: %s", err.Error()))
			common.ApiErrorI18n(c, i18n.MsgTokenGetInfoFailed)
			return
		}
		data["user_quota"] = gin.H{
			"total_available": userQuota,
			"total_used":      userUsedQuota,
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    true,
		"message": "ok",
		"data":    data,
	})
}

func AddToken(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10))
	request := tokenRequest{}
	if err != nil || common.DecodeJsonBody(bytes.NewReader(body), &request) != nil || !model.ValidateTokenCreationRequestID(request.RequestID) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	customKey := strings.TrimPrefix(strings.TrimSpace(request.CustomKey), "sk-")
	if request.CustomKey != "" && !model.ValidateCustomTokenKey(customKey) {
		common.ApiErrorT(c, "Custom API key must contain 16 to 128 letters, numbers, hyphens or underscores and avoid repeated patterns")
		return
	}
	token := request.Token
	if request.Admission != nil {
		token.Admission = *request.Admission
	}
	if err := model.NormalizeTokenAdmissionPolicy(&token.Admission); err != nil {
		common.ApiError(c, err)
		return
	}
	if token.ExpiredTime < -1 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	token.Name = strings.TrimSpace(token.Name)
	if token.Name == "" {
		common.ApiErrorT(c, "Please enter a name")
		return
	}
	if len(token.Name) > 50 {
		common.ApiErrorT(c, "Token name is too long")
		return
	}
	params := tokenAuditParams(c)
	params["name"] = token.Name
	// 非无限额度时，检查额度值是否超出有效范围
	if !token.UnlimitedQuota {
		if token.RemainQuota < 0 {
			common.ApiErrorT(c, "Quota value cannot be negative")
			return
		}
		maxQuotaValue := maxTokenQuota()
		if token.RemainQuota > maxQuotaValue {
			common.ApiErrorT(c, "Quota value exceeds valid range, maximum is {{max}}", map[string]any{"max": logger.FormatQuota(maxQuotaValue)})
			return
		}
	}
	maxTokens := operation_setting.GetMaxUserTokens()
	if token.Group == "auto" {
		if !setTokenAutoGroups(c, &token, request.AutoGroups.Groups) {
			return
		}
	} else {
		token.CrossGroupRetry = false
		_ = token.SetAutoGroups(nil)
	}
	if !validateSubsiteTokenGroups(c, &token) {
		return
	}
	authorization, ok := requireConsoleTokenCreate(c, body)
	if !ok {
		return
	}
	key := customKey
	if key == "" {
		key, err = common.GenerateKey()
	}
	if err != nil {
		common.ApiErrorT(c, "Failed to generate token")
		common.SysLog(common.LogText("failed to generate token key: %s", err.Error()))
		return
	}
	cleanToken := model.Token{
		UserId:             c.GetInt("id"),
		SubsiteID:          service.SubsiteTenantID(c.Request.Context()),
		Name:               token.Name,
		Key:                key,
		CreatedTime:        common.GetTimestamp(),
		AccessedTime:       common.GetTimestamp(),
		ExpiredTime:        token.ExpiredTime,
		RemainQuota:        token.RemainQuota,
		UnlimitedQuota:     token.UnlimitedQuota,
		ModelLimitsEnabled: token.ModelLimitsEnabled,
		ModelLimits:        token.ModelLimits,
		AllowIps:           token.AllowIps,
		Group:              token.Group,
		CrossGroupRetry:    token.CrossGroupRetry,
		AutoGroups:         token.AutoGroups,
		Admission:          token.Admission,
	}
	cleanToken.AllowUserQuotaQuery = request.AllowUserQuotaQuery == nil || *request.AllowUserQuotaQuery
	var created *model.Token
	var replayed bool
	err = model.WithTokenCreateVerification(c.Request.Context(), authorization, func(tx *gorm.DB) error {
		var issueErr error
		created, replayed, issueErr = model.IssueTokenWithReceipt(tx, &cleanToken, request.RequestID, model.TokenCredentialDigest(string(body)), key, maxTokens)
		return issueErr
	})
	if err != nil {
		if errors.Is(err, model.ErrTokenCreationConflict) || errors.Is(err, model.ErrTokenCredentialChanged) {
			common.ApiErrorStatus(c, http.StatusConflict, err, gin.H{"code": "TOKEN_CREATION_CONFLICT"})
		} else if errors.Is(err, model.ErrTokenCreateVerificationRequired) || errors.Is(err, model.ErrTokenCreateVerificationConflict) || errors.Is(err, model.ErrUserSessionInactive) {
			tokenCreateVerificationError(c, err)
		} else {
			common.ApiError(c, err)
		}
		return
	}
	params["id"] = created.Id
	common.SetContextKey(c, constant.ContextKeyTokenAuditSucceeded, true)
	response := buildMaskedTokenResponse(created)
	if !replayed {
		response.Token.Key = key
	}
	c.JSON(http.StatusOK, gin.H{
		"success":             true,
		"message":             "",
		"data":                response,
		"created_from_replay": replayed,
	})
}

func DeleteToken(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	userId := c.GetInt("id")
	token, err := personalTokenForManagement(c, id, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	params := tokenAuditParams(c)
	params["id"], params["name"] = token.Id, token.Name
	err = token.Delete()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.SetContextKey(c, constant.ContextKeyTokenAuditSucceeded, true)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
}

func UpdateToken(c *gin.Context) {
	userId := c.GetInt("id")
	statusOnly := c.Query("status_only")
	request := tokenRequest{}
	err := c.ShouldBindJSON(&request)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	token := request.Token
	if request.Admission != nil {
		token.Admission = *request.Admission
	}
	if err := model.NormalizeTokenAdmissionPolicy(&token.Admission); err != nil {
		common.ApiError(c, err)
		return
	}
	params := tokenAuditParams(c)
	if statusOnly == "" {
		token.Name = strings.TrimSpace(token.Name)
		if token.Name == "" {
			common.ApiErrorT(c, "Please enter a name")
			return
		}
	}
	if token.Id > 0 {
		params["id"] = token.Id
	}
	if len(token.Name) > 50 {
		common.ApiErrorT(c, "Token name is too long")
		return
	}
	if !token.UnlimitedQuota {
		if token.RemainQuota < 0 {
			common.ApiErrorT(c, "Quota value cannot be negative")
			return
		}
		maxQuotaValue := maxTokenQuota()
		if token.RemainQuota > maxQuotaValue {
			common.ApiErrorT(c, "Quota value exceeds valid range, maximum is {{max}}", map[string]any{"max": logger.FormatQuota(maxQuotaValue)})
			return
		}
	}
	cleanToken, err := personalTokenForManagement(c, token.Id, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	params["name"] = cleanToken.Name
	previous := *cleanToken
	if token.Status == common.TokenStatusEnabled {
		if cleanToken.Status == common.TokenStatusExpired && cleanToken.ExpiredTime <= common.GetTimestamp() && cleanToken.ExpiredTime != -1 {
			common.ApiErrorT(c, "Token has expired and cannot be enabled. Please modify the expiration time or set it to never expire")
			return
		}
		if cleanToken.Status == common.TokenStatusExhausted && cleanToken.RemainQuota <= 0 && !cleanToken.UnlimitedQuota {
			common.ApiErrorT(c, "Token quota is exhausted and cannot be enabled. Please modify the remaining quota or set it to unlimited")
			return
		}
	}
	if statusOnly != "" {
		cleanToken.Status = token.Status
	} else {
		// If you add more fields, please also update token.Update()
		cleanToken.Name = token.Name
		cleanToken.ExpiredTime = token.ExpiredTime
		cleanToken.RemainQuota = token.RemainQuota
		cleanToken.UnlimitedQuota = token.UnlimitedQuota
		cleanToken.ModelLimitsEnabled = token.ModelLimitsEnabled
		cleanToken.ModelLimits = token.ModelLimits
		cleanToken.AllowIps = token.AllowIps
		if request.Admission != nil {
			cleanToken.Admission = token.Admission
		}
		if request.AllowUserQuotaQuery != nil {
			cleanToken.AllowUserQuotaQuery = *request.AllowUserQuotaQuery
		}
		cleanToken.Group = token.Group
		cleanToken.CrossGroupRetry = token.CrossGroupRetry
		if token.Group != "auto" {
			cleanToken.CrossGroupRetry = false
			_ = cleanToken.SetAutoGroups(nil)
		} else if request.AutoGroups.Set {
			if !setTokenAutoGroups(c, cleanToken, request.AutoGroups.Groups) {
				return
			}
		}
	}
	if cleanToken.SubsiteID != service.SubsiteTenantID(c.Request.Context()) || !validateSubsiteTokenGroups(c, cleanToken) {
		if !c.Writer.Written() {
			writeAuthSessionError(c, service.ErrAuthTokenInvalid)
		}
		return
	}
	err = cleanToken.Update()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	params["name"] = cleanToken.Name
	if statusOnly != "" {
		params["from"], params["to"] = previous.Status, cleanToken.Status
	} else {
		changedFields := []string{}
		for _, field := range []struct {
			name    string
			changed bool
		}{
			{"name", previous.Name != cleanToken.Name},
			{"expired_time", previous.ExpiredTime != cleanToken.ExpiredTime},
			{"remain_quota", previous.RemainQuota != cleanToken.RemainQuota},
			{"unlimited_quota", previous.UnlimitedQuota != cleanToken.UnlimitedQuota},
			{"model_limits_enabled", previous.ModelLimitsEnabled != cleanToken.ModelLimitsEnabled},
			{"model_limits", previous.ModelLimits != cleanToken.ModelLimits},
			{"allow_ips", (previous.AllowIps == nil) != (cleanToken.AllowIps == nil) ||
				(previous.AllowIps != nil && cleanToken.AllowIps != nil && *previous.AllowIps != *cleanToken.AllowIps)},
			{"admission", previous.Admission != cleanToken.Admission},
			{"allow_user_quota_query", previous.AllowUserQuotaQuery != cleanToken.AllowUserQuotaQuery},
			{"group", previous.Group != cleanToken.Group},
			{"cross_group_retry", previous.CrossGroupRetry != cleanToken.CrossGroupRetry},
			{"auto_groups", previous.AutoGroups != cleanToken.AutoGroups},
		} {
			if field.changed {
				changedFields = append(changedFields, field.name)
			}
		}
		params["changed_fields"] = changedFields
	}
	common.SetContextKey(c, constant.ContextKeyTokenAuditSucceeded, true)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    buildMaskedTokenResponse(cleanToken),
	})
}

type TokenBatch struct {
	Ids []int `json:"ids"`
}

func DeleteTokenBatch(c *gin.Context) {
	tokenBatch := TokenBatch{}
	if err := c.ShouldBindJSON(&tokenBatch); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	params := tokenBatchAuditParams(c, tokenBatch.Ids)
	if len(tokenBatch.Ids) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	userId := c.GetInt("id")
	if !validatePersonalTokenBatch(c, tokenBatch.Ids, userId) {
		return
	}
	count, err := model.BatchDeleteTokens(tokenBatch.Ids, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	params["count"] = count
	common.SetContextKey(c, constant.ContextKeyTokenAuditSucceeded, true)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    count,
	})
}

func GetTokenKeysBatch(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var batch TokenBatch
	if c.ShouldBindJSON(&batch) != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	tokenBatchAuditParams(c, batch.Ids)
	if len(batch.Ids) == 0 || len(batch.Ids) > 100 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TOKEN_SEALED_SECRET_REQUIRED", "message": "Open each sealed API key locally, or rotate the selected API keys"})
}

func personalTokenForManagement(c *gin.Context, tokenID, userID int) (*model.Token, error) {
	token, err := model.GetTokenByIds(tokenID, userID)
	if err != nil {
		return nil, err
	}
	if token.SubsiteID != service.SubsiteTenantID(c.Request.Context()) {
		return nil, service.ErrVerificationForbidden
	}
	if token.TeamID != 0 {
		return nil, model.ErrTeamForbidden
	}
	// Include revoked bindings: a team credential must never silently become personal.
	binding, err := model.GetTeamTokenBinding(tokenID)
	if err != nil {
		return nil, err
	}
	if binding != nil {
		return nil, model.ErrTeamForbidden
	}
	return token, nil
}

func validatePersonalTokenBatch(c *gin.Context, ids []int, userID int) bool {
	if len(ids) == 0 || len(ids) > 100 {
		common.ApiErrorT(c, "Invalid parameters")
		return false
	}
	var owned []model.Token
	if err := model.DB.Where("user_id = ? AND id IN ?", userID, ids).Find(&owned).Error; err != nil {
		common.ApiError(c, err)
		return false
	}
	for _, token := range owned {
		if _, err := personalTokenForManagement(c, token.Id, userID); err != nil {
			common.ApiError(c, err)
			return false
		}
	}
	return true
}
