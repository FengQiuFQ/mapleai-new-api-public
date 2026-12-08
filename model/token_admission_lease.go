package model

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"reflect"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const tokenAdmissionLeaseTTL = 60 * time.Second
const tokenAdmissionOperationTimeout = 2 * time.Second

type TokenAdmissionReservation struct {
	Context context.Context
	release func()
}

func (reservation *TokenAdmissionReservation) Release() {
	if reservation != nil && reservation.release != nil {
		reservation.release()
	}
}

func tokenAdmissionSameAuthority(a, b *Token) bool {
	return a.Id == b.Id && a.UserId == b.UserId && a.SubsiteID == b.SubsiteID && a.TeamID == b.TeamID && a.KeyHash == b.KeyHash && a.CredentialVersion == b.CredentialVersion && a.Status == b.Status && a.ExpiredTime == b.ExpiredTime && a.UnlimitedQuota == b.UnlimitedQuota && a.Group == b.Group && a.AutoGroups == b.AutoGroups && a.CrossGroupRetry == b.CrossGroupRetry && a.ModelLimitsEnabled == b.ModelLimitsEnabled && a.ModelLimits == b.ModelLimits && reflect.DeepEqual(a.AllowIps, b.AllowIps) && a.Admission == b.Admission
}

// AcquireTokenAdmission returns only after this exact attempt owns capacity and
// passed a fresh authorization check. Release remains the handler's ownership;
// cancellation aborts a waiter; admitted turns retain capacity until release.
func AcquireTokenAdmission(ctx context.Context, snapshot *Token, revalidate func(context.Context) error) (*TokenAdmissionReservation, error) {
	if snapshot == nil || snapshot.Id <= 0 {
		return nil, ErrTokenAdmissionChanged
	}
	policy := snapshot.Admission
	if err := NormalizeTokenAdmissionPolicy(&policy); err != nil {
		return nil, err
	}
	if policy.ConcurrencyLimit == 0 && policy.RequestsPerMinute == 0 && policy.Quota5h == 0 && policy.Quota1d == 0 && policy.Quota7d == 0 {
		return &TokenAdmissionReservation{Context: ctx}, nil
	}
	ctx, releaseOperation, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return nil, err
	}
	defer releaseOperation()
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	attempt := hex.EncodeToString(raw)
	started := time.Now()
	deadline := started.Add(time.Duration(policy.QueueTimeoutSeconds) * time.Second)
	if policy.QueueMaxWaiting == 0 {
		deadline = started.Add(tokenAdmissionOperationTimeout)
	}
	entered := false
	delay := 75 * time.Millisecond
	for {
		if err := ctx.Err(); err != nil {
			tokenAdmissionAbort(snapshot.Id, attempt)
			return nil, err
		}
		if revalidate != nil {
			if err := revalidate(ctx); err != nil {
				tokenAdmissionAbort(snapshot.Id, attempt)
				return nil, err
			}
		}
		opCtx, cancel := context.WithTimeout(ctx, tokenAdmissionOperationTimeout)
		acquired, err := tokenAdmissionAdvance(opCtx, snapshot, attempt, entered)
		cancel()
		if err != nil {
			tokenAdmissionAbort(snapshot.Id, attempt)
			return nil, err
		}
		if acquired {
			if err := ctx.Err(); err != nil {
				tokenAdmissionAbort(snapshot.Id, attempt)
				return nil, err
			}
			if revalidate != nil {
				if err := revalidate(ctx); err != nil {
					tokenAdmissionAbort(snapshot.Id, attempt)
					return nil, err
				}
			}
			reservation, err := tokenAdmissionKeepLease(ctx, snapshot.Id, attempt, policy.ConcurrencyLimit > 0)
			if err != nil {
				tokenAdmissionAbort(snapshot.Id, attempt)
			}
			return reservation, err
		}
		entered = true
		remaining := time.Until(deadline)
		if remaining <= 0 {
			tokenAdmissionAbort(snapshot.Id, attempt)
			return nil, ErrTokenAdmissionTimeout
		}
		timer := time.NewTimer(min(delay, remaining))
		select {
		case <-ctx.Done():
			timer.Stop()
			tokenAdmissionAbort(snapshot.Id, attempt)
			return nil, ctx.Err()
		case <-timer.C:
		}
		delay = min(delay*3/2, 500*time.Millisecond)
	}
}

func tokenAdmissionAdvance(ctx context.Context, snapshot *Token, attempt string, entered bool) (bool, error) {
	acquired := false
	err := tokenAdmissionDB(ctx).Transaction(func(tx *gorm.DB) error {
		var current Token
		if err := lockForUpdate(tx).First(&current, snapshot.Id).Error; err != nil {
			return err
		}
		now, err := tokenAdmissionNowTx(tx)
		if err != nil {
			return err
		}
		if !tokenAdmissionSameAuthority(snapshot, &current) || current.Status != common.TokenStatusEnabled || current.ExpiredTime != -1 && current.ExpiredTime < now/1000 || !current.UnlimitedQuota && current.RemainQuota <= 0 {
			return ErrTokenAdmissionChanged
		}
		policy := current.Admission
		if err := tokenAdmissionCheckBudget(tx, current.Id, policy, now); err != nil {
			return err
		}
		if policy.ConcurrencyLimit == 0 {
			acquired = true
			if policy.RequestsPerMinute > 0 {
				return tx.Create(&TokenAdmissionRequest{AttemptID: attempt, TokenID: current.Id, CreatedAt: now}).Error
			}
			return nil
		}
		var lease TokenAdmissionLease
		if entered {
			if err := tx.Where("attempt_id = ? AND token_id = ?", attempt, current.Id).First(&lease).Error; err != nil {
				return ErrTokenAdmissionLost
			}
			if lease.State != "waiting" || lease.ExpiresAt <= now || lease.DeadlineAt <= now {
				return ErrTokenAdmissionTimeout
			}
		} else {
			lease = TokenAdmissionLease{AttemptID: attempt, TokenID: current.Id, State: "waiting", CreatedAt: now, ExpiresAt: now + int64(policy.QueueTimeoutSeconds)*1000, DeadlineAt: now + int64(policy.QueueTimeoutSeconds)*1000}
		}
		var active, ahead int64
		if err := tx.Model(&TokenAdmissionLease{}).Where("token_id = ? AND state = ? AND expires_at > ?", current.Id, "active", now).Count(&active).Error; err != nil {
			return err
		}
		queue := tx.Model(&TokenAdmissionLease{}).Where("token_id = ? AND state = ? AND expires_at > ?", current.Id, "waiting", now)
		if entered {
			queue = queue.Where("created_at < ? OR (created_at = ? AND attempt_id < ?)", lease.CreatedAt, lease.CreatedAt, attempt)
		}
		if err := queue.Count(&ahead).Error; err != nil {
			return err
		}
		if active < int64(policy.ConcurrencyLimit) && ahead == 0 {
			if err := tokenAdmissionCheckBudget(tx, current.Id, policy, now); err != nil {
				return err
			}
			if entered {
				if err := tx.Model(&lease).Updates(map[string]any{"state": "active", "expires_at": now + tokenAdmissionLeaseTTL.Milliseconds()}).Error; err != nil {
					return err
				}
			} else {
				lease.State, lease.ExpiresAt = "active", now+tokenAdmissionLeaseTTL.Milliseconds()
				if err := tx.Create(&lease).Error; err != nil {
					return err
				}
			}
			if policy.RequestsPerMinute > 0 {
				if err := tx.Create(&TokenAdmissionRequest{AttemptID: attempt, TokenID: current.Id, CreatedAt: now}).Error; err != nil {
					return err
				}
			}
			acquired = true
			return nil
		}
		if policy.QueueMaxWaiting == 0 {
			return ErrTokenAdmissionBusy
		}
		if !entered {
			if ahead >= int64(policy.QueueMaxWaiting) {
				return ErrTokenAdmissionQueueFull
			}
			return tx.Create(&lease).Error
		}
		return nil
	})
	return acquired, err
}

func tokenAdmissionAbort(tokenID int, attempt string) {
	ctx, cancel := context.WithTimeout(context.Background(), tokenAdmissionOperationTimeout)
	defer cancel()
	// Upserting a tombstone also fences an unknown initial ENTER commit: a late
	// admission insert collides instead of resurrecting an abandoned attempt.
	now, err := tokenAdmissionNowTx(tokenAdmissionDB(ctx))
	if err != nil {
		return
	}
	row := TokenAdmissionLease{AttemptID: attempt, TokenID: tokenID, State: "aborted", CreatedAt: now, ExpiresAt: now + tokenAdmissionLeaseTTL.Milliseconds(), DeadlineAt: now}
	_ = tokenAdmissionDB(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "attempt_id"}}, DoUpdates: clause.Assignments(map[string]any{"state": "aborted", "expires_at": row.ExpiresAt})}).Create(&row).Error
}

func tokenAdmissionKeepLease(parent context.Context, tokenID int, attempt string, enforced bool) (*TokenAdmissionReservation, error) {
	if !enforced {
		return &TokenAdmissionReservation{Context: parent}, nil
	}
	ctx, cancelRequest := context.WithCancel(parent)
	leaseCtx, stopLease := context.WithCancel(context.WithoutCancel(parent))
	done := make(chan struct{})
	var once sync.Once
	reservation := &TokenAdmissionReservation{Context: ctx}
	reservation.release = func() {
		once.Do(func() {
			stopLease()
			cancelRequest()
			<-done
		})
	}
	if err := common.GoWithMaintenance(leaseCtx, func() {
		defer close(done)
		defer tokenAdmissionAbort(tokenID, attempt)
		timer := time.NewTicker(15 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-leaseCtx.Done():
				return
			case <-timer.C:
				opCtx, stop := context.WithTimeout(leaseCtx, tokenAdmissionOperationTimeout)
				now, err := tokenAdmissionNowTx(tokenAdmissionDB(opCtx))
				if err != nil {
					stop()
					cancelRequest()
					<-leaseCtx.Done()
					return
				}
				result := tokenAdmissionDB(opCtx).Model(&TokenAdmissionLease{}).Where("token_id = ? AND attempt_id = ? AND state = ? AND expires_at > ?", tokenID, attempt, "active", now).Update("expires_at", now+tokenAdmissionLeaseTTL.Milliseconds())
				stop()
				if result.Error != nil || result.RowsAffected != 1 {
					cancelRequest()
					<-leaseCtx.Done()
					return
				}
			}
		}
	}); err != nil {
		stopLease()
		cancelRequest()
		return nil, err
	}
	return reservation, nil
}

// PruneTokenAdmissionState removes expired ephemeral rows; durable charge
// receipts intentionally survive so a delayed replay cannot charge twice.
func PruneTokenAdmissionState(ctx context.Context) error {
	now, err := tokenAdmissionNowTx(tokenAdmissionDB(ctx))
	if err != nil {
		return err
	}
	return tokenAdmissionDB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("expires_at < ?", now-600000).Delete(&TokenAdmissionLease{}).Error; err != nil {
			return err
		}
		return tx.Where("created_at < ?", now-60000).Delete(&TokenAdmissionRequest{}).Error
	})
}

func IsTokenAdmissionLimit(err error) bool {
	return errors.Is(err, ErrTokenAdmissionBusy) || errors.Is(err, ErrTokenAdmissionQueueFull) || errors.Is(err, ErrTokenAdmissionTimeout) || errors.Is(err, ErrTokenAdmissionRate) || errors.Is(err, ErrTokenAdmissionQuota)
}
