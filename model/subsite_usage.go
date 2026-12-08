// Adapted from kiss-kedaya/sub2api tenant usage contracts at
// 77003c18e57a67d0236a7d418f176df52feb1c98. The gateway keeps its own log schema.
package model

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// MigrateSubsiteUsageLogTenants supports a physically separate log database.
// User tenancy is immutable; deleted user rows remain available through Unscoped.
// Only legacy zero-tenant rows are updated, in bounded batches, without joins
// between independently configured database connections.
func MigrateSubsiteUsageLogTenants(ctx context.Context) error {
	last := 0
	for {
		var users []struct{ Id, SubsiteID int }
		if err := DB.WithContext(ctx).Unscoped().Model(&User{}).Select("id", "subsite_id").Where("id > ? AND subsite_id > ?", last, 0).Order("id").Limit(500).Find(&users).Error; err != nil {
			return err
		}
		if len(users) == 0 {
			return nil
		}
		bySite := map[int][]int{}
		for _, user := range users {
			bySite[user.SubsiteID] = append(bySite[user.SubsiteID], user.Id)
			last = user.Id
		}
		for siteID, ids := range bySite {
			if err := LOG_DB.WithContext(ctx).Model(&Log{}).Where("subsite_id = ? AND user_id IN ?", 0, ids).Update("subsite_id", siteID).Error; err != nil {
				return err
			}
		}
	}
}

type SubsiteUsageFilter struct {
	Start     int64  `json:"start_timestamp"`
	End       int64  `json:"end_timestamp"`
	UserID    int    `json:"user_id"`
	TokenID   int    `json:"token_id"`
	Model     string `json:"model_name"`
	Group     string `json:"group"`
	RequestID string `json:"request_id"`
}

func (f SubsiteUsageFilter) Valid() bool {
	return f.Start >= 0 && f.End >= f.Start && f.End-f.Start <= 31*86400 && f.UserID >= 0 && f.TokenID >= 0 && len(f.Model) <= 256 && len(f.Group) <= 64 && len(f.RequestID) <= 64
}
func (f SubsiteUsageFilter) apply(query *gorm.DB, siteID int) *gorm.DB {
	query = query.Where("subsite_id = ? AND type = ? AND created_at >= ? AND created_at <= ?", siteID, LogTypeConsume, f.Start, f.End)
	if f.UserID > 0 {
		query = query.Where("user_id = ?", f.UserID)
	}
	if f.TokenID > 0 {
		query = query.Where("token_id = ?", f.TokenID)
	}
	if f.Model != "" {
		query = query.Where("model_name = ?", f.Model)
	}
	if f.Group != "" {
		query = query.Where(map[string]any{"group": f.Group})
	}
	if f.RequestID != "" {
		query = query.Where("request_id = ?", f.RequestID)
	}
	return query
}

type SubsiteUsageRow struct {
	ID               int    `json:"id"`
	UserID           int    `json:"user_id"`
	Username         string `json:"username"`
	CreatedAt        int64  `json:"created_at"`
	Model            string `json:"model_name"`
	Group            string `json:"group"`
	TokenName        string `json:"token_name"`
	Quota            int    `json:"quota"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	UseTime          int    `json:"use_time"`
	IsStream         bool   `json:"is_stream"`
	RequestID        string `json:"request_id"`
}
type SubsiteUsageSummary struct {
	Requests         int64 `json:"requests"`
	Quota            int64 `json:"quota"`
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
}
type SubsiteUsagePoint struct {
	Bucket int64  `json:"bucket"`
	Name   string `json:"name"`
	UserID int    `json:"user_id,omitempty"`
	SubsiteUsageSummary
}

func withSubsiteUsage(ctx context.Context, siteID, actorID int, f SubsiteUsageFilter, apply func(*gorm.DB, *gorm.DB) error) error {
	if !f.Valid() {
		return ErrSubsiteInvalid
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, false); err != nil {
			return err
		}
		if f.UserID > 0 {
			if _, err := RequireSubsiteUser(tx, siteID, f.UserID); err != nil {
				return err
			}
		}
		if f.TokenID > 0 {
			var count int64
			if err := tx.Model(&Token{}).Where("id = ? AND subsite_id = ?", f.TokenID, siteID).Count(&count).Error; err != nil {
				return err
			}
			if count != 1 {
				return ErrSubsiteForbidden
			}
		}
		logs := LOG_DB.WithContext(ctx)
		if LOG_DB == DB {
			logs = tx
		}
		return apply(f.apply(logs.Model(&Log{}), siteID), tx)
	})
}

func ListSubsiteUsage(ctx context.Context, siteID, actorID int, f SubsiteUsageFilter, offset, limit int) ([]SubsiteUsageRow, int64, error) {
	rows := []SubsiteUsageRow{}
	var total int64
	err := withSubsiteUsage(ctx, siteID, actorID, f, func(query, tx *gorm.DB) error {
		if err := query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
			return err
		}
		var logs []Log
		if err := query.Select("id", "user_id", "username", "created_at", "model_name", "group", "token_name", "quota", "prompt_tokens", "completion_tokens", "use_time", "is_stream", "request_id").Order("created_at DESC, id DESC").Offset(max(0, offset)).Limit(min(max(1, limit), 10001)).Find(&logs).Error; err != nil {
			return err
		}
		var groups []SubsiteGroupConfig
		if err := tx.Select("route", "display_name").Where("subsite_id = ?", siteID).Find(&groups).Error; err != nil {
			return err
		}
		displayNames := make(map[string]string, len(groups))
		for _, group := range groups {
			displayNames[group.Route] = group.DisplayName
		}
		for i := range logs {
			log := &logs[i]
			mapleProjectUserLog(log)
			log.Group = displayNames[log.Group]
			rows = append(rows, SubsiteUsageRow{ID: log.Id, UserID: log.UserId, Username: log.Username, CreatedAt: log.CreatedAt, Model: log.ModelName, Group: log.Group, TokenName: log.TokenName, Quota: log.Quota, PromptTokens: log.PromptTokens, CompletionTokens: log.CompletionTokens, UseTime: log.UseTime, IsStream: log.IsStream, RequestID: log.RequestId})
		}
		return nil
	})
	return rows, total, err
}

const subsiteUsageSummarySelect = "COUNT(*) AS requests, COALESCE(SUM(quota),0) AS quota, COALESCE(SUM(prompt_tokens),0) AS prompt_tokens, COALESCE(SUM(completion_tokens),0) AS completion_tokens"

func GetSubsiteUsageSummary(ctx context.Context, siteID, actorID int, f SubsiteUsageFilter) (*SubsiteUsageSummary, error) {
	var summary SubsiteUsageSummary
	err := withSubsiteUsage(ctx, siteID, actorID, f, func(query, _ *gorm.DB) error { return query.Select(subsiteUsageSummarySelect).Scan(&summary).Error })
	return &summary, err
}

func GetSubsiteUsageBreakdown(ctx context.Context, siteID, actorID int, f SubsiteUsageFilter, dimension string) ([]SubsiteUsagePoint, error) {
	rows := []SubsiteUsagePoint{}
	err := withSubsiteUsage(ctx, siteID, actorID, f, func(query, tx *gorm.DB) error {
		switch dimension {
		case "trend":
			interval := int64(time.Hour.Seconds())
			if f.End-f.Start > 3*86400 {
				interval = 86400
			}
			expression := fmt.Sprintf("created_at - (created_at %% %d)", interval)
			return query.Select(expression + " AS bucket, " + subsiteUsageSummarySelect).Group(expression).Order("bucket").Scan(&rows).Error
		case "models":
			return query.Select("model_name AS name, " + subsiteUsageSummarySelect).Group("model_name").Order("quota DESC").Limit(100).Scan(&rows).Error
		case "users":
			if err := query.Select("user_id, " + subsiteUsageSummarySelect).Group("user_id").Order("quota DESC").Limit(100).Scan(&rows).Error; err != nil {
				return err
			}
			ids := make([]int, 0, len(rows))
			for _, row := range rows {
				ids = append(ids, row.UserID)
			}
			var users []User
			if len(ids) > 0 {
				if err := tx.Unscoped().Select("id", "username").Where("subsite_id = ? AND id IN ?", siteID, ids).Find(&users).Error; err != nil {
					return err
				}
			}
			names := make(map[int]string, len(users))
			for _, user := range users {
				names[user.Id] = user.Username
			}
			for i := range rows {
				rows[i].Name = names[rows[i].UserID]
			}
			return nil
		default:
			return ErrSubsiteInvalid
		}
	})
	return rows, err
}
