package model

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func announcementTarget(conditions ...SubsiteAnnouncementCondition) SubsiteAnnouncementTargeting {
	return SubsiteAnnouncementTargeting{AnyOf: []SubsiteAnnouncementConditionGroup{{AllOf: conditions}}}
}

func TestSubsiteAnnouncementTargetingBoundaries(t *testing.T) {
	for _, test := range []struct {
		operator string
		quota    int64
		match    bool
	}{{"gt", 11, true}, {"gt", 10, false}, {"gte", 10, true}, {"lt", 9, true}, {"lt", 10, false}, {"lte", 10, true}, {"eq", 10, true}, {"eq", 11, false}} {
		assert.Equal(t, test.match, announcementTarget(SubsiteAnnouncementCondition{Type: "balance", Operator: test.operator, Value: 10}).matches(test.quota, nil))
	}
	assert.True(t, SubsiteAnnouncementTargeting{}.matches(0, nil))
	assert.True(t, announcementTarget(SubsiteAnnouncementCondition{Type: "balance", Operator: "lt", Value: -1}).matches(-2, nil))
	for _, invalid := range []SubsiteAnnouncementTargeting{
		{AnyOf: []SubsiteAnnouncementConditionGroup{{}}},
		{AnyOf: make([]SubsiteAnnouncementConditionGroup, 51)},
		announcementTarget(SubsiteAnnouncementCondition{Type: "balance", Operator: "in"}),
		announcementTarget(SubsiteAnnouncementCondition{Type: "balance", Operator: "eq", Groups: []string{"gpt"}}),
		announcementTarget(SubsiteAnnouncementCondition{Type: "subscription", Operator: "in"}),
		announcementTarget(SubsiteAnnouncementCondition{Type: "subscription", Operator: "in", Groups: []string{"gpt", "gpt"}}),
		announcementTarget(SubsiteAnnouncementCondition{Type: "subscription", Operator: "in", Groups: []string{" "}}),
		announcementTarget(SubsiteAnnouncementCondition{Type: "subscription", Operator: "in", Groups: []string{"gpt"}, Value: 1}),
		announcementTarget(SubsiteAnnouncementCondition{Type: "other", Operator: "eq"}),
	} {
		assert.ErrorIs(t, invalid.normalize(), ErrSubsiteInvalid)
		assert.False(t, invalid.matches(0, map[string]bool{"gpt": true}))
	}
	var decoded SubsiteAnnouncementTargeting
	assert.Error(t, json.Unmarshal([]byte(`{"any_of":[{"all_of":[{"type":"balance","operator":"eq","value":0.5}]}]}`), &decoded), "quota API accepts integers only")
}

func TestSubsiteAnnouncementVisibilityDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := subsiteIdentityDatabase(t, dialect)
			require.NoError(t, db.AutoMigrate(&User{}, &Subsite{}, &SubsiteAuditLog{}, &SubsiteGroupConfig{}, &UserSubscription{}))
			for range 2 {
				require.NoError(t, db.AutoMigrate(SubsiteContentMigrationModels()...))
			}
			owner := User{Username: "target-owner", AffCode: "target-owner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
			require.NoError(t, db.Create(&owner).Error)
			site := Subsite{OwnerUserID: owner.Id, Status: SubsiteActive, SiteName: "Target", Revision: 1}
			require.NoError(t, db.Create(&site).Error)
			user := User{Username: "target-user", AffCode: "target-user", SubsiteID: site.ID, Quota: 100, Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
			require.NoError(t, db.Create(&user).Error)
			for _, route := range []string{"gpt", "claude", "legacy"} {
				require.NoError(t, db.Create(&SubsiteGroupConfig{SubsiteID: site.ID, Route: route, Enabled: true}).Error)
			}
			now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
			for _, sub := range []UserSubscription{
				{UserId: user.Id, GroupName: "gpt", UpgradeGroup: "claude", Status: "active", StartTime: now.Add(-time.Hour).Unix(), EndTime: now.Add(time.Hour).Unix()},
				{UserId: user.Id, GroupName: "claude", Status: "active", StartTime: now.Add(-time.Hour).Unix(), EndTime: now.Unix()},
				{UserId: user.Id, GroupName: "claude", Status: "active", StartTime: now.Add(time.Hour).Unix(), EndTime: now.Add(2 * time.Hour).Unix()},
				{UserId: user.Id, GroupName: "claude", Status: "cancelled", StartTime: now.Add(-time.Hour).Unix(), EndTime: now.Add(time.Hour).Unix()},
				{UserId: user.Id, UpgradeGroup: "legacy", Status: "active", StartTime: now.Add(-time.Hour).Unix(), EndTime: now.Add(time.Hour).Unix()},
			} {
				require.NoError(t, db.Create(&sub).Error)
			}
			ctx := t.Context()
			create := func(title string, target SubsiteAnnouncementTargeting) *SubsiteAnnouncement {
				row, err := SaveSubsiteAnnouncement(ctx, site.ID, owner.Id, 0, 0, SubsiteAnnouncement{Title: title, Content: "Plain <b>content</b>", Status: "active", NotifyMode: "popup", Targeting: target})
				require.NoError(t, err)
				return row
			}
			global := create("Everyone", SubsiteAnnouncementTargeting{})
			eligible := create("AND match", announcementTarget(SubsiteAnnouncementCondition{Type: "balance", Operator: "gte", Value: 100}, SubsiteAnnouncementCondition{Type: "subscription", Operator: "in", Groups: []string{"gpt"}}))
			ineligible := create("Expired and future ignored", announcementTarget(SubsiteAnnouncementCondition{Type: "subscription", Operator: "in", Groups: []string{"claude"}}))
			legacy := create("Legacy route", announcementTarget(SubsiteAnnouncementCondition{Type: "subscription", Operator: "in", Groups: []string{"legacy"}}))
			orTarget := announcementTarget(SubsiteAnnouncementCondition{Type: "balance", Operator: "lt", Value: 1})
			orTarget.AnyOf = append(orTarget.AnyOf, SubsiteAnnouncementConditionGroup{AllOf: []SubsiteAnnouncementCondition{{Type: "subscription", Operator: "in", Groups: []string{"gpt"}}}})
			orRow := create("OR match", orTarget)
			_, err := SaveSubsiteAnnouncement(ctx, site.ID, owner.Id, 0, 0, SubsiteAnnouncement{Title: "Foreign group", Content: "text", Status: "active", NotifyMode: "popup", Targeting: announcementTarget(SubsiteAnnouncementCondition{Type: "subscription", Operator: "in", Groups: []string{"foreign"}})})
			assert.ErrorIs(t, err, ErrSubsiteInvalid)
			public, err := ListVisibleSubsiteAnnouncements(ctx, site.ID, now)
			require.NoError(t, err)
			require.Len(t, public, 1)
			assert.Equal(t, global.ID, public[0].ID)
			rows, err := ListSubsiteUserAnnouncements(ctx, site.ID, user.Id, now)
			require.NoError(t, err)
			require.Len(t, rows, 4)
			assert.Equal(t, []int{orRow.ID, legacy.ID, eligible.ID, global.ID}, []int{rows[0].ID, rows[1].ID, rows[2].ID, rows[3].ID})
			var reads int64
			require.NoError(t, db.Model(&SubsiteAnnouncementRead{}).Count(&reads).Error)
			assert.Zero(t, reads, "GET never acknowledges a popup")
			read, err := MarkSubsiteAnnouncementRead(ctx, site.ID, user.Id, eligible.ID, now)
			require.NoError(t, err)
			again, err := MarkSubsiteAnnouncementRead(ctx, site.ID, user.Id, eligible.ID, now.Add(time.Minute))
			require.NoError(t, err)
			assert.Equal(t, read.ID, again.ID)
			assert.True(t, read.ReadAt.Equal(again.ReadAt), "retries preserve the first acknowledgement")
			report, total, err := ListSubsiteAnnouncementReadStatus(ctx, site.ID, owner.Id, eligible.ID, 0, 20, strconv.Itoa(user.Id), now)
			require.NoError(t, err)
			require.Len(t, report, 1)
			assert.EqualValues(t, 1, total)
			assert.True(t, report[0].Eligible)
			assert.EqualValues(t, 100, report[0].Quota)
			assert.NotNil(t, report[0].ReadAt)
			_, _, err = ListSubsiteAnnouncementReadStatus(ctx, site.ID, user.Id, eligible.ID, 0, 20, "", now)
			assert.ErrorIs(t, err, ErrSubsiteForbidden)
			eligible.Content = "Updated content"
			_, err = SaveSubsiteAnnouncement(ctx, site.ID, owner.Id, eligible.ID, eligible.Revision, *eligible)
			require.NoError(t, err)
			rows, err = ListSubsiteUserAnnouncements(ctx, site.ID, user.Id, now)
			require.NoError(t, err)
			assert.Equal(t, eligible.ID, rows[len(rows)-1].ID, "read rows follow unread rows")
			assert.NotNil(t, rows[len(rows)-1].ReadAt, "editing does not force another popup")
			_, err = GetSubsiteUserAnnouncement(ctx, site.ID, user.Id, ineligible.ID, now)
			assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
			_, err = MarkSubsiteAnnouncementRead(ctx, site.ID, user.Id, ineligible.ID, now)
			assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
			_, err = MarkSubsiteAnnouncementRead(ctx, site.ID, owner.Id, eligible.ID, now)
			assert.ErrorIs(t, err, ErrSubsiteForbidden, "a main-site owner is not a tenant user")
			require.NoError(t, db.Model(&user).Update("quota", 99).Error)
			report, total, err = ListSubsiteAnnouncementReadStatus(ctx, site.ID, owner.Id, eligible.ID, 0, 20, "target-user", now)
			require.NoError(t, err)
			require.Len(t, report, 1)
			assert.EqualValues(t, 1, total)
			assert.False(t, report[0].Eligible)
			assert.NotNil(t, report[0].ReadAt, "historical acknowledgement is preserved after eligibility changes")
			_, err = MarkSubsiteAnnouncementRead(ctx, site.ID, user.Id, eligible.ID, now)
			assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "ack rechecks the current balance")
			require.NoError(t, db.Model(&user).Updates(map[string]any{"quota": 100, "status": common.UserStatusDisabled}).Error)
			_, err = ListSubsiteUserAnnouncements(ctx, site.ID, user.Id, now)
			assert.ErrorIs(t, err, ErrSubsiteForbidden)
			require.NoError(t, db.Model(&user).Update("status", common.UserStatusEnabled).Error)
			require.NoError(t, db.Model(&site).Update("status", SubsiteSuspended).Error)
			_, err = MarkSubsiteAnnouncementRead(ctx, site.ID, user.Id, global.ID, now)
			assert.ErrorIs(t, err, ErrSubsiteInactive)
			require.NoError(t, db.Model(&site).Update("status", SubsiteActive).Error)
			var current SubsiteAnnouncement
			require.NoError(t, db.First(&current, eligible.ID).Error)
			require.NoError(t, BatchSubsiteAnnouncements(ctx, site.ID, owner.Id, []SubsiteContentVersion{{ID: current.ID, Revision: current.Revision}}, "delete"))
			require.NoError(t, db.Model(&SubsiteAnnouncementRead{}).Count(&reads).Error)
			assert.Zero(t, reads, "deletion removes only the associated read state")
		})
	}
}
