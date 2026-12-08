package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
)

var smallRequestRecorder atomic.Pointer[requestcapture.SmallRecorder]
var smallRequestRuntime struct {
	sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func GetSmallRequestRecorder() *requestcapture.SmallRecorder { return smallRequestRecorder.Load() }

// Database-backed small retention is independent from local-file capture's
// optional instance identity. Disabled is the initial configuration.
func StartSmallRequestCapture(ctx context.Context) error {
	smallRequestRuntime.Lock()
	defer smallRequestRuntime.Unlock()
	if smallRequestRuntime.done != nil {
		return errors.New("small request runtime is already started")
	}
	readCtx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return err
	}
	defer release()
	readCtx, stop := context.WithTimeout(readCtx, 5*time.Second)
	defer stop()
	cfg, err := GetCaptureSettings(readCtx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	recorder := requestcapture.NewSmallRecorderContext(ctx, &model.SmallRequestStore{DB: model.DB}, func(name string) bool {
		name = strings.ToLower(name)
		return name == "x-goog-api-key" || name == "api-key" || name == "x-api-key"
	}, common.EnterMaintenanceOperation)
	recorder.ApplyEnabled(cfg.SmallRequestEnabled)
	smallRequestRecorder.Store(recorder)
	done := make(chan struct{})
	smallRequestRuntime.cancel, smallRequestRuntime.done = cancel, done
	go func() {
		defer func() {
			recorder.Close()
			smallRequestRecorder.CompareAndSwap(recorder, nil)
			cancel()
			smallRequestRuntime.Lock()
			if smallRequestRuntime.done == done {
				smallRequestRuntime.cancel, smallRequestRuntime.done = nil, nil
			}
			close(done)
			smallRequestRuntime.Unlock()
		}()
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				func() {
					passCtx, release, err := common.EnterMaintenanceOperation(ctx)
					if err != nil {
						return
					}
					defer release()
					passCtx, stop := context.WithTimeout(passCtx, 2*time.Second)
					defer stop()
					if cfg, err := GetCaptureSettings(passCtx); err == nil {
						recorder.ApplyEnabled(cfg.SmallRequestEnabled)
					}
				}()
			}
		}
	}()
	return nil
}
func StopSmallRequestCapture(ctx context.Context) error {
	smallRequestRuntime.Lock()
	cancel, done := smallRequestRuntime.cancel, smallRequestRuntime.done
	smallRequestRuntime.Unlock()
	if done == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// This observation is supplied by the final accounting path, never inferred
// from a response body or a model estimator. It does not change settlement.
func ObserveSmallFinalUsage(ctx context.Context, usage requestcapture.SmallUsage) {
	if handle := requestcapture.SmallFromContext(ctx); handle != nil {
		handle.Usage(usage)
	}
}
