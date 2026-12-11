package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

var cyberErrorMessagePattern = regexp.MustCompile(`(?i)^(?:this |your |the )?request (?:has been |was |is )?(?:blocked|rejected|flagged) (?:by |under |for |due to |because of )?(?:our |the |a )?cyber[ _-](?:safety|policy)\b`)

func cyberCategory(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "cyber", "cyber_policy", "cyber_policy_violation", "cyber_safety", "cyber_safety_violation", "cyber_safety_error":
		return true
	}
	return false
}

// CyberPolicyCategory accepts protocol metadata, never assistant prose or prompts.
func CyberPolicyCategory(payload []byte) string {
	if !gjson.ValidBytes(payload) {
		return ""
	}
	root := gjson.ParseBytes(payload)
	for _, path := range []string{"error", "response.error"} {
		object := root.Get(path)
		if object.IsObject() && (cyberCategory(object.Get("code").String()) || cyberCategory(object.Get("type").String()) || cyberErrorMessagePattern.MatchString(object.Get("message").String())) {
			return "cyber_policy"
		}
	}
	if root.Get("type").String() == "error" && (cyberCategory(root.Get("code").String()) || cyberErrorMessagePattern.MatchString(root.Get("message").String())) {
		return "cyber_policy"
	}
	if (root.Get("type").String() == "response.incomplete" || root.Get("response.status").String() == "incomplete") && cyberCategory(root.Get("response.incomplete_details.reason").String()) {
		return "cyber_policy"
	}
	if root.Get("status").String() == "incomplete" && cyberCategory(root.Get("incomplete_details.reason").String()) {
		return "cyber_policy"
	}
	for _, prefix := range []string{"", "delta.", "message."} {
		if root.Get(prefix+"stop_reason").String() == "refusal" && cyberCategory(root.Get(prefix+"stop_details.category").String()) {
			return "cyber_policy"
		}
	}
	return ""
}

func containsCyberMarker(payload []byte) bool {
	for i := 0; i+5 <= len(payload); i++ {
		if payload[i]|0x20 == 'c' && payload[i+1]|0x20 == 'y' && payload[i+2]|0x20 == 'b' && payload[i+3]|0x20 == 'e' && payload[i+4]|0x20 == 'r' {
			return true
		}
	}
	return false
}

// ObserveCyberPolicyPayload runs on existing decoded frames; no extra buffering,
// provider requests or successful-request database writes are introduced.
func ObserveCyberPolicyPayload(c *gin.Context, payload []byte) {
	if c == nil || len(payload) > 1<<20 {
		return
	}
	escaped := bytes.Contains(payload, []byte(`\u`))
	if (escaped || bytes.Contains(payload, []byte(`"response.created"`))) && gjson.GetBytes(payload, "type").String() == "response.created" {
		if id := gjson.GetBytes(payload, "response.id").String(); id != "" && len(id) <= 128 {
			c.Set("cyber_response_id", id)
		}
		cyberPolicyRealtimeTurn(c, payload, true)
	}
	if (!escaped && !containsCyberMarker(payload)) || CyberPolicyCategory(payload) == "" {
		return
	}
	recordCyberPolicy(c, cyberPolicyRealtimeTurn(c, payload, false))
}

func ObserveCyberPolicyRelayError(c *gin.Context, apiErr *types.NewAPIError) {
	if apiErr == nil || RelayErrorSource(apiErr) != "upstream" {
		return
	}
	for _, category := range strings.Fields(mapleUpstreamTokens(apiErr)) {
		if cyberCategory(category) {
			recordCyberPolicy(c, "")
			return
		}
	}
	if cyberErrorMessagePattern.MatchString(apiErr.Error()) {
		recordCyberPolicy(c, "")
	}
}

func cyberPolicyRouteGroup(c *gin.Context) string {
	group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	if group == "" {
		group = common.GetContextKeyString(c, constant.ContextKeyTokenGroup)
	}
	if group == "auto" {
		group = common.GetContextKeyString(c, constant.ContextKeyAutoGroup)
	}
	return group
}

func recordCyberPolicy(c *gin.Context, turn string) {
	if c == nil || c.Request == nil || c.GetInt("id") <= 0 || common.GetContextKeyInt(c, constant.ContextKeyChannelId) <= 0 {
		return
	}
	group := cyberPolicyRouteGroup(c)
	display := system_setting.GetGroupDisplay(group)
	if display.CyberPolicy == nil || !display.CyberPolicy.Enabled {
		return
	}
	requestID := c.GetString(common.RequestIdKey)
	if requestID == "" {
		return
	}
	if strings.EqualFold(c.Request.Header.Get("Upgrade"), "websocket") {
		if _, tracked := c.Get("cyber_realtime"); tracked && turn == "" {
			return
		}
		if turn == "" {
			turn = cyberPolicyRealtimeTurn(c, nil, false)
		}
	} else {
		turn = ""
	}
	eventKey := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%s:%s:%s", c.GetInt("user_subsite_id"), c.GetInt("id"), group, requestID, turn))))
	if c.GetString("cyber_counted_event_key") == eventKey {
		return
	}
	// Keep a live request's decision independent of a disconnected client.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 3*time.Second)
	defer cancel()
	event, err := model.RecordCyberPolicyEvent(ctx, model.CyberPolicyEvent{
		EventKey: eventKey, SubsiteID: c.GetInt("user_subsite_id"), UserID: c.GetInt("id"), RouteGroup: group,
		ChannelID: common.GetContextKeyInt(c, constant.ContextKeyChannelId), Model: mapleTruncate(MapleScrubMessage(c.GetString("original_model")), 128),
		Category: "cyber_policy", RequestAuthVersion: c.GetInt64("cyber_admission_auth_version"),
	}, *display.CyberPolicy)
	if err != nil {
		common.SysError(fmt.Sprintf("Cyber policy decision failed: %v", err))
		return
	}
	c.Set("cyber_counted_event_key", eventKey)
	if event != nil {
		model.RecordAuditLogContext(ctx, c, model.AuditLog{UserId: event.UserID, ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation, Action: "risk.cyber_policy", Success: true,
			Content: "Cyber policy block recorded", Other: model.AuditOther{Op: &model.AuditOperation{Action: "risk.cyber_policy", Params: model.AuditFields{"count": event.TriggerCount, "account_disabled": event.Banned}}}})
	}
}

func RenderCyberPolicyEmail(user model.User, event model.CyberPolicyEvent) (string, string, error) {
	lang := user.GetSetting().Language
	titleKey, introKey, endingKey := i18n.MsgEmailCyberNoticeSubject, i18n.MsgEmailCyberNoticeIntro, i18n.MsgEmailCyberNoticeEnding
	if event.Banned {
		titleKey, introKey, endingKey = i18n.MsgEmailCyberBannedSubject, i18n.MsgEmailCyberBannedIntro, i18n.MsgEmailCyberBannedEnding
	}
	title := i18n.Translate(lang, titleKey)
	content, err := RenderAccountEmail(lang, common.EmailTemplate{Title: title,
		Intro: i18n.Translate(lang, introKey),
		Details: []common.EmailDetail{
			{Label: i18n.Translate(lang, i18n.MsgEmailCyberTime), Value: time.Unix(event.CreatedAt, 0).UTC().Format("2006-01-02 15:04:05 UTC")},
			{Label: i18n.Translate(lang, i18n.MsgEmailCyberModel), Value: MapleScrubMessage(event.Model)},
			{Label: i18n.Translate(lang, i18n.MsgEmailCyberGroup), Value: system_setting.GetGroupDisplay(event.RouteGroup).Label},
			{Label: i18n.Translate(lang, i18n.MsgEmailCyberCount), Value: fmt.Sprintf("%d / %d", event.TriggerCount, event.BanThreshold)},
			{Label: i18n.Translate(lang, i18n.MsgEmailCyberWindow), Value: i18n.Translate(lang, i18n.MsgEmailCyberWindowValue, map[string]any{"Minutes": event.WindowMinutes})},
		}, Paragraphs: []string{i18n.Translate(lang, endingKey)}, Footer: i18n.Translate(lang, i18n.MsgEmailCyberFooter),
	}, user.SubsiteID)
	return title, content, err
}

type cyberNotificationHandler struct{}

func (cyberNotificationHandler) Type() string            { return "cyber_policy_notifications" }
func (cyberNotificationHandler) Enabled() bool           { return true }
func (cyberNotificationHandler) Interval() time.Duration { return time.Minute }
func (cyberNotificationHandler) NewPayload() any         { return nil }
func (cyberNotificationHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	err := RunCyberPolicyNotifications(ctx, runnerID)
	state, message := model.SystemTaskStatusSucceeded, ""
	if err != nil {
		state, message = model.SystemTaskStatusFailed, "Cyber notification processing failed"
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, state, nil, message); err != nil {
		common.SysError(fmt.Sprintf("Cyber notification task completion failed: %v", err))
	}
}

func RunCyberPolicyNotifications(ctx context.Context, owner string) error {
	now := time.Now().Unix()
	if err := model.DB.WithContext(ctx).Model(&model.CyberPolicyEvent{}).
		Where("delivery_state = ? AND attempts >= ? AND lease_until <= ?", "sending", 5, now).
		Updates(map[string]any{"delivery_state": "failed", "lease_owner": "", "lease_until": 0, "next_attempt_at": 0}).Error; err != nil {
		return err
	}
	var pending []model.CyberPolicyEvent
	ready := "attempts < 5 AND next_attempt_at <= ? AND (delivery_state = ? OR (delivery_state = ? AND lease_until <= ?))"
	if err := model.DB.WithContext(ctx).Where(ready, now, "pending", "sending", now).Order("id").Limit(10).Find(&pending).Error; err != nil {
		return err
	}
	for _, event := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		claim := model.DB.WithContext(ctx).Model(&model.CyberPolicyEvent{}).Where("id = ?", event.ID).Where(ready, now, "pending", "sending", now).
			Updates(map[string]any{"delivery_state": "sending", "lease_owner": owner, "lease_until": now + 300, "attempts": event.Attempts + 1})
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected == 0 {
			continue
		}
		var user model.User
		err := model.DB.WithContext(ctx).Where("id = ? AND subsite_id = ?", event.UserID, event.SubsiteID).First(&user).Error
		state := "sent"
		if err == nil && user.Email != "" {
			var title, body string
			title, body, err = RenderCyberPolicyEmail(user, event)
			if err == nil {
				err = SendEmailForTenant(event.SubsiteID, title, user.Email, body)
			}
		} else if err == nil {
			state = "skipped"
		}
		if err != nil {
			state = "pending"
			if event.Attempts >= 4 {
				state = "failed"
			}
		}
		result := model.DB.WithContext(ctx).Model(&model.CyberPolicyEvent{}).Where("id = ? AND delivery_state = ? AND lease_owner = ?", event.ID, "sending", owner).
			Updates(map[string]any{"delivery_state": state, "lease_owner": "", "lease_until": 0, "next_attempt_at": time.Now().Unix() + 60})
		if result.Error != nil {
			return result.Error
		}
	}
	return nil
}

func init() { RegisterSystemTaskHandler(cyberNotificationHandler{}) }
