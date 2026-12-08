package model

import (
	"errors"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	SubscriptionDailyCalendar = "calendar"
	SubscriptionDailyAnchored = "anchored_24h"
)

var ErrSubscriptionRequestConflict = errors.New("subscription request conflicts with its durable receipt")
var ErrSubscriptionTokenQuota = errors.New("subscription token quota insufficient")

func normalizedSubscriptionDailyMode(mode string) string {
	if mode == SubscriptionDailyAnchored {
		return mode
	}
	return SubscriptionDailyCalendar
}

func normalizedSubscriptionTimezone(zone string) string {
	if strings.TrimSpace(zone) == "" {
		return "UTC"
	}
	return strings.TrimSpace(zone)
}

// ValidateSubscriptionWindowPolicy validates the independent concurrent limits.
// The existing total pool and its reset policy keep their original meaning.
func ValidateSubscriptionWindowPolicy(plan *SubscriptionPlan) error {
	if plan == nil {
		return errors.New("invalid subscription window policy")
	}
	plan.GroupName = strings.TrimSpace(plan.GroupName)
	if len(plan.GroupName) > 64 {
		return errors.New("subscription group is too long")
	}
	for _, limit := range []int64{plan.DailyLimit, plan.WeeklyLimit, plan.MonthlyLimit} {
		if limit < 0 || limit > int64(common.MaxWalletQuota) {
			return errors.New("subscription window limit is out of range")
		}
	}
	if plan.DailyResetMode != "" && plan.DailyResetMode != SubscriptionDailyCalendar && plan.DailyResetMode != SubscriptionDailyAnchored {
		return errors.New("invalid daily subscription reset mode")
	}
	plan.DailyResetMode = normalizedSubscriptionDailyMode(plan.DailyResetMode)
	plan.WindowTimezone = normalizedSubscriptionTimezone(plan.WindowTimezone)
	if len(plan.WindowTimezone) > 64 {
		return errors.New("invalid subscription window timezone")
	}
	_, err := time.LoadLocation(plan.WindowTimezone)
	return err
}

func subscriptionWindowLocation(sub *UserSubscription) *time.Location {
	location, err := time.LoadLocation(normalizedSubscriptionTimezone(sub.WindowTimezone))
	if err != nil {
		return time.UTC
	}
	return location
}

func subscriptionOneTimeDailyQuota(sub *UserSubscription) bool {
	start := time.Unix(sub.StartTime, 0).In(subscriptionWindowLocation(sub))
	return sub.EndTime > 0 && sub.EndTime <= start.AddDate(0, 0, 1).Unix()
}

func subscriptionDailyStart(sub *UserSubscription, now int64) int64 {
	if subscriptionOneTimeDailyQuota(sub) {
		return sub.StartTime
	}
	if sub.DailyResetMode == SubscriptionDailyAnchored {
		return sub.StartTime + max((now-sub.StartTime)/86400, 0)*86400
	}
	local := time.Unix(now, 0).In(subscriptionWindowLocation(sub))
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location()).Unix()
}

func subscriptionDailyNext(sub *UserSubscription) int64 {
	if sub.DailyWindowStart == 0 || subscriptionOneTimeDailyQuota(sub) {
		return 0
	}
	next := sub.DailyWindowStart + 86400
	if sub.DailyResetMode != SubscriptionDailyAnchored {
		local := time.Unix(sub.DailyWindowStart, 0).In(subscriptionWindowLocation(sub))
		next = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location()).AddDate(0, 0, 1).Unix()
	}
	if sub.EndTime > 0 && next >= sub.EndTime {
		return 0
	}
	return next
}

func subscriptionRollingNext(sub *UserSubscription, start, seconds int64) int64 {
	if start == 0 || sub.EndTime > 0 && start+seconds >= sub.EndTime {
		return 0
	}
	return start + seconds
}

// maintainSubscriptionWindows runs only on the caller's locked subscription.
// Weekly/monthly windows activate on first use and preserve that rolling anchor.
func maintainSubscriptionWindows(sub *UserSubscription, now int64, activate bool) {
	if sub == nil || now < sub.StartTime || sub.EndTime > 0 && now >= sub.EndTime {
		return
	}
	if sub.DailyLimit > 0 {
		if sub.DailyWindowStart == 0 && activate {
			sub.DailyWindowStart = subscriptionDailyStart(sub, now)
		} else if next := subscriptionDailyNext(sub); next > 0 && next <= now {
			sub.DailyWindowStart, sub.DailyUsed = subscriptionDailyStart(sub, now), 0
			sub.DailyGeneration++
		}
	}
	for _, window := range []struct {
		limit      int64
		start      *int64
		used       *int64
		span       int64
		generation *int64
	}{{sub.WeeklyLimit, &sub.WeeklyWindowStart, &sub.WeeklyUsed, 7 * 86400, &sub.WeeklyGeneration}, {sub.MonthlyLimit, &sub.MonthlyWindowStart, &sub.MonthlyUsed, 30 * 86400, &sub.MonthlyGeneration}} {
		if window.limit <= 0 {
			continue
		}
		if *window.start == 0 && activate {
			*window.start = now
		} else if next := subscriptionRollingNext(sub, *window.start, window.span); next > 0 && next <= now {
			*window.start += ((now - *window.start) / window.span) * window.span
			*window.used = 0
			*window.generation++
		}
	}
	sub.NextDailyResetAt = subscriptionDailyNext(sub)
	sub.NextWeeklyResetAt = subscriptionRollingNext(sub, sub.WeeklyWindowStart, 7*86400)
	sub.NextMonthlyResetAt = subscriptionRollingNext(sub, sub.MonthlyWindowStart, 30*86400)
}

func subscriptionRouteQuery(query *gorm.DB, group string) *gorm.DB {
	return query.Where("group_name = ? OR group_name = ?", "", group)
}

func HasActiveUserSubscriptionForGroup(userID int, group string) (bool, error) {
	if userID <= 0 {
		return false, errors.New("invalid userId")
	}
	var count int64
	err := subscriptionRouteQuery(DB.Model(&UserSubscription{}).Where("user_id = ? AND status = ? AND start_time <= ? AND end_time > ?", userID, "active", common.GetTimestamp(), common.GetTimestamp()), group).Count(&count).Error
	return count > 0, err
}

func UserActiveSubscriptionsAllowWalletOverflowForGroup(userID int, group string) (bool, error) {
	if userID <= 0 {
		return false, errors.New("invalid userId")
	}
	var count int64
	err := subscriptionRouteQuery(DB.Model(&UserSubscription{}).Where("user_id = ? AND status = ? AND start_time <= ? AND end_time > ? AND allow_wallet_overflow = ?", userID, "active", common.GetTimestamp(), common.GetTimestamp(), false), group).Count(&count).Error
	return count == 0, err
}

// ResetSubscriptionWindows keeps daily cadence while a manual weekly/monthly
// reset begins a fresh rolling window. Unselected counters are untouched.
func ResetSubscriptionWindows(id int, daily, weekly, monthly bool) error {
	if id <= 0 || !daily && !weekly && !monthly {
		return errors.New("select a subscription window to reset")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var sub UserSubscription
		if err := lockForUpdate(tx).First(&sub, id).Error; err != nil {
			return err
		}
		if sub.RefundHoldID != 0 {
			return errors.New("subscription has an active refund hold")
		}
		now := getDBTimestampTx(tx)
		if daily {
			sub.DailyUsed, sub.DailyWindowStart = 0, subscriptionDailyStart(&sub, now)
			sub.DailyGeneration++
		}
		if weekly {
			sub.WeeklyUsed, sub.WeeklyWindowStart = 0, now
			sub.WeeklyGeneration++
		}
		if monthly {
			sub.MonthlyUsed, sub.MonthlyWindowStart = 0, now
			sub.MonthlyGeneration++
		}
		return tx.Save(&sub).Error
	})
}

// ExtendUserSubscription preserves an active subscription's original cadence.
// Restarting an expired subscription creates fresh quota generations, so its
// old in-flight receipts cannot consume or refund the newly granted allowance.
func ExtendUserSubscription(id int, seconds int64) error {
	if id <= 0 || seconds <= 0 || seconds > 10*366*86400 {
		return errors.New("subscription extension is out of range")
	}
	var userID int
	var groupChanged bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		var sub UserSubscription
		if err := tx.First(&sub, id).Error; err != nil {
			return err
		}
		userID = sub.UserId
		var user User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).First(&sub, id).Error; err != nil {
			return err
		}
		if sub.RefundHoldID != 0 {
			return errors.New("subscription has an active refund hold")
		}
		if sub.Status != "active" && sub.Status != "expired" {
			return errors.New("only active or expired subscriptions can be extended")
		}
		now := getDBTimestampTx(tx)
		if sub.Status == "active" && sub.EndTime > now {
			sub.EndTime += seconds
		} else {
			sub.StartTime, sub.EndTime, sub.Status = now, now+seconds, "active"
			sub.AmountUsed, sub.DailyUsed, sub.WeeklyUsed, sub.MonthlyUsed = 0, 0, 0, 0
			sub.DailyWindowStart, sub.WeeklyWindowStart, sub.MonthlyWindowStart = 0, 0, 0
			sub.PoolGeneration++
			sub.DailyGeneration++
			sub.WeeklyGeneration++
			sub.MonthlyGeneration++
			plan, err := subscriptionResetPlanTx(tx, &sub)
			if err != nil {
				return err
			}
			sub.LastResetTime = now
			sub.NextResetTime = calcNextResetTime(time.Unix(now, 0), plan, sub.EndTime)
			if sub.UpgradeGroup != "" && user.Group != sub.UpgradeGroup {
				sub.PrevUserGroup = user.Group
				if err := tx.Model(&user).Update("group", sub.UpgradeGroup).Error; err != nil {
					return err
				}
				groupChanged = true
			}
		}
		return tx.Save(&sub).Error
	})
	if err == nil && groupChanged {
		refreshSubscriptionUserGroupCache(userID, "subscription extension")
	}
	return err
}
