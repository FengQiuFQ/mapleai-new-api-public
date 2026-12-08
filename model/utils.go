package model

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

const (
	BatchUpdateTypeUsedQuota = iota
	BatchUpdateTypeChannelUsedQuota
	BatchUpdateTypeRequestCount
	BatchUpdateTypeCount // if you add a new type, you need to add a new map and a new lock
)

var batchUpdateStores []map[int]int
var batchUpdateLocks []sync.Mutex

func init() {
	for range BatchUpdateTypeCount {
		batchUpdateStores = append(batchUpdateStores, make(map[int]int))
		batchUpdateLocks = append(batchUpdateLocks, sync.Mutex{})
	}
}

var batchUpdaterMu sync.Mutex
var batchUpdater *batchUpdaterRun

type batchUpdaterRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func InitBatchUpdater(ctx context.Context) {
	batchUpdaterMu.Lock()
	defer batchUpdaterMu.Unlock()
	if batchUpdater != nil {
		select {
		case <-batchUpdater.done:
		default:
			return
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	run := &batchUpdaterRun{cancel: cancel, done: make(chan struct{})}
	batchUpdater = run
	go func() {
		defer close(run.done)
		interval := time.Duration(common.BatchUpdateInterval) * time.Second
		if interval <= 0 {
			interval = time.Second
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := flushBatchUpdates(ctx); err != nil && ctx.Err() == nil {
					common.SysError(common.LogText("batch update failed: %v", err))
				}
			}
		}
	}()
}

// StopBatchUpdater waits for the cancelled tick before flushing with the
// caller's still-live shutdown context. Database closure follows a nil result.
func StopBatchUpdater(ctx context.Context) error {
	batchUpdaterMu.Lock()
	run := batchUpdater
	if run != nil {
		run.cancel()
	}
	batchUpdaterMu.Unlock()
	if run != nil {
		select {
		case <-run.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return flushBatchUpdates(ctx)
}

func addNewRecord(type_ int, id int, value int) {
	batchUpdateLocks[type_].Lock()
	defer batchUpdateLocks[type_].Unlock()
	old, ok := batchUpdateStores[type_][id]
	if !ok {
		batchUpdateStores[type_][id] = value
		return
	}

	sum := old + value
	if (value > 0 && sum < old) || (value < 0 && sum > old) {
		common.SysError(common.LogText("batch update overflow: type=%d id=%d old=%d value=%d", type_, id, old, value))
		if value > 0 {
			sum = math.MaxInt
		} else {
			sum = math.MinInt
		}
	}
	batchUpdateStores[type_][id] = sum
}

func batchUpdate() {
	if err := flushBatchUpdates(context.Background()); err != nil {
		common.SysError(common.LogText("batch update failed: %v", err))
	}
}

func RecordExist(err error) (bool, error) {
	if err == nil {
		return true, nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return false, err
}

func shouldUpdateRedis(fromDB bool, err error) bool {
	return common.RedisEnabled && fromDB && err == nil
}
