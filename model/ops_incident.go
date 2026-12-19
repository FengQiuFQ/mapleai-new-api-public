package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrOpsIncidentChanged = errors.New("error event changed; refresh before updating")

// OpsIncident is a metadata-only index of recorded relay errors. Bodies,
// credentials, IPs and upstream addresses stay out of the operations index.
// Resolution lives in the main database even when logs use ClickHouse.
type OpsIncident struct {
	ID                int64  `json:"id" gorm:"primaryKey;index:idx_ops_incident_time_id,priority:2"`
	EventKey          string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	RequestID         string `json:"request_id" gorm:"type:varchar(64);index"`
	UpstreamRequestID string `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index"`
	CreatedAt         int64  `json:"created_at" gorm:"index:idx_ops_incident_time_id,priority:1"`
	UserID            int    `json:"user_id" gorm:"index"`
	TokenID           int    `json:"token_id"`
	ChannelID         int    `json:"channel_id" gorm:"index"`
	ModelName         string `json:"model_name" gorm:"type:varchar(128);index"`
	UseGroup          string `json:"use_group" gorm:"type:varchar(128);index"`
	StatusCode        int    `json:"status_code" gorm:"index"`
	ErrorCode         string `json:"error_code" gorm:"type:varchar(128)"`
	Category          string `json:"category" gorm:"type:varchar(32);index"`
	Resolved          bool   `json:"resolved" gorm:"index"`
	ResolvedAt        int64  `json:"resolved_at"`
	ResolvedBy        int    `json:"resolved_by"`
	Revision          int64  `json:"revision" gorm:"default:1"`
}

// OpsIncidentAction is committed with the state mutation. It remains an
// immutable local trail if the independent audit/log database is unavailable.
type OpsIncidentAction struct {
	ID         int64 `json:"id" gorm:"primaryKey"`
	IncidentID int64 `json:"incident_id" gorm:"index"`
	ActorID    int   `json:"actor_id"`
	CreatedAt  int64 `json:"created_at"`
	Resolved   bool  `json:"resolved"`
	Revision   int64 `json:"revision"`
}

func OpsIncidentMigrationModels() []any {
	return []any{&OpsIncident{}, &OpsIncidentAction{}}
}

func opsErrorCategory(status int, channelID int) string {
	switch {
	case status == 499:
		return "client_disconnect"
	case status == 429 || status == 529:
		return "rate_limit"
	case channelID > 0:
		return "upstream"
	case status >= 500:
		return "internal"
	case status >= 400:
		return "client_request"
	default:
		return "unknown"
	}
}

// IndexOpsError is idempotent for a source error log. A retry/import never
// reopens an event that an operator already resolved.
func IndexOpsError(ctx context.Context, log *Log) error {
	if log == nil || log.Type != LogTypeError || log.RequestId == "" {
		return nil
	}
	var metadata struct {
		StatusCode int    `json:"status_code"`
		ErrorCode  string `json:"error_code"`
		RootInfo   struct {
			EventID string `json:"ops_event_id"`
		} `json:"root_info"`
	}
	if log.Other != "" {
		if err := common.Unmarshal([]byte(log.Other), &metadata); err != nil {
			return err
		}
	}
	identity := fmt.Sprintf("%d\x00%s\x00%d\x00%s\x00%d\x00%d", log.Id, log.RequestId, log.ChannelId, log.UpstreamRequestId, log.CreatedAt, metadata.StatusCode)
	if metadata.RootInfo.EventID != "" {
		identity = metadata.RootInfo.EventID
	}
	key := sha256.Sum256([]byte(identity))
	incident := OpsIncident{
		EventKey: fmt.Sprintf("%x", key), RequestID: log.RequestId,
		UpstreamRequestID: log.UpstreamRequestId, CreatedAt: log.CreatedAt,
		UserID: log.UserId, TokenID: log.TokenId, ChannelID: log.ChannelId,
		ModelName: log.ModelName, UseGroup: log.Group,
		StatusCode: metadata.StatusCode, ErrorCode: truncateOpsText(metadata.ErrorCode, 128),
		Category: opsErrorCategory(metadata.StatusCode, log.ChannelId), Revision: 1,
	}
	return DB.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "event_key"}}, DoNothing: true}).Create(&incident).Error
}

func truncateOpsText(value string, maxLength int) string {
	runes := []rune(strings.TrimSpace(value))
	return string(runes[:min(len(runes), maxLength)])
}

type OpsIncidentFilter struct {
	StartTime  int64
	EndTime    int64
	Resolved   *bool
	RequestID  string
	ChannelID  int
	ModelName  string
	Category   string
	StatusCode int
}

func opsIncidentQuery(ctx context.Context, filter OpsIncidentFilter) *gorm.DB {
	query := DB.WithContext(ctx).Model(&OpsIncident{}).Where("created_at >= ? AND created_at <= ?", filter.StartTime, filter.EndTime)
	if filter.Resolved != nil {
		query = query.Where("resolved = ?", *filter.Resolved)
	}
	if filter.RequestID != "" {
		query = query.Where("(request_id = ? OR upstream_request_id = ?)", filter.RequestID, filter.RequestID)
	}
	if filter.ChannelID > 0 {
		query = query.Where("channel_id = ?", filter.ChannelID)
	}
	if filter.ModelName != "" {
		query = query.Where("model_name = ?", filter.ModelName)
	}
	if filter.Category != "" {
		query = query.Where("category = ?", filter.Category)
	}
	if filter.StatusCode > 0 {
		query = query.Where("status_code = ?", filter.StatusCode)
	}
	return query
}

func ListOpsIncidents(ctx context.Context, filter OpsIncidentFilter, offset, limit int) ([]OpsIncident, int64, error) {
	var total int64
	if err := opsIncidentQuery(ctx, filter).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := make([]OpsIncident, 0)
	err := opsIncidentQuery(ctx, filter).Order("created_at DESC, id DESC").Offset(offset).Limit(limit).Find(&rows).Error
	return rows, total, err
}

type OpsIncidentSummary struct {
	Total      int64 `json:"total"`
	Unresolved int64 `json:"unresolved"`
	Server5xx  int64 `json:"server_5xx" gorm:"column:server_5xx"`
	RateLimit  int64 `json:"rate_limit"`
	Disconnect int64 `json:"client_disconnect"`
}

func GetOpsIncidentSummary(ctx context.Context, filter OpsIncidentFilter) (OpsIncidentSummary, error) {
	var result OpsIncidentSummary
	err := opsIncidentQuery(ctx, filter).Select("COUNT(*) AS total, COALESCE(SUM(CASE WHEN resolved = ? THEN 1 ELSE 0 END), 0) AS unresolved, COALESCE(SUM(CASE WHEN status_code >= 500 AND status_code <> 529 THEN 1 ELSE 0 END), 0) AS server_5xx, COALESCE(SUM(CASE WHEN category = 'rate_limit' THEN 1 ELSE 0 END), 0) AS rate_limit, COALESCE(SUM(CASE WHEN category = 'client_disconnect' THEN 1 ELSE 0 END), 0) AS disconnect", false).Scan(&result).Error
	return result, err
}

func GetOpsIncident(ctx context.Context, id int64) (*OpsIncident, []OpsIncidentAction, error) {
	var incident OpsIncident
	if err := DB.WithContext(ctx).First(&incident, id).Error; err != nil {
		return nil, nil, err
	}
	actions := make([]OpsIncidentAction, 0)
	err := DB.WithContext(ctx).Where("incident_id = ?", id).Order("id DESC").Limit(100).Find(&actions).Error
	return &incident, actions, err
}

func SetOpsIncidentResolution(ctx context.Context, id, revision int64, resolved bool, actorID int) (*OpsIncident, error) {
	var incident OpsIncident
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&incident, id).Error; err != nil {
			return err
		}
		if incident.Revision != revision {
			return ErrOpsIncidentChanged
		}
		if incident.Resolved == resolved {
			return nil
		}
		now := common.GetTimestamp()
		resolvedAt, resolvedBy := int64(0), 0
		if resolved {
			resolvedAt, resolvedBy = now, actorID
		}
		if !common.AdminActivityLoggingEnabled {
			resolvedBy = 0
		}
		result := tx.Model(&OpsIncident{}).Where("id = ? AND revision = ?", id, revision).
			Updates(map[string]any{"resolved": resolved, "resolved_at": resolvedAt, "resolved_by": resolvedBy, "revision": revision + 1})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrOpsIncidentChanged
		}
		if common.AdminActivityLoggingEnabled {
			if err := tx.Create(&OpsIncidentAction{IncidentID: id, ActorID: actorID, CreatedAt: now, Resolved: resolved, Revision: revision + 1}).Error; err != nil {
				return err
			}
		}
		return tx.First(&incident, id).Error
	})
	return &incident, err
}

func DeleteOldOpsIncidentBatch(ctx context.Context, cutoff int64, limit int) (int64, error) {
	if cutoff <= 0 || limit < 1 || limit > 500 {
		return 0, errors.New("invalid operations cleanup bounds")
	}
	var deleted int64
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []int64
		if err := tx.Model(&OpsIncident{}).Where("created_at < ?", cutoff).Order("id").Limit(limit).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		if err := tx.Where("incident_id IN ?", ids).Delete(&OpsIncidentAction{}).Error; err != nil {
			return err
		}
		result := tx.Where("id IN ? AND created_at < ?", ids, cutoff).Delete(&OpsIncident{})
		deleted = result.RowsAffected
		return result.Error
	})
	return deleted, err
}
