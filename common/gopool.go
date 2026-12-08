package common

import (
	"context"
	"math"

	"github.com/bytedance/gopkg/util/gopool"
)

var relayGoPool gopool.Pool

func init() {
	relayGoPool = gopool.NewPool("gopool.RelayPool", math.MaxInt32, gopool.NewConfig())
	relayGoPool.SetPanicHandler(func(ctx context.Context, i any) {
		if stopChan, ok := ctx.Value("stop_chan").(chan bool); ok {
			SafeSendBool(stopChan, true)
		}
		SysError(LogText("panic in gopool.RelayPool: %v", i))
	})
}

func RelayCtxGo(ctx context.Context, f func()) {
	relayGoPool.CtxGo(ctx, f)
}

// GoWithMaintenance transfers known work to the pool before its parent returns.
// Cancellation does not discard that work, and maintenance waits for its real
// completion. A live parent operation can still enqueue while admission drains.
func GoWithMaintenance(ctx context.Context, f func()) error {
	if ctx == nil {
		ctx = context.Background()
	}
	operation, release, err := EnterMaintenanceOperation(context.WithoutCancel(ctx))
	if err != nil {
		return err
	}
	gopool.CtxGo(operation, func() {
		defer release()
		f()
	})
	return nil
}
