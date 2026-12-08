package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestGroupNotificationSubsitePricesHealthLabelsAndRevocation(t *testing.T) {
	_, _ = groupNotificationServiceFixture(t)
	db := model.DB
	for _, entity := range []any{&model.GroupNotificationDelivery{}, &model.GroupNotificationEvent{}, &model.GroupNotificationSubscription{}} {
		require.NoError(t, db.Where("1 = 1").Delete(entity).Error)
	}
	require.NoError(t, db.AutoMigrate(model.SubsiteMigrationModels()...))
	require.NoError(t, db.Create(&model.SubsiteDistribution{Route: "default", Enabled: true, MinRateMultiplier: 1}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 71, Type: 1, Status: common.ChannelStatusEnabled, Key: "fixture", Group: "default"}).Error)
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "shared-notification-model", ChannelId: 71, Enabled: true}).Error)
	users := [2]model.User{}
	sites := [2]model.Subsite{}
	for i := range users {
		sites[i] = model.Subsite{OwnerUserID: 1000 + i, Status: model.SubsiteActive, SiteName: fmt.Sprintf("Site %d", i), MaxMarkupRatio: 10, Revision: 1}
		require.NoError(t, db.Create(&sites[i]).Error)
		users[i] = model.User{Username: fmt.Sprintf("tenant-watcher-%d", i), AffCode: fmt.Sprintf("tenant-watch-%d", i), Email: fmt.Sprintf("tenant-%d@example.test", i), Group: "default", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, SubsiteID: sites[i].ID}
		require.NoError(t, db.Create(&users[i]).Error)
		require.NoError(t, db.Create(&model.SubsiteGroupConfig{SubsiteID: sites[i].ID, Route: "default", Enabled: true, DisplayName: fmt.Sprintf("Tenant label %d", i), RateMultiplier: float64(i + 2)}).Error)
		baselineSuccesses := int64(0)
		if i == 0 {
			baselineSuccesses = 5
		}
		require.NoError(t, model.UpsertGroupNotificationHealthMetric(context.Background(), &model.GroupNotificationHealthMetric{SubsiteID: sites[i].ID, GroupName: "default", MinuteTs: 960, SourceID: "baseline", RequestCount: 5, SuccessCount: baselineSuccesses}))
		require.NoError(t, StartGroupNotificationSubscription(context.Background(), users[i], "default", 1000))
	}
	for _, sample := range []model.GroupNotificationHealthMetric{
		{SubsiteID: 0, GroupName: "default", MinuteTs: 1860, SourceID: "same-process", RequestCount: 100, SuccessCount: 100},
		{SubsiteID: sites[0].ID, GroupName: "default", MinuteTs: 1860, SourceID: "same-process", RequestCount: 5},
		{SubsiteID: sites[1].ID, GroupName: "default", MinuteTs: 1860, SourceID: "same-process", RequestCount: 5, SuccessCount: 5},
	} {
		require.NoError(t, model.UpsertGroupNotificationHealthMetric(context.Background(), &sample))
	}
	type observed struct {
		user        int
		kind, label string
	}
	var sends []observed
	sender := func(_ context.Context, user model.User, _ model.GroupNotificationDelivery, event model.GroupNotificationEvent, label string) error {
		sends = append(sends, observed{user.Id, event.Kind, label})
		return nil
	}
	require.NoError(t, RunGroupNotificationPass(context.Background(), 1901, sender))
	require.ElementsMatch(t, []observed{{users[0].Id, "unavailable", "Tenant label 0"}, {users[1].Id, "recovered", "Tenant label 1"}}, sends)
	sends = nil
	rate := model.SubsiteUserGroupRate{SubsiteID: sites[0].ID, UserID: users[0].Id, Route: "default", RateMultiplier: 4}
	require.NoError(t, db.Create(&rate).Error)
	require.NoError(t, RunGroupNotificationPass(context.Background(), 1902, sender))
	require.Equal(t, []observed{{users[0].Id, "price_changed", "Tenant label 0"}}, sends, "another site's users do not inherit a personal price change")
	sends = nil
	require.NoError(t, db.Model(&rate).Update("rate_multiplier", 5).Error)
	const callback = "fixture:revoke-tenant-group-before-transport"
	require.NoError(t, db.Callback().Update().After("gorm:update").Register(callback, func(tx *gorm.DB) {
		changes, ok := tx.Statement.Dest.(map[string]any)
		if ok && tx.Statement.Table == "group_notification_deliveries" && changes["state"] == "sending" {
			tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Model(&model.SubsiteGroupConfig{}).Where("subsite_id = ? AND route = ?", sites[0].ID, "default").Update("enabled", false).Error)
		}
	}))
	t.Cleanup(func() { db.Callback().Update().Remove(callback) })
	require.NoError(t, RunGroupNotificationPass(context.Background(), 1903, sender))
	require.Empty(t, sends, "worker must reauthorize the actual tenant immediately before transport")
	var deliveries []model.GroupNotificationDelivery
	require.NoError(t, db.Where("user_id = ?", users[0].Id).Order("id DESC").Find(&deliveries).Error)
	require.Equal(t, "cancelled", deliveries[0].State)
}
