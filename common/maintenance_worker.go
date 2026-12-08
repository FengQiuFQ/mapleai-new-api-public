package common

import (
	"context"
	"time"
)

// RunMaintenanceWorker returns only after its current pass has returned. The
// lease spans the complete pass, including work that ignores cancellation.
func RunMaintenanceWorker(ctx context.Context, interval time.Duration, immediate bool, run func(context.Context)) {
	if interval <= 0 {
		return
	}
	pass := func() {
		operation, release, err := EnterMaintenanceOperation(ctx)
		if err != nil {
			return
		}
		defer release()
		run(operation)
	}
	if immediate && ctx.Err() == nil {
		pass()
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pass()
		}
	}
}
