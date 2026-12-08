package controller

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func groupNotificationUser(c *gin.Context) (*model.User, bool) {
	user, err := model.GetUserById(c.GetInt("id"), true)
	if err != nil {
		common.ApiError(c, err)
		return nil, false
	}
	if user.Status != common.UserStatusEnabled || user.SubsiteID != service.SubsiteTenantID(c.Request.Context()) {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Forbidden"))
		return nil, false
	}
	return user, true
}
func GetGroupNotifications(c *gin.Context) {
	user, ok := groupNotificationUser(c)
	if !ok {
		return
	}
	preference, err := model.GetGroupNotificationPreference(model.DB.WithContext(c.Request.Context()), user.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var stored []model.GroupNotificationSubscription
	if err := model.DB.WithContext(c.Request.Context()).Where("user_id = ? AND active = ?", user.Id, true).Order("id").Find(&stored).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	subscriptions := make([]map[string]string, 0, len(stored))
	for _, subscription := range stored {
		if service.CanUserWatchGroup(c.Request.Context(), *user, subscription.Group) {
			subscriptions = append(subscriptions, map[string]string{"group": subscription.Group})
		}
	}
	var counts []struct {
		State string
		Count int64
	}
	if err := model.DB.WithContext(c.Request.Context()).Model(&model.GroupNotificationDelivery{}).Select("state, COUNT(*) as count").
		Where("user_id = ? AND created_at >= ?", user.Id, common.GetTimestamp()-30*86400).Group("state").Scan(&counts).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	summary := map[string]int64{}
	for _, count := range counts {
		summary[count.State] = count.Count
	}
	setting := user.GetSetting()
	common.ApiSuccess(c, gin.H{"subscriptions": subscriptions, "preferences": preference, "delivery_summary": summary,
		"channels": gin.H{"email": strings.TrimSpace(user.Email) != "", "bark": setting.BarkUrl != ""}})
}
func UpdateGroupNotificationPreferences(c *gin.Context) {
	user, ok := groupNotificationUser(c)
	if !ok {
		return
	}
	var request struct {
		Enabled      *bool `json:"enabled"`
		PriceChanges *bool `json:"price_changes"`
		Availability *bool `json:"availability"`
		Email        *bool `json:"email"`
		Bark         *bool `json:"bark"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	setting := user.GetSetting()
	if (request.Email != nil && *request.Email && strings.TrimSpace(user.Email) == "") ||
		(request.Bark != nil && *request.Bark && setting.BarkUrl == "") {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Configure the notification destination in your profile first"))
		return
	}
	changes := map[string]any{}
	for key, value := range map[string]*bool{"enabled": request.Enabled, "price_changes": request.PriceChanges, "availability": request.Availability, "email": request.Email, "bark": request.Bark} {
		if value != nil {
			changes[key] = *value
		}
	}
	preference, err := model.SaveGroupNotificationPreference(c.Request.Context(), user.Id, changes, common.GetTimestamp())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, preference)
}
func SubscribeGroupNotification(c *gin.Context) {
	user, ok := groupNotificationUser(c)
	if !ok {
		return
	}
	var request struct {
		Group string `json:"group"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	if len(request.Group) > 128 || !service.CanUserWatchGroup(c.Request.Context(), *user, request.Group) {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Group is unavailable or unauthorized"))
		return
	}
	if err := service.StartGroupNotificationSubscription(c.Request.Context(), *user, request.Group, common.GetTimestamp()); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"group": request.Group, "subscribed": true})
}
func UnsubscribeGroupNotification(c *gin.Context) {
	user, ok := groupNotificationUser(c)
	if !ok {
		return
	}
	group := c.Query("group")
	if strings.TrimSpace(group) == "" || len(group) > 128 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	// Cancelling one's subscription remains possible after group permission is revoked.
	if err := model.SetGroupNotificationSubscription(c.Request.Context(), user.Id, group, false, common.GetTimestamp()); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"group": group, "subscribed": false})
}
