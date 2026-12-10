package model

// Announcement targeting and explicit read acknowledgement adapted from
// kiss-kedaya/sub2api 77003c18e57a67d0236a7d418f176df52feb1c98
// (LGPL-3.0-or-later). Quota integers and canonical route names are MapleAI's
// native identities; reference subscription group IDs are never reused here.

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type SubsiteAnnouncementTargeting struct {
	AnyOf []SubsiteAnnouncementConditionGroup `json:"any_of,omitempty"`
}

type SubsiteAnnouncementConditionGroup struct {
	AllOf []SubsiteAnnouncementCondition `json:"all_of"`
}

type SubsiteAnnouncementCondition struct {
	Type     string   `json:"type"`
	Operator string   `json:"operator"`
	Groups   []string `json:"groups,omitempty"`
	// Value is an integer quota amount, in the same unit as User.Quota.
	Value int64 `json:"value,omitempty"`
}

type SubsiteAnnouncementRead struct {
	ID             int       `json:"-"`
	SubsiteID      int       `json:"-" gorm:"uniqueIndex:ux_subsite_announcement_read,priority:1;not null"`
	UserID         int       `json:"-" gorm:"uniqueIndex:ux_subsite_announcement_read,priority:2;not null"`
	AnnouncementID int       `json:"id" gorm:"uniqueIndex:ux_subsite_announcement_read,priority:3;not null"`
	ReadAt         time.Time `json:"read_at" gorm:"not null"`
}

type SubsiteUserAnnouncement struct {
	ID         int        `json:"id"`
	Revision   int64      `json:"revision"`
	Title      string     `json:"title"`
	Content    string     `json:"content"`
	NotifyMode string     `json:"notify_mode"`
	StartsAt   *time.Time `json:"starts_at,omitempty"`
	EndsAt     *time.Time `json:"ends_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	ReadAt     *time.Time `json:"read_at"`
}

type SubsiteAnnouncementSummary struct {
	Total  int `json:"total"`
	Unread int `json:"unread"`
}

type SubsiteAnnouncementReadStatus struct {
	UserID   int        `json:"user_id"`
	Username string     `json:"username"`
	Quota    int64      `json:"quota"`
	Eligible bool       `json:"eligible"`
	ReadAt   *time.Time `json:"read_at"`
}

func (target *SubsiteAnnouncementTargeting) normalize() error {
	if len(target.AnyOf) > 50 {
		return ErrSubsiteInvalid
	}
	for i := range target.AnyOf {
		group := &target.AnyOf[i]
		if len(group.AllOf) == 0 || len(group.AllOf) > 50 {
			return ErrSubsiteInvalid
		}
		for j := range group.AllOf {
			condition := &group.AllOf[j]
			condition.Type = strings.TrimSpace(condition.Type)
			condition.Operator = strings.TrimSpace(condition.Operator)
			switch condition.Type {
			case "balance":
				if len(condition.Groups) != 0 || !slices.Contains([]string{"gt", "gte", "lt", "lte", "eq"}, condition.Operator) {
					return ErrSubsiteInvalid
				}
			case "subscription":
				if condition.Operator != "in" || len(condition.Groups) == 0 || len(condition.Groups) > 50 || condition.Value != 0 {
					return ErrSubsiteInvalid
				}
				seen := map[string]bool{}
				for k, route := range condition.Groups {
					route = strings.TrimSpace(route)
					if route == "" || !utf8.ValidString(route) || strings.ContainsRune(route, 0) || utf8.RuneCountInString(route) > 64 || seen[route] {
						return ErrSubsiteInvalid
					}
					condition.Groups[k], seen[route] = route, true
				}
			default:
				return ErrSubsiteInvalid
			}
		}
	}
	return nil
}

func (target SubsiteAnnouncementTargeting) needsSubscriptions() bool {
	for _, group := range target.AnyOf {
		for _, condition := range group.AllOf {
			if condition.Type == "subscription" {
				return true
			}
		}
	}
	return false
}

func validateSubsiteAnnouncementGroups(tx *gorm.DB, siteID int, target SubsiteAnnouncementTargeting) error {
	routes := map[string]bool{}
	for _, group := range target.AnyOf {
		for _, condition := range group.AllOf {
			for _, route := range condition.Groups {
				routes[route] = true
			}
		}
	}
	if len(routes) == 0 {
		return nil
	}
	var configured []string
	if err := tx.Model(&SubsiteGroupConfig{}).Where("subsite_id = ?", siteID).Pluck("route", &configured).Error; err != nil {
		return err
	}
	for _, route := range configured {
		delete(routes, route)
	}
	if len(routes) != 0 {
		return ErrSubsiteInvalid
	}
	return nil
}

func (target SubsiteAnnouncementTargeting) matches(quota int64, groups map[string]bool) bool {
	if target.normalize() != nil {
		return false
	}
	if len(target.AnyOf) == 0 {
		return true
	}
	for _, group := range target.AnyOf {
		all := true
		for _, condition := range group.AllOf {
			matched := false
			if condition.Type == "subscription" {
				for _, route := range condition.Groups {
					matched = matched || groups[route]
				}
			} else {
				switch condition.Operator {
				case "gt":
					matched = quota > condition.Value
				case "gte":
					matched = quota >= condition.Value
				case "lt":
					matched = quota < condition.Value
				case "lte":
					matched = quota <= condition.Value
				case "eq":
					matched = quota == condition.Value
				}
			}
			all = all && matched
		}
		if all {
			return true
		}
	}
	return false
}

// Every user-facing operation uses this single evaluator. Tenant identity and
// user status are read from the database, never a client-provided scope or quota.
func visibleSubsiteAnnouncementsForUser(tx *gorm.DB, siteID, userID, announcementID int, now time.Time, writing bool) ([]SubsiteUserAnnouncement, error) {
	rows := []SubsiteUserAnnouncement{}
	if siteID <= 0 || userID <= 0 {
		return nil, ErrSubsiteForbidden
	}
	siteQuery, userQuery, query := tx, tx, tx
	if writing {
		siteQuery = lockForUpdate(tx)
		userQuery = lockForUpdate(tx)
		query = lockForUpdate(query)
	}
	var site Subsite
	if err := siteQuery.Where("id = ? AND status = ?", siteID, SubsiteActive).First(&site).Error; err != nil {
		return nil, ErrSubsiteInactive
	}
	var user User
	if err := userQuery.Where("id = ? AND subsite_id = ? AND status = ?", userID, siteID, common.UserStatusEnabled).First(&user).Error; err != nil {
		return nil, ErrSubsiteForbidden
	}
	var candidates []SubsiteAnnouncement
	query = query.Where("subsite_id = ? AND status = ?", siteID, "active").Where("starts_at IS NULL OR starts_at <= ?", now).Where("ends_at IS NULL OR ends_at > ?", now)
	if announcementID > 0 {
		query = query.Where("id = ?", announcementID)
	}
	if err := query.Order("id desc").Find(&candidates).Error; err != nil {
		return nil, err
	}
	groups := map[string]bool{}
	if slices.ContainsFunc(candidates, func(row SubsiteAnnouncement) bool { return row.Targeting.needsSubscriptions() }) {
		byUser, err := activeSubsiteAnnouncementGroups(tx, []int{userID}, now)
		if err != nil {
			return nil, err
		}
		groups = byUser[userID]
	}
	var reads []SubsiteAnnouncementRead
	if err := tx.Where("subsite_id = ? AND user_id = ?", siteID, userID).Find(&reads).Error; err != nil {
		return nil, err
	}
	readMap := map[int]time.Time{}
	for _, read := range reads {
		readMap[read.AnnouncementID] = read.ReadAt
	}
	for _, row := range candidates {
		if !row.Targeting.matches(int64(user.Quota), groups) {
			continue
		}
		item := SubsiteUserAnnouncement{ID: row.ID, Revision: row.Revision, Title: row.Title, Content: row.Content, NotifyMode: row.NotifyMode, StartsAt: row.StartsAt, EndsAt: row.EndsAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
		if readAt, ok := readMap[row.ID]; ok {
			item.ReadAt = &readAt
		}
		rows = append(rows, item)
	}
	return rows, nil
}

func ListSubsiteUserAnnouncements(ctx context.Context, siteID, userID int, now time.Time) ([]SubsiteUserAnnouncement, error) {
	var rows []SubsiteUserAnnouncement
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		rows, err = visibleSubsiteAnnouncementsForUser(tx, siteID, userID, 0, now, false)
		return err
	})
	slices.SortStableFunc(rows, func(a, b SubsiteUserAnnouncement) int {
		if (a.ReadAt == nil) != (b.ReadAt == nil) {
			if a.ReadAt == nil {
				return -1
			}
			return 1
		}
		return 0
	})
	return rows, err
}

func GetSubsiteUserAnnouncement(ctx context.Context, siteID, userID, id int, now time.Time) (*SubsiteUserAnnouncement, error) {
	var rows []SubsiteUserAnnouncement
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		rows, err = visibleSubsiteAnnouncementsForUser(tx, siteID, userID, id, now, false)
		return err
	})
	if err != nil {
		return nil, err
	}
	if id <= 0 || len(rows) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &rows[0], nil
}

func MarkSubsiteAnnouncementRead(ctx context.Context, siteID, userID, id int, now time.Time) (*SubsiteAnnouncementRead, error) {
	if id <= 0 {
		return nil, ErrSubsiteInvalid
	}
	var read SubsiteAnnouncementRead
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		rows, err := visibleSubsiteAnnouncementsForUser(tx, siteID, userID, id, now, true)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return gorm.ErrRecordNotFound
		}
		read = SubsiteAnnouncementRead{SubsiteID: siteID, UserID: userID, AnnouncementID: id, ReadAt: now.UTC()}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "subsite_id"}, {Name: "user_id"}, {Name: "announcement_id"}}, DoNothing: true}).Create(&read).Error; err != nil {
			return err
		}
		return tx.Where("subsite_id = ? AND user_id = ? AND announcement_id = ?", siteID, userID, id).First(&read).Error
	})
	return &read, err
}

func activeSubsiteAnnouncementGroups(tx *gorm.DB, userIDs []int, now time.Time) (map[int]map[string]bool, error) {
	groups := map[int]map[string]bool{}
	if len(userIDs) == 0 {
		return groups, nil
	}
	var subscriptions []struct {
		UserId       int
		GroupName    string
		UpgradeGroup string
	}
	if err := tx.Model(&UserSubscription{}).Select("user_id", "group_name", "upgrade_group").Where("user_id IN ? AND status = ? AND start_time <= ? AND end_time > ?", userIDs, "active", now.Unix(), now.Unix()).Find(&subscriptions).Error; err != nil {
		return nil, err
	}
	for _, subscription := range subscriptions {
		route := strings.TrimSpace(subscription.GroupName)
		// Older instances predate the route snapshot field. Their explicit
		// upgrade route is the only established legacy group identity.
		if route == "" {
			route = strings.TrimSpace(subscription.UpgradeGroup)
		}
		if route != "" {
			if groups[subscription.UserId] == nil {
				groups[subscription.UserId] = map[string]bool{}
			}
			groups[subscription.UserId][route] = true
		}
	}
	return groups, nil
}

func ListSubsiteAnnouncementReadStatus(ctx context.Context, siteID, actorID, announcementID, offset, limit int, search string, now time.Time) ([]SubsiteAnnouncementReadStatus, int64, error) {
	rows := []SubsiteAnnouncementReadStatus{}
	var total int64
	search, err := subsitePlainContent(search, 200, true)
	if err != nil || announcementID <= 0 {
		return nil, 0, ErrSubsiteInvalid
	}
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		site, err := requireSubsiteActor(tx, siteID, actorID, false, false)
		if err != nil {
			return err
		}
		var announcement SubsiteAnnouncement
		if err := tx.Where("id = ? AND subsite_id = ?", announcementID, siteID).First(&announcement).Error; err != nil {
			return err
		}
		query := tx.Model(&User{}).Where("subsite_id = ?", siteID)
		if search != "" {
			if userID, err := strconv.Atoi(search); err == nil && userID > 0 {
				query = query.Where("id = ?", userID)
			} else {
				query = query.Where("username LIKE ?", "%"+search+"%")
			}
		}
		if err := query.Count(&total).Error; err != nil {
			return err
		}
		var users []User
		if err := query.Select("id", "username", "quota", "status").Order("id desc").Offset(max(offset, 0)).Limit(min(max(limit, 1), 100)).Find(&users).Error; err != nil {
			return err
		}
		userIDs := make([]int, 0, len(users))
		for _, user := range users {
			userIDs = append(userIDs, user.Id)
		}
		groups := map[int]map[string]bool{}
		if announcement.Targeting.needsSubscriptions() {
			groups, err = activeSubsiteAnnouncementGroups(tx, userIDs, now)
			if err != nil {
				return err
			}
		}
		readMap := map[int]time.Time{}
		if len(userIDs) != 0 {
			var reads []SubsiteAnnouncementRead
			if err := tx.Where("subsite_id = ? AND announcement_id = ? AND user_id IN ?", siteID, announcementID, userIDs).Find(&reads).Error; err != nil {
				return err
			}
			for _, read := range reads {
				readMap[read.UserID] = read.ReadAt
			}
		}
		active := site.Status == SubsiteActive && announcement.Status == "active" && (announcement.StartsAt == nil || !now.Before(*announcement.StartsAt)) && (announcement.EndsAt == nil || now.Before(*announcement.EndsAt))
		for _, user := range users {
			row := SubsiteAnnouncementReadStatus{UserID: user.Id, Username: user.Username, Quota: int64(user.Quota), Eligible: active && user.Status == common.UserStatusEnabled && announcement.Targeting.matches(int64(user.Quota), groups[user.Id])}
			if readAt, ok := readMap[user.Id]; ok {
				row.ReadAt = &readAt
			}
			rows = append(rows, row)
		}
		return nil
	})
	return rows, total, err
}
