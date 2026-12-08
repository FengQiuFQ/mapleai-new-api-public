package backup

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStopAndWaitDoesNotAcknowledgeActiveWriters(t *testing.T) {
	svc := newCriticalTestService(newMockSettingRepo(), stringDumper(knownDump), newMockObjectStore(), BackupConfig{})
	svc.wg.Add(1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, svc.StopAndWait(ctx), context.Canceled)
	require.ErrorIs(t, svc.bgCtx.Err(), context.Canceled)
	svc.wg.Done()
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.NoError(t, svc.StopAndWait(ctx))
}
