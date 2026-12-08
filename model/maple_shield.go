package model

import (
	"encoding/json"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// MapleLogPublicErrorKey is the public log field that holds the message a
// non-admin reads instead of the raw error content of an error log row.
const MapleLogPublicErrorKey = "public_error"

// mapleProjectUserLog hides channel and upstream details from a log row a
// non-admin reads: the channel id, the upstream request id and, for error
// rows, the raw error text (replaced by the public message stored when the
// row was written, or by its status for rows written before the shield).
// Administrators keep every field. Call it after the user projection of
// Other.
func mapleProjectUserLog(log *Log) {
	if log == nil || !system_setting.GetMapleShieldSetting().Enabled {
		return
	}
	log.ChannelId = 0
	log.UpstreamRequestId = ""
	if log.Type != LogTypeError {
		return
	}
	var other map[string]json.RawMessage
	if log.Other != "" && common.UnmarshalJsonStr(log.Other, &other) == nil {
		var public string
		if raw, ok := other[MapleLogPublicErrorKey]; ok && common.Unmarshal(raw, &public) == nil && public != "" {
			log.Content = public
			return
		}
	}
	status, _, _ := strings.Cut(log.Content, ",")
	if strings.HasPrefix(status, "status_code=") {
		log.Content = status
		return
	}
	log.Content = "request failed"
}

// MapleChannelCircuitOpen is installed by the service layer and reports
// whether a channel's in-memory circuit breaker currently rejects traffic.
// It is only consulted for requests that carry a FilterMapleCircuitBreaker
// filter, and never for a pinned channel.
var MapleChannelCircuitOpen func(channelID int) bool

// mapleKeepClosedCircuits drops the candidates whose circuit is open when the
// request asked for it. When every candidate is open it fails open and keeps
// them all, so an outage of every channel never turns into "no channel".
func mapleKeepClosedCircuits[T any](items []T, filters []dto.ChannelFilter, channelID func(T) int) []T {
	hook := MapleChannelCircuitOpen
	if hook == nil || len(items) == 0 {
		return items
	}
	requested := false
	for _, filter := range filters {
		if filter.Kind == dto.FilterMapleCircuitBreaker {
			requested = true
			break
		}
	}
	if !requested {
		return items
	}
	kept := make([]T, 0, len(items))
	for _, item := range items {
		if !hook(channelID(item)) {
			kept = append(kept, item)
		}
	}
	if len(kept) == 0 {
		return items
	}
	return kept
}

// mapleChannelUpstreamText is the part of a channel the shield reads to learn
// which upstream addresses must never reach a client.
type mapleChannelUpstreamText struct {
	BaseURL       *string `gorm:"column:base_url"`
	Setting       *string `gorm:"column:setting"`
	OtherSettings string  `gorm:"column:settings"`
}

// MapleChannelUpstreamTexts returns, for every channel, the configured base
// URL and the raw settings JSON that may hold proxy or route URLs. Disabled
// channels are included: their upstreams must stay hidden too.
func MapleChannelUpstreamTexts() ([]string, error) {
	if DB == nil {
		return nil, nil
	}
	var rows []mapleChannelUpstreamText
	if err := DB.Model(&Channel{}).Select("base_url", "setting", "settings").Find(&rows).Error; err != nil {
		return nil, err
	}
	texts := make([]string, 0, len(rows)*3)
	for _, row := range rows {
		if row.BaseURL != nil && *row.BaseURL != "" {
			texts = append(texts, *row.BaseURL)
		}
		if row.Setting != nil && *row.Setting != "" {
			texts = append(texts, *row.Setting)
		}
		if row.OtherSettings != "" {
			texts = append(texts, row.OtherSettings)
		}
	}
	return texts, nil
}
