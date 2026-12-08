package requestcapture_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"github.com/stretchr/testify/require"
)

type maintenanceCaptureStore struct {
	requestcapture.Store
	started chan struct{}
	proceed chan struct{}
}

func (store *maintenanceCaptureStore) SaveRecord(ctx context.Context, record *requestcapture.Record) error {
	_, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return err
	}
	defer release()
	close(store.started)
	<-store.proceed
	return store.Store.SaveRecord(ctx, record)
}

func TestMaintenanceWaitsForCaptureQueueAfterHTTPHasReturned(t *testing.T) {
	store := &maintenanceCaptureStore{Store: requestcapture.NewMaintenanceTestStore(), started: make(chan struct{}), proceed: make(chan struct{})}
	var once sync.Once
	releaseStore := func() { once.Do(func() { close(store.proceed) }) }
	manager, err := requestcapture.NewWithOperationLease(store, t.TempDir(), requestcapture.Config{Enabled: true, QuotaMiB: 1024, RetentionDays: 7}, common.EnterMaintenanceOperation)
	require.NoError(t, err)
	t.Cleanup(manager.Close)
	t.Cleanup(releaseStore)
	_, err = manager.Create(context.Background(), requestcapture.CreateTask{TargetType: "user", TargetID: 7, DurationMinutes: 10}, "user")
	require.NoError(t, err)
	httpCtx, releaseHTTP, err := common.EnterMaintenanceOperation(context.Background())
	require.NoError(t, err)
	session := manager.BeginContext(httpCtx, requestcapture.Meta{UserID: 7, RequestID: "maintenance-fixture", Method: "POST"})
	require.NotNil(t, session)
	session.MarkError("fixture-error")
	releaseHTTP()
	type result struct {
		finish func(bool)
		err    error
	}
	ready := make(chan result, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() {
		_, finish, err := common.BeginMaintenance(ctx)
		ready <- result{finish, err}
	}()
	require.Eventually(t, common.MaintenanceActive, time.Second, time.Millisecond)
	require.Nil(t, manager.BeginContext(context.Background(), requestcapture.Meta{UserID: 7}))
	session.Finish(500)
	select {
	case <-store.started:
	case <-time.After(3 * time.Second):
		t.Fatal("nested capture writer was not admitted while draining")
	}
	select {
	case <-ready:
		t.Fatal("maintenance ignored the actual pending capture write")
	default:
	}
	releaseStore()
	select {
	case result := <-ready:
		require.NoError(t, result.err)
		result.finish(true)
	case <-ctx.Done():
		t.Fatal("capture queue lease was not released")
	}
	require.Eventually(t, func() bool { return manager.Stats().ActiveRequests == 0 }, 10*time.Second, 10*time.Millisecond)
	require.EqualValues(t, 1<<20, manager.Stats().BufferBytes)
}
