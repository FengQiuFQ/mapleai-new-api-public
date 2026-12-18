package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"gorm.io/gorm"
)

func CanWatchGroup(userGroup, group string) bool {
	return IsUserSelectableGroup(userGroup, group) && !system_setting.GetGroupDisplay(group).Hidden
}

func groupNotificationGroup(ctx context.Context, user model.User, group string) (string, float64, error) {
	if user.SubsiteID == 0 {
		if !CanWatchGroup(user.Group, group) {
			return "", 0, model.ErrSubsiteForbidden
		}
		return system_setting.GetGroupDisplay(group).Label, ResolveAccountGroupRatio(user.Id, 0, user.Group, group).GroupRatio, nil
	}
	rate, err := model.AuthorizeSubsiteGroup(ctx, user.SubsiteID, user.Id, group)
	if err != nil {
		return "", 0, err
	}
	var config model.SubsiteGroupConfig
	if err := model.DB.WithContext(ctx).Where("subsite_id = ? AND route = ? AND enabled = ?", user.SubsiteID, group, true).First(&config).Error; err != nil {
		return "", 0, err
	}
	label := config.DisplayName
	if label == "" {
		label = group
	}
	return label, rate, nil
}

func CanUserWatchGroup(ctx context.Context, user model.User, group string) bool {
	_, _, err := groupNotificationGroup(ctx, user, group)
	return err == nil
}

func groupNotificationAccessRevoked(err error) bool {
	return errors.Is(err, model.ErrSubsiteForbidden) || errors.Is(err, model.ErrSubsiteInactive) || errors.Is(err, gorm.ErrRecordNotFound)
}

// The fingerprint reflects configured prices, including the complete peak/off-peak
// expression. A scheduled time-of-day transition alone is not an administrator price change.
func GroupNotificationPriceFingerprint(userGroup, group string) (string, error) {
	return groupNotificationPriceFingerprint(group, GetUserGroupRatio(userGroup, group))
}

func groupNotificationPriceFingerprint(group string, groupRate float64) (string, error) {
	var models []string
	if err := model.DB.Model(&model.Ability{}).Where(map[string]any{"group": group}).Distinct("model").Pluck("model", &models).Error; err != nil {
		return "", err
	}
	sort.Strings(models)
	prices := make([]any, 0, len(models))
	for _, name := range models {
		billingName := billing_setting.ResolveBillingModelName(name)
		if _, configured := billing_setting.GetGroupBillingExpr(group, name); configured {
			billingName = name
		}
		common.OptionMapRWMutex.RLock()
		expression, hasExpression := billing_setting.GetGroupBillingExpr(group, billingName)
		mode := billing_setting.GetBillingMode(billingName)
		if !hasExpression && mode == billing_setting.BillingModeTieredExpr {
			expression, hasExpression = billing_setting.GetBillingExpr(billingName)
		}
		common.OptionMapRWMutex.RUnlock()
		if hasExpression {
			prices = append(prices, []any{name, mode, expression})
			continue
		}
		price, hasPrice := ratio_setting.GetModelPrice(billingName, false)
		if hasPrice {
			prices = append(prices, []any{name, "fixed", price})
			continue
		}
		ratio, hasRatio, _ := ratio_setting.GetModelRatio(billingName)
		cache, _ := ratio_setting.GetCacheRatio(billingName)
		createCache, _ := ratio_setting.GetCreateCacheRatio(billingName)
		image, _ := ratio_setting.GetImageRatio(billingName)
		prices = append(prices, []any{name, "ratio", ratio, hasRatio, ratio_setting.GetCompletionRatio(billingName), cache, createCache, image, ratio_setting.GetAudioRatio(billingName), ratio_setting.GetAudioCompletionRatio(billingName)})
	}
	// Task plugins can override a model's price independently of the chat
	// expression. Only plugins routed by this group participate in its digest.
	var abilities []model.Ability
	if err := model.DB.Where(map[string]any{"group": group}).Find(&abilities).Error; err != nil {
		return "", err
	}
	channelModels := map[int][]string{}
	for _, ability := range abilities {
		channelModels[ability.ChannelId] = append(channelModels[ability.ChannelId], ability.Model)
	}
	var channels []model.Channel
	if err := model.DB.Model(&model.Channel{}).Select("id", "setting", "model_mapping").Where("type = ? AND id IN (?)", constant.ChannelTypeTaskPlugin,
		model.DB.Model(&model.Ability{}).Select("channel_id").Where(map[string]any{"group": group})).Find(&channels).Error; err != nil {
		return "", err
	}
	taskPrices := map[string]string{}
	for _, channel := range channels {
		var setting dto.ChannelSettings
		if channel.Setting == nil || common.UnmarshalJsonStr(*channel.Setting, &setting) != nil || setting.TaskPluginKey == "" {
			continue
		}
		mapping := map[string]string{}
		if channel.ModelMapping != nil {
			_ = common.UnmarshalJsonStr(*channel.ModelMapping, &mapping)
		}
		for _, name := range channelModels[channel.Id] {
			common.OptionMapRWMutex.RLock()
			expression, _, configured := billing_setting.ResolveTaskBillingExpr(setting.TaskPluginKey, name, mapping[name])
			common.OptionMapRWMutex.RUnlock()
			if configured && strings.TrimSpace(expression) != "" {
				encodedKey, err := common.Marshal([]string{setting.TaskPluginKey, name, mapping[name], expression})
				if err != nil {
					return "", err
				}
				taskPrices[string(encodedKey)] = expression
			}
		}
	}
	taskEntries := make([]string, 0, len(taskPrices))
	for key := range taskPrices {
		taskEntries = append(taskEntries, key)
	}
	sort.Strings(taskEntries)
	encoded, err := common.Marshal([]any{groupRate, prices, taskEntries})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// Unknown or sparse traffic never implies recovery. A disabled route is a
// configuration fact; a traffic outage requires at least five actual attempts.
func groupNotificationAvailability(ctx context.Context, group string, now int64) (string, error) {
	return groupNotificationTenantAvailability(ctx, 0, group, now)
}

func groupNotificationTenantAvailability(ctx context.Context, siteID int, group string, now int64) (string, error) {
	state, err := groupTenantAvailability(ctx, siteID, group, now, 15*60)
	if state == "disabled" {
		state = "unknown"
	}
	return state, err
}

func groupTenantAvailability(ctx context.Context, siteID int, group string, now, windowSeconds int64) (string, error) {
	state, _, err := groupTenantAvailabilityEvidence(ctx, siteID, group, now, windowSeconds)
	return state, err
}

func groupTenantAvailabilityEvidence(ctx context.Context, siteID int, group string, now, windowSeconds int64) (string, int64, error) {
	active := operation_setting.GetMonitorSetting().ActiveMonitorEnabled
	if !active {
		var enabled int64
		query := model.DB.WithContext(ctx).Model(&model.Ability{}).Where(map[string]any{"group": group, "enabled": true})
		if siteID > 0 {
			channels := model.DB.Model(&model.Channel{}).Select("id").Where("subsite_id IN ?", []int{0, siteID})
			query = query.Where("channel_id IN (?)", channels)
		}
		if err := query.Count(&enabled).Error; err != nil {
			return "", 0, err
		}
		if enabled == 0 {
			return "unavailable", now, nil
		}
	}
	requests, successes, err := perfmetrics.QueryGroupNotificationTenantHealthWindow(ctx, siteID, group, now, windowSeconds)
	if err != nil {
		return "", 0, err
	}
	if active && (requests == 0 || successes == 0) {
		state, observedAt, probeErr := model.GroupProbeEvidence(ctx, siteID, group, now)
		if probeErr != nil || requests == 0 || state == "available" {
			return state, observedAt, probeErr
		}
	}
	if requests == 0 || (!active && requests < 5) {
		return "unknown", now, nil
	}
	if successes == 0 {
		return "unavailable", now, nil
	}
	if float64(successes)/float64(requests) >= .95 {
		return "available", now, nil
	}
	return "unknown", now, nil
}

type groupNotificationSender func(context.Context, model.User, model.GroupNotificationDelivery, model.GroupNotificationEvent, string) error

func sendGroupNotification(ctx context.Context, user model.User, delivery model.GroupNotificationDelivery, event model.GroupNotificationEvent, label string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %v", ErrNotificationNotStarted, err)
	}
	setting := user.GetSetting()
	setting.NotifyType = delivery.Channel
	title, content := renderGroupNotification(setting.Language, event.Kind, label)
	if delivery.Channel == "email" {
		content = "<p>" + html.EscapeString(content) + "</p>"
		// Group alerts use the bound account address. A legacy free-text
		// notification override is not an independently verified recipient.
		setting.NotificationEmail = user.Email
	}
	return NotifyUserContext(ctx, user.Id, user.Email, setting, dto.NewNotify("group_watch:"+delivery.Channel, title, content, nil))
}
func renderGroupNotification(language, kind, label string) (string, string) {
	subjectKey, contentKey := i18n.MsgGroupWatchUpdatedSubject, i18n.MsgGroupWatchUpdatedContent
	switch kind {
	case "price_changed":
		subjectKey, contentKey = i18n.MsgGroupWatchPriceChangedSubject, i18n.MsgGroupWatchPriceChangedContent
	case "unavailable":
		subjectKey, contentKey = i18n.MsgGroupWatchUnavailableSubject, i18n.MsgGroupWatchUnavailableContent
	case "recovered":
		subjectKey, contentKey = i18n.MsgGroupWatchRecoveredSubject, i18n.MsgGroupWatchRecoveredContent
	}
	return i18n.Translate(language, subjectKey),
		i18n.Translate(language, contentKey, map[string]any{"Group": label})
}

func StartGroupNotificationSubscription(ctx context.Context, user model.User, group string, now int64) error {
	_, rate, err := groupNotificationGroup(ctx, user, group)
	if err != nil {
		return err
	}
	fingerprint, err := groupNotificationPriceFingerprint(group, rate)
	if err != nil {
		return err
	}
	availability, err := groupNotificationTenantAvailability(ctx, user.SubsiteID, group, now)
	if err != nil {
		return err
	}
	return model.ActivateGroupNotificationSubscription(ctx, user.Id, group, fingerprint, availability, now)
}

// RunGroupNotificationPass records observations and drains the durable outbox.
// sender is injected only by local tests; the scheduled handler uses the configured transport.
func RunGroupNotificationPass(ctx context.Context, now int64, sender groupNotificationSender) error {
	if sender == nil {
		sender = sendGroupNotification
	}
	users := map[int]model.User{}
	userErrors := map[int]error{}
	loadUser := func(id int) (model.User, error) {
		if user, ok := users[id]; ok {
			return user, nil
		}
		if err, ok := userErrors[id]; ok {
			return model.User{}, err
		}
		var user model.User
		err := model.DB.WithContext(ctx).Select("id", "status", "email", "group", "setting", "subsite_id").First(&user, id).Error
		if err != nil {
			userErrors[id] = err
			return user, err
		}
		users[id] = user
		return user, nil
	}
	type healthKey struct {
		siteID int
		group  string
	}
	health := map[healthKey]string{}
	var subscriptions []model.GroupNotificationSubscription
	err := model.DB.WithContext(ctx).Where("active = ?", true).FindInBatches(&subscriptions, 100, func(tx *gorm.DB, _ int) error {
		for _, sub := range subscriptions {
			if err := ctx.Err(); err != nil {
				return err
			}
			user, err := loadUser(sub.UserID)
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					continue
				}
				return err
			}
			_, rate, accessErr := groupNotificationGroup(ctx, user, sub.Group)
			if accessErr != nil && !groupNotificationAccessRevoked(accessErr) {
				return accessErr
			}
			if user.Status != common.UserStatusEnabled || accessErr != nil {
				if err := model.DeactivateObservedGroupNotificationSubscription(ctx, sub, now); err != nil {
					return err
				}
				continue
			}
			fingerprint, err := groupNotificationPriceFingerprint(sub.Group, rate)
			if err != nil {
				return err
			}
			key := healthKey{user.SubsiteID, sub.Group}
			availability, ok := health[key]
			if !ok {
				availability, err = groupNotificationTenantAvailability(ctx, user.SubsiteID, sub.Group, now)
				if err != nil {
					return err
				}
				health[key] = availability
			}
			if err := model.ObserveGroupNotification(ctx, sub, fingerprint, availability, now); err != nil {
				return err
			}
		}
		return nil
	}).Error
	if err != nil {
		return err
	}
	// A process may have died after the provider accepted a message. Such sends
	// remain uncertain rather than being replayed and generating duplicate mail.
	if err := model.DB.WithContext(ctx).Model(&model.GroupNotificationDelivery{}).Where("state = ? AND claim_until < ?", "sending", now).
		Updates(map[string]any{"state": "unknown", "last_error": "DELIVERY_UNCERTAIN", "updated_at": now}).Error; err != nil {
		return err
	}
	var pending []model.GroupNotificationDelivery
	if err := model.DB.WithContext(ctx).Where("state = ? AND next_attempt_at <= ?", "pending", now).Order("id").Limit(200).Find(&pending).Error; err != nil {
		return err
	}
	for _, delivery := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		claim, err := common.GenerateRandomCharsKey(32)
		if err != nil {
			return err
		}
		claimed, err := model.ClaimGroupNotificationDelivery(ctx, delivery.ID, claim, now)
		if err != nil {
			return err
		}
		if !claimed {
			continue
		}
		state, errorCode := "cancelled", "PREFERENCES_OR_ACCESS_CHANGED"
		// Re-read recipient, scope and preferences immediately before delivery.
		deliveryErr := model.DB.WithContext(ctx).Where("id = ? AND claim_token = ?", delivery.ID, claim).First(&delivery).Error
		var user model.User
		userErr := model.DB.WithContext(ctx).Select("id", "status", "email", "group", "setting", "subsite_id").First(&user, delivery.UserID).Error
		var event model.GroupNotificationEvent
		eventErr := model.DB.WithContext(ctx).First(&event, delivery.EventID).Error
		var sub model.GroupNotificationSubscription
		if eventErr == nil {
			eventErr = model.DB.WithContext(ctx).First(&sub, event.SubscriptionID).Error
		}
		label, _, accessErr := groupNotificationGroup(ctx, user, sub.Group)
		if accessErr != nil && !groupNotificationAccessRevoked(accessErr) {
			userErr = errors.Join(userErr, accessErr)
		}
		preference, prefErr := model.GetGroupNotificationPreference(model.DB.WithContext(ctx), delivery.UserID)
		if userErr != nil || eventErr != nil || prefErr != nil || deliveryErr != nil {
			var readErr error
			if !errors.Is(userErr, gorm.ErrRecordNotFound) && userErr != nil {
				readErr = userErr
			}
			if !errors.Is(eventErr, gorm.ErrRecordNotFound) && eventErr != nil {
				readErr = errors.Join(readErr, eventErr)
			}
			if prefErr != nil {
				readErr = errors.Join(readErr, prefErr)
			}
			if deliveryErr != nil && !errors.Is(deliveryErr, gorm.ErrRecordNotFound) {
				readErr = errors.Join(readErr, deliveryErr)
			}
			if readErr != nil {
				retryCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				err = model.RetryGroupNotificationDelivery(retryCtx, delivery.ID, claim, "READ_FAILED", now+60, now)
				cancel()
				return errors.Join(readErr, err)
			}
		} else if !delivery.CancelRequested && user.Status == common.UserStatusEnabled && sub.Active && sub.Generation == event.Generation && preference.Enabled &&
			accessErr == nil && sub.UserID == user.Id && event.UserID == user.Id && event.CreatedAt >= now-7*24*3600 &&
			((event.Kind == "price_changed" && preference.PriceChanges) || (event.Kind != "price_changed" && preference.Availability)) &&
			((delivery.Channel == "email" && preference.Email) || (delivery.Channel == "bark" && preference.Bark)) {
			setting := user.GetSetting()
			configured := (delivery.Channel == "email" && strings.TrimSpace(user.Email) != "") || (delivery.Channel == "bark" && setting.BarkUrl != "")
			if configured {
				err = sender(ctx, user, delivery, event, label)
				switch {
				case err == nil:
					state, errorCode = "sent", ""
				case errors.Is(err, ErrNotificationRateLimit), errors.Is(err, ErrNotificationNotStarted):
					// Only known pre-transport failures release the claim. Persistent
					// cancellation still wins if preferences were changed during the call.
					retryCode := "NOT_STARTED"
					if errors.Is(err, ErrNotificationRateLimit) {
						retryCode = "RATE_LIMITED"
					}
					retryCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					err = model.RetryGroupNotificationDelivery(retryCtx, delivery.ID, claim, retryCode, now+int64(getDuration()/time.Second), now)
					cancel()
					if err != nil {
						return err
					}
					continue
				default:
					state, errorCode = "unknown", "DELIVERY_UNCERTAIN"
				}
			} else {
				errorCode = "DESTINATION_NOT_CONFIGURED"
			}
		}
		// Completing an already attempted send uses a fresh short context even if
		// the worker lease was cancelled, so a known acknowledgement is preserved.
		err = settleGroupNotificationDelivery(delivery.ID, claim, state, errorCode, now)
		if err != nil {
			return err
		}
	}
	return model.PruneGroupNotificationHistory(ctx, now-30*24*3600)
}

// A provider acknowledgement remains owned by this sender until its fenced
// receipt settles. Database retries never re-enter transport.
func settleGroupNotificationDelivery(id int64, claim, state, errorCode string, now int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	delay := 50 * time.Millisecond
	for {
		err := model.FinishGroupNotificationDelivery(ctx, id, claim, state, errorCode, now)
		if err == nil || errors.Is(err, model.ErrGroupNotificationClaimChanged) {
			return err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return errors.Join(err, ctx.Err())
		case <-timer.C:
		}
		delay = min(delay*2, time.Second)
	}
}

type groupNotificationHandler struct{}

func (groupNotificationHandler) Type() string            { return "group_notifications" }
func (groupNotificationHandler) Enabled() bool           { return true }
func (groupNotificationHandler) Interval() time.Duration { return time.Minute }
func (groupNotificationHandler) NewPayload() any         { return nil }
func (groupNotificationHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	err := RunGroupNotificationPass(ctx, common.GetTimestamp(), nil)
	state, message := model.SystemTaskStatusSucceeded, ""
	if err != nil {
		state, message = model.SystemTaskStatusFailed, "Group notification processing failed"
	}
	if finishErr := model.FinishSystemTask(task.TaskID, runnerID, state, nil, message); finishErr != nil {
		common.SysError(fmt.Sprintf("group notification task completion failed: %v", finishErr))
	}
}
func init() { RegisterSystemTaskHandler(groupNotificationHandler{}) }
