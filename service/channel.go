package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

func formatNotifyType(channelId int, status int) string {
	return fmt.Sprintf("%s_%d_%d", dto.NotifyTypeChannelUpdate, channelId, status)
}

func shouldCloseActiveWebSocketsAfterDisable(channelId int) (bool, *model.Channel) {
	channel, err := model.GetChannelById(channelId, true)
	if err != nil {
		common.SysLog(common.LogText("failed to check channel status before closing active websockets: channel_id=%d, error=%v", channelId, err))
		return true, nil
	}
	return channel.Status != common.ChannelStatusEnabled, channel
}

// disable & notify
func DisableChannel(channelError types.ChannelError, reason string) {
	common.SysLog(common.LogText("channel %q (#%d) failed, disabling it, reason: %s", channelError.ChannelName, channelError.ChannelId, common.LocalLogPreview(reason)))

	// 检查是否启用自动禁用功能
	if !channelError.AutoBan {
		common.SysLog(common.LogText("channel %q (#%d) has automatic disabling turned off, skipping", channelError.ChannelName, channelError.ChannelId))
		return
	}

	success := model.UpdateChannelStatus(channelError.ChannelId, channelError.UsingKey, common.ChannelStatusAutoDisabled, reason)
	notifyDisabledChannel(channelError, reason, success)
}

func notifyDisabledChannel(channelError types.ChannelError, reason string, success bool) {
	if success {
		closeWebSockets, channel := shouldCloseActiveWebSocketsAfterDisable(channelError.ChannelId)
		if closeWebSockets {
			CloseActiveWebSocketsForChannel(channelError.ChannelId, ChannelDisabledCloseReason)
		}
		params := map[string]any{"Name": channelError.ChannelName, "Id": channelError.ChannelId, "Reason": reason}
		NotifyChannelWatchers(formatNotifyType(channelError.ChannelId, common.ChannelStatusAutoDisabled), func(lang string) (string, string) {
			return i18n.Translate(lang, i18n.MsgChannelNotifyDisabledSubject, params), i18n.Translate(lang, i18n.MsgChannelNotifyDisabledContent, params)
		})
		if common.IsMasterNode && channel != nil {
			scheduledPlugins.disabled(channel, channelError.UsingKey, time.Now())
		}
	}
}

// Short transient failures retain the configured error-code policy. Sustained
// failed active probes also remove the route from actual request selection.
func ApplyChannelProbeFailure(ctx context.Context, channel *model.Channel, now int64) error {
	if !operation_setting.GetMonitorSetting().ActiveMonitorEnabled || !common.AutomaticDisableChannelEnabled || !channel.GetAutoBan() || channel.Status != common.ChannelStatusEnabled || !model.ChannelProbeEnabled(channel, model.ChannelProbeAvailability) {
		return nil
	}
	since, err := model.ChannelProbeFailureSince(ctx, channel, now)
	if err != nil || since == 0 || now-since < 10*60 {
		return err
	}
	reason := "Channel test failed"
	changed := model.DisableChannelProbe(channel, reason)
	notifyDisabledChannel(*types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, "", channel.GetAutoBan()), reason, changed)
	return nil
}

func EnableChannel(channelId int, usingKey string, channelName string) {
	notifyEnabledChannel(channelId, channelName, model.UpdateChannelStatus(channelId, usingKey, common.ChannelStatusEnabled, ""))
}

func EnableProbedChannel(tested *model.Channel, usingKey string) {
	notifyEnabledChannel(tested.Id, tested.Name, model.RecoverChannelProbe(tested, usingKey))
}

func notifyEnabledChannel(channelId int, channelName string, success bool) {
	if success {
		MapleResetChannelCircuit(channelId)
		params := map[string]any{"Name": channelName, "Id": channelId}
		NotifyChannelWatchers(formatNotifyType(channelId, common.ChannelStatusEnabled), func(lang string) (string, string) {
			return i18n.Translate(lang, i18n.MsgChannelNotifyEnabledSubject, params), i18n.Translate(lang, i18n.MsgChannelNotifyEnabledContent, params)
		})
	}
}

func ShouldDisableChannel(err *types.NewAPIError) bool {
	if !common.AutomaticDisableChannelEnabled {
		return false
	}
	if err == nil {
		return false
	}
	if isModelScopedRelayError(err) {
		return false
	}
	// Channel key and config errors fail for every request, so they disable.
	// Errors new-api raised itself never do: the request may not have reached
	// the upstream, and their message can carry client input that would
	// otherwise match a disable keyword.
	switch RelayErrorSource(err) {
	case "channel":
		return true
	case "local":
		return false
	}
	switch MapleClassifyRelayError(err).Code {
	case MapleErrContentBlocked, MapleErrModelNotFound, MapleErrInvalidRequest:
		return false
	}
	if types.IsSkipRetryError(err) {
		return false
	}
	if operation_setting.ShouldDisableByStatusCode(err.StatusCode) {
		return true
	}

	lowerMessage := strings.ToLower(err.Error())
	search, _ := AcSearch(lowerMessage, operation_setting.AutomaticDisableKeywords, true)
	return search
}

func isModelScopedRelayError(err *types.NewAPIError) bool {
	return err != nil && RelayErrorSource(err) == "upstream" &&
		mapleModelGonePattern.MatchString(mapleUpstreamTokens(err)+" "+err.Error())
}

func ShouldEnableChannel(newAPIError *types.NewAPIError, status int) bool {
	if !common.AutomaticEnableChannelEnabled {
		return false
	}
	if newAPIError != nil {
		return false
	}
	if status != common.ChannelStatusAutoDisabled {
		return false
	}
	return true
}
