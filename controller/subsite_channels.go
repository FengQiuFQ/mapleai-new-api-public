package controller

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// This owner surface accepts connection fields only. Platform plugins, custom
// routes, arbitrary transport settings, proxy binding and tenant IDs are absent.
type subsiteChannelRequest struct {
	Name         *string `json:"name"`
	PublicName   *string `json:"public_name"`
	Type         *int    `json:"type"`
	Key          *string `json:"key"`
	BaseURL      *string `json:"base_url"`
	Models       *string `json:"models"`
	ModelMapping *string `json:"model_mapping"`
	TestModel    *string `json:"test_model"`
	Status       *int    `json:"status"`
	Weight       *uint   `json:"weight"`
	Priority     *int64  `json:"priority"`
	FundingMode  *string `json:"funding_mode"`
}

type subsiteChannelView struct {
	ID            int     `json:"id"`
	SubsiteID     int     `json:"subsite_id"`
	Name          string  `json:"name"`
	Type          int     `json:"type"`
	BaseURL       string  `json:"base_url"`
	Models        string  `json:"models"`
	Group         string  `json:"group"`
	ModelMapping  *string `json:"model_mapping"`
	TestModel     *string `json:"test_model"`
	Status        int     `json:"status"`
	Weight        int     `json:"weight"`
	Priority      int64   `json:"priority"`
	FundingMode   string  `json:"funding_mode"`
	KeyConfigured bool    `json:"key_configured"`
}

func subsiteChannelResponse(row *model.Channel) subsiteChannelView {
	return subsiteChannelView{ID: row.Id, SubsiteID: row.SubsiteID, Name: row.Name, Type: row.Type, BaseURL: row.GetBaseURL(),
		Models: row.Models, Group: row.Group, ModelMapping: row.ModelMapping, TestModel: row.TestModel, Status: row.Status,
		Weight: row.GetWeight(), Priority: row.GetPriority(), FundingMode: row.GetFundingMode(), KeyConfigured: strings.TrimSpace(row.Key) != ""}
}

func subsiteChannelError(c *gin.Context, err error) {
	status, message := http.StatusInternalServerError, "Self-operated channel operation failed"
	switch {
	case errors.Is(err, model.ErrSubsiteForbidden), errors.Is(err, model.ErrSubsiteInactive):
		status, message = http.StatusForbidden, "Subsite access denied"
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, message = http.StatusNotFound, "Channel does not exist"
	case errors.Is(err, model.ErrSubsiteInvalid):
		status, message = http.StatusBadRequest, "Invalid self-operated channel settings"
	}
	c.JSON(status, gin.H{"success": false, "message": message})
}

func selfOperatedChannelOwner(c *gin.Context) (*model.Subsite, int, bool) {
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok || c.GetBool("use_access_token") || identity.SubsiteID != 0 || service.SubsiteTenantID(c.Request.Context()) != 0 {
		subsiteChannelError(c, model.ErrSubsiteForbidden)
		return nil, 0, false
	}
	site, err := model.GetSubsiteByOwner(identity.UserID)
	if err != nil || site.Status != model.SubsiteActive {
		subsiteChannelError(c, model.ErrSubsiteForbidden)
		return nil, 0, false
	}
	return site, identity.UserID, true
}

func validateSubsiteChannel(row *model.Channel, requireModels bool) error {
	if !slices.Contains([]int{constant.ChannelTypeOpenAI, constant.ChannelTypeAnthropic, constant.ChannelTypeGemini,
		constant.ChannelTypeNewAPI, constant.ChannelTypeDeepSeek, constant.ChannelTypeMoonshot, constant.ChannelTypeAli,
		constant.ChannelTypeOpenRouter, constant.ChannelTypeZhipu_v4, constant.ChannelTypeVolcEngine,
		constant.ChannelTypeXai, constant.ChannelTypeMiniMax}, row.Type) ||
		strings.TrimSpace(row.Name) == "" || len([]rune(row.Name)) > 80 ||
		(row.Status != common.ChannelStatusEnabled && row.Status != common.ChannelStatusManuallyDisabled && row.Status != common.ChannelStatusAutoDisabled) {
		return model.ErrSubsiteInvalid
	}
	if row.GetFundingMode() != model.SubsiteFundingModeBalanceOnly && row.GetFundingMode() != model.SubsiteFundingModeBonusOnly {
		return model.ErrSubsiteInvalid
	}
	base := strings.TrimSpace(row.GetBaseURL())
	if base == "" {
		base = constant.GetChannelBaseURL(row.Type)
	}
	address, err := url.Parse(base)
	if err != nil || address.Scheme != "https" || address.User != nil || address.Fragment != "" {
		return model.ErrSubsiteInvalid
	}
	policy := common.SSRFProtection{DomainFilterMode: false, IpFilterMode: false, ApplyIPFilterForDomain: true, AllowedPorts: []int{443}}
	if err := policy.ValidateURL(base); err != nil {
		return model.ErrSubsiteInvalid
	}
	row.BaseURL = &base
	if row.Key == "" || strings.ContainsAny(row.Key, "\r\n") || (requireModels && strings.TrimSpace(row.Models) == "") {
		return model.ErrSubsiteInvalid
	}
	for _, name := range row.GetModels() {
		if len(name) > 255 {
			return model.ErrSubsiteInvalid
		}
	}
	// No owner-supplied channel setting or plugin may inherit platform-level
	// transport privileges from a main-site administrator configuration.
	if row.Setting != nil || row.OtherSettings != "" || row.HeaderOverride != nil || row.ParamOverride != nil || row.ChannelInfo.IsMultiKey {
		return model.ErrSubsiteInvalid
	}
	if err := validateChannel(row, false); err != nil {
		return model.ErrSubsiteInvalid
	}
	return nil
}

func applySubsiteChannelInput(row *model.Channel, input subsiteChannelRequest, requireModels bool) error {
	previousBase, previousType := row.GetBaseURL(), row.Type
	if input.Name != nil {
		row.Name = strings.TrimSpace(*input.Name)
	}
	if input.Type != nil {
		row.Type = *input.Type
	}
	if input.Key != nil {
		row.Key = strings.TrimSpace(*input.Key)
	}
	if input.BaseURL != nil {
		row.BaseURL = input.BaseURL
	}
	if input.Models != nil {
		row.Models = strings.Join(normalizeModelNames(strings.Split(*input.Models, ",")), ",")
	}
	if input.ModelMapping != nil {
		var mapping map[string]string
		if strings.TrimSpace(*input.ModelMapping) != "" {
			if err := common.UnmarshalJsonStr(*input.ModelMapping, &mapping); err != nil {
				return model.ErrSubsiteInvalid
			}
		}
		row.ModelMapping = input.ModelMapping
	}
	if input.TestModel != nil {
		row.TestModel = input.TestModel
	}
	if input.Status != nil {
		if *input.Status != common.ChannelStatusEnabled && *input.Status != common.ChannelStatusManuallyDisabled {
			return model.ErrSubsiteInvalid
		}
		row.Status = *input.Status
	}
	if input.Weight != nil {
		row.Weight = input.Weight
	}
	if input.Priority != nil {
		row.Priority = input.Priority
	}
	if input.FundingMode != nil {
		mode := strings.TrimSpace(*input.FundingMode)
		if mode != model.SubsiteFundingModeBalanceOnly && mode != model.SubsiteFundingModeBonusOnly {
			return model.ErrSubsiteInvalid
		}
		row.SubsiteFundingMode = mode
	}
	if input.PublicName != nil && (strings.TrimSpace(*input.PublicName) == "" || len([]rune(*input.PublicName)) > 80) {
		return model.ErrSubsiteInvalid
	}
	if row.Id > 0 && (input.Key == nil || strings.TrimSpace(*input.Key) == "") {
		previousDestination, previousErr := modelPreviewDestination(previousBase, previousType, "")
		nextDestination, nextErr := modelPreviewDestination(row.GetBaseURL(), row.Type, "")
		if previousErr != nil || nextErr != nil || previousDestination != nextDestination || previousType != row.Type {
			return model.ErrSubsiteInvalid
		}
	}
	return validateSubsiteChannel(row, requireModels)
}

func GetSelfOperatedChannels(c *gin.Context) {
	site, actor, ok := selfOperatedChannelOwner(c)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("p", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	size = min(max(size, 1), 100)
	rows, total, err := model.ListSubsiteChannels(c.Request.Context(), site.ID, actor, (max(page, 1)-1)*size, size)
	if err != nil {
		subsiteChannelError(c, err)
		return
	}
	items := make([]subsiteChannelView, 0, len(rows))
	for i := range rows {
		items = append(items, subsiteChannelResponse(&rows[i]))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": items, "total": total}})
}

func GetSelfOperatedChannel(c *gin.Context) {
	site, actor, ok := selfOperatedChannelOwner(c)
	if !ok {
		return
	}
	id, _ := strconv.Atoi(c.Param("id"))
	row, err := model.GetSubsiteChannel(c.Request.Context(), site.ID, actor, id)
	if err != nil {
		subsiteChannelError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": subsiteChannelResponse(row)})
}

func CreateSelfOperatedChannel(c *gin.Context) {
	site, actor, ok := selfOperatedChannelOwner(c)
	if !ok {
		return
	}
	var input subsiteChannelRequest
	if !subsiteBind(c, &input) {
		return
	}
	if input.PublicName == nil {
		subsiteChannelError(c, model.ErrSubsiteInvalid)
		return
	}
	row := model.Channel{Status: common.ChannelStatusManuallyDisabled, CreatedTime: common.GetTimestamp()}
	if err := applySubsiteChannelInput(&row, input, true); err != nil {
		subsiteChannelError(c, err)
		return
	}
	if !requireSubsiteProof(c, site.ID, "channel_create", 0, 0, input) {
		return
	}
	saved, err := model.CreateSubsiteChannel(c.Request.Context(), site.ID, actor, row, strings.TrimSpace(*input.PublicName))
	if err != nil {
		subsiteChannelError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": subsiteChannelResponse(saved)})
}

func UpdateSelfOperatedChannel(c *gin.Context) {
	site, actor, ok := selfOperatedChannelOwner(c)
	if !ok {
		return
	}
	var input subsiteChannelRequest
	if !subsiteBind(c, &input) {
		return
	}
	id, _ := strconv.Atoi(c.Param("id"))
	if _, err := model.GetSubsiteChannel(c.Request.Context(), site.ID, actor, id); err != nil {
		subsiteChannelError(c, err)
		return
	}
	if !requireSubsiteProof(c, site.ID, "channel_update", id, 0, input) {
		return
	}
	saved, err := model.UpdateSubsiteChannel(c.Request.Context(), site.ID, actor, id, input.PublicName, func(row *model.Channel) error {
		return applySubsiteChannelInput(row, input, true)
	})
	if err != nil {
		subsiteChannelError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": subsiteChannelResponse(saved)})
}

func DeleteSelfOperatedChannel(c *gin.Context) {
	site, actor, ok := selfOperatedChannelOwner(c)
	if !ok {
		return
	}
	id, _ := strconv.Atoi(c.Param("id"))
	if _, err := model.GetSubsiteChannel(c.Request.Context(), site.ID, actor, id); err != nil {
		subsiteChannelError(c, err)
		return
	}
	if !requireSubsiteProof(c, site.ID, "channel_delete", id, 0, struct{}{}) {
		return
	}
	if err := model.DeleteSubsiteChannel(c.Request.Context(), site.ID, actor, id); err != nil {
		subsiteChannelError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func FetchSelfOperatedChannelModels(c *gin.Context) {
	site, actor, ok := selfOperatedChannelOwner(c)
	if !ok {
		return
	}
	id, _ := strconv.Atoi(c.Param("id"))
	row, err := model.GetSubsiteChannel(c.Request.Context(), site.ID, actor, id)
	if err != nil {
		subsiteChannelError(c, err)
		return
	}
	if err := validateSubsiteChannel(row, true); err != nil {
		subsiteChannelError(c, err)
		return
	}
	// Discovery only returns candidates. Saving the selected list is a separate
	// owner mutation, rather than an implicit broadening of this route's models.
	models, err := fetchChannelUpstreamModelIDsContext(c.Request.Context(), row)
	if err != nil {
		subsiteChannelError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": models})
}

func PreviewSelfOperatedChannelModels(c *gin.Context) {
	site, actor, ok := selfOperatedChannelOwner(c)
	if !ok {
		return
	}
	var input subsiteChannelRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		subsiteChannelError(c, model.ErrSubsiteInvalid)
		return
	}
	row := &model.Channel{SubsiteID: site.ID, Name: "Model preview", Status: common.ChannelStatusManuallyDisabled}
	if rawID := c.Param("id"); rawID != "" {
		id, parseErr := strconv.Atoi(rawID)
		if parseErr != nil || id <= 0 {
			subsiteChannelError(c, model.ErrSubsiteInvalid)
			return
		}
		var err error
		row, err = model.GetSubsiteChannel(c.Request.Context(), site.ID, actor, id)
		if err != nil {
			subsiteChannelError(c, err)
			return
		}
	}
	if err := applySubsiteChannelInput(row, input, false); err != nil {
		subsiteChannelError(c, err)
		return
	}
	models, err := fetchChannelUpstreamModelIDsContext(c.Request.Context(), row)
	if err != nil {
		subsiteChannelError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": models})
}

func TestSelfOperatedChannel(c *gin.Context) {
	site, actor, ok := selfOperatedChannelOwner(c)
	if !ok {
		return
	}
	id, _ := strconv.Atoi(c.Param("id"))
	row, err := model.GetSubsiteChannel(c.Request.Context(), site.ID, actor, id)
	if err != nil {
		subsiteChannelError(c, err)
		return
	}
	if err := validateSubsiteChannel(row, true); err != nil {
		subsiteChannelError(c, err)
		return
	}
	start := time.Now()
	result := testChannel(c.Request.Context(), row, actor, c.Query("model"), c.Query("endpoint_type"), false)
	if result.localErr != nil || result.newAPIError != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "Channel test failed"})
		return
	}
	elapsed := time.Since(start)
	if err := model.DB.WithContext(c.Request.Context()).Model(&model.Channel{}).Where("id = ? AND subsite_id = ?", id, site.ID).
		Updates(map[string]any{"response_time": elapsed.Milliseconds(), "test_time": common.GetTimestamp()}).Error; err != nil {
		subsiteChannelError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "time": elapsed.Seconds()})
}
