package model

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func groupNotificationTestDB(t *testing.T) {
	t.Helper()
	previous := DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&GroupNotificationPreference{}, &GroupNotificationSubscription{}, &GroupNotificationEvent{}, &GroupNotificationDelivery{}))
	DB = db
	t.Cleanup(func() { DB = previous; _ = sqlDB.Close() })
}

func watchedGroup(t *testing.T, userID int) GroupNotificationSubscription {
	t.Helper()
	require.NoError(t, SetGroupNotificationSubscription(context.Background(), userID, "public/group", true, 100))
	var sub GroupNotificationSubscription
	require.NoError(t, DB.Where("user_id = ?", userID).First(&sub).Error)
	return sub
}

func observeWatched(t *testing.T, sub GroupNotificationSubscription, fingerprint, availability string, pref GroupNotificationPreference, now int64) GroupNotificationSubscription {
	t.Helper()
	require.NoError(t, ObserveGroupNotification(context.Background(), sub, fingerprint, availability, now))
	require.NoError(t, DB.First(&sub, sub.ID).Error)
	return sub
}

func TestGroupNotificationObservationIsAtomicAndDeduplicated(t *testing.T) {
	groupNotificationTestDB(t)
	ctx := context.Background()
	pref := DefaultGroupNotificationPreference(10)
	pref.Bark = true
	_, err := SaveGroupNotificationPreference(context.Background(), 10, map[string]any{"bark": true}, 99)
	require.NoError(t, err)
	sub := watchedGroup(t, 10)
	sub = observeWatched(t, sub, "price-a", "available", pref, 100)
	var count int64
	require.NoError(t, DB.Model(&GroupNotificationEvent{}).Count(&count).Error)
	require.Zero(t, count, "first observation establishes baseline")
	var workers sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			results <- ObserveGroupNotification(ctx, sub, "price-b", "unavailable", 101)
		}()
	}
	workers.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	require.NoError(t, DB.Model(&GroupNotificationEvent{}).Count(&count).Error)
	require.EqualValues(t, 2, count, "one event per changed category")
	require.NoError(t, DB.Model(&GroupNotificationDelivery{}).Count(&count).Error)
	require.EqualValues(t, 4, count, "one delivery per event and transport")
	require.NoError(t, DB.First(&sub, sub.ID).Error)
	sub = observeWatched(t, sub, "price-b", "unknown", pref, 102)
	require.Equal(t, "unavailable", sub.Availability)
	sub = observeWatched(t, sub, "price-b", "available", pref, 103)
	require.NoError(t, DB.Model(&GroupNotificationEvent{}).Where("kind = ?", "recovered").Count(&count).Error)
	require.EqualValues(t, 1, count)
}

func TestGroupNotificationPreferencesCancelAllDisabledKindsWithoutReplay(t *testing.T) {
	groupNotificationTestDB(t)
	ctx := context.Background()
	pref := DefaultGroupNotificationPreference(10)
	pref.Bark = true
	_, err := SaveGroupNotificationPreference(context.Background(), 10, map[string]any{"bark": true}, 99)
	require.NoError(t, err)
	sub := observeWatched(t, watchedGroup(t, 10), "a", "available", pref, 100)
	sub = observeWatched(t, sub, "b", "unavailable", pref, 101)
	saved, err := SaveGroupNotificationPreference(ctx, 10, map[string]any{"price_changes": false, "availability": false, "bark": true}, 102)
	require.NoError(t, err)
	require.False(t, saved.PriceChanges)
	require.False(t, saved.Availability)
	var pending int64
	require.NoError(t, DB.Model(&GroupNotificationDelivery{}).Where("state = ?", "pending").Count(&pending).Error)
	require.Zero(t, pending)
	sub = observeWatched(t, sub, "c", "available", saved, 103)
	saved, err = SaveGroupNotificationPreference(ctx, 10, map[string]any{"price_changes": true, "availability": true}, 104)
	require.NoError(t, err)
	observeWatched(t, sub, "c", "available", saved, 105)
	require.NoError(t, DB.Model(&GroupNotificationDelivery{}).Where("state = ?", "pending").Count(&pending).Error)
	require.Zero(t, pending, "turning on preferences must not resurrect old events")
}

func TestGroupNotificationUnsubscribeGenerationAndBaseline(t *testing.T) {
	groupNotificationTestDB(t)
	ctx := context.Background()
	sub := watchedGroup(t, 10)
	require.NoError(t, InitializeGroupNotificationBaseline(ctx, 10, sub.Group, "a", "available", 100))
	require.NoError(t, DB.First(&sub, sub.ID).Error)
	require.NoError(t, SetGroupNotificationSubscription(ctx, 10, sub.Group, true, 101))
	require.NoError(t, InitializeGroupNotificationBaseline(ctx, 10, sub.Group, "should-not-consume", "unavailable", 101))
	require.NoError(t, DB.First(&sub, sub.ID).Error)
	require.Equal(t, "a", sub.PriceFingerprint)
	sub = observeWatched(t, sub, "b", "unavailable", DefaultGroupNotificationPreference(10), 102)
	require.NoError(t, SetGroupNotificationSubscription(ctx, 10, sub.Group, false, 103))
	var count int64
	require.NoError(t, DB.Model(&GroupNotificationDelivery{}).Where("state = ?", "pending").Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, SetGroupNotificationSubscription(ctx, 10, sub.Group, true, 104))
	require.NoError(t, DB.First(&sub, sub.ID).Error)
	require.EqualValues(t, 2, sub.Generation)
	require.False(t, sub.Initialized)
	observeWatched(t, sub, "c", "available", DefaultGroupNotificationPreference(10), 105)
	require.NoError(t, DB.Model(&GroupNotificationEvent{}).Count(&count).Error)
	require.EqualValues(t, 2, count, "fresh generation establishes a new baseline")
}

func TestGroupNotificationClaimsAndRetentionPreservePending(t *testing.T) {
	groupNotificationTestDB(t)
	ctx := context.Background()
	event := GroupNotificationEvent{EventKey: "event", UserID: 10, CreatedAt: 1}
	require.NoError(t, DB.Create(&event).Error)
	delivery := GroupNotificationDelivery{EventID: event.ID, UserID: 10, Channel: "email", State: "pending", CreatedAt: 1, UpdatedAt: 1}
	require.NoError(t, DB.Create(&delivery).Error)
	claimed, err := ClaimGroupNotificationDelivery(ctx, delivery.ID, "first", 10)
	require.NoError(t, err)
	require.True(t, claimed)
	claimed, err = ClaimGroupNotificationDelivery(ctx, delivery.ID, "second", 10)
	require.NoError(t, err)
	require.False(t, claimed)
	require.ErrorIs(t, FinishGroupNotificationDelivery(ctx, delivery.ID, "second", "sent", "", 11), ErrGroupNotificationClaimChanged)
	require.NoError(t, DB.First(&delivery, delivery.ID).Error)
	require.Equal(t, "sending", delivery.State)
	require.NoError(t, PruneGroupNotificationHistory(ctx, 100))
	require.NoError(t, DB.First(&delivery, delivery.ID).Error)
	require.NoError(t, FinishGroupNotificationDelivery(ctx, delivery.ID, "first", "unknown", "DELIVERY_UNCERTAIN", 12))
	require.ErrorIs(t, FinishGroupNotificationDelivery(ctx, delivery.ID, "first", "sent", "", 13), ErrGroupNotificationClaimChanged, "a settled uncertain result is never rewritten")
	require.NoError(t, PruneGroupNotificationHistory(ctx, 100))
	var count int64
	require.NoError(t, DB.Model(&GroupNotificationEvent{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestGroupNotificationActivationBaselineIsAtomicAndGenerationScoped(t *testing.T) {
	groupNotificationTestDB(t)
	ctx := context.Background()
	fixtureErr := errors.New("initial baseline rejected")
	const callback = "fixture:group-notification-baseline"
	require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		changes, ok := tx.Statement.Dest.(map[string]any)
		if ok && tx.Statement.Table == "group_notification_subscriptions" && changes["initialized"] == true {
			tx.AddError(fixtureErr)
		}
	}))
	require.ErrorIs(t, ActivateGroupNotificationSubscription(ctx, 10, "public/group", "a", "unavailable", 100), fixtureErr)
	require.NoError(t, DB.Callback().Update().Remove(callback))
	var count int64
	require.NoError(t, DB.Model(&GroupNotificationSubscription{}).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, ActivateGroupNotificationSubscription(ctx, 10, "public/group", "a", "unavailable", 101))
	var old GroupNotificationSubscription
	require.NoError(t, DB.First(&old).Error)
	require.NoError(t, SetGroupNotificationSubscription(ctx, 10, old.Group, false, 102))
	require.NoError(t, ActivateGroupNotificationSubscription(ctx, 10, old.Group, "b", "unknown", 103))
	var current GroupNotificationSubscription
	require.NoError(t, DB.First(&current, old.ID).Error)
	require.Empty(t, current.Availability, "new unknown baseline does not inherit an earlier outage")
	require.NoError(t, DeactivateObservedGroupNotificationSubscription(ctx, old, 104))
	require.NoError(t, DB.First(&current, current.ID).Error)
	require.True(t, current.Active)
	require.EqualValues(t, 2, current.Generation)
	require.NoError(t, ObserveGroupNotification(ctx, current, "b", "available", 105))
	require.NoError(t, DB.Model(&GroupNotificationEvent{}).Count(&count).Error)
	require.Zero(t, count, "new watch never observed an outage")
}

func TestGroupNotificationEnqueueUsesCommittedPreferencesWithoutExistingRow(t *testing.T) {
	groupNotificationTestDB(t)
	ctx := context.Background()
	require.NoError(t, ActivateGroupNotificationSubscription(ctx, 10, "public/group", "a", "available", 100))
	var sub GroupNotificationSubscription
	require.NoError(t, DB.First(&sub).Error)
	stale, err := GetGroupNotificationPreference(DB, 10)
	require.NoError(t, err)
	require.True(t, stale.PriceChanges)
	_, err = SaveGroupNotificationPreference(ctx, 10, map[string]any{"price_changes": false}, 101)
	require.NoError(t, err)
	require.NoError(t, ObserveGroupNotification(ctx, sub, "b", "available", 102))
	_, err = SaveGroupNotificationPreference(ctx, 10, map[string]any{"price_changes": true}, 103)
	require.NoError(t, err)
	var count int64
	require.NoError(t, DB.Model(&GroupNotificationDelivery{}).Count(&count).Error)
	require.Zero(t, count)
}
