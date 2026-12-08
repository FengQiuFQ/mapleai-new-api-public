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

type smallBlockingStore struct {
	entered chan struct{}
	finish  chan struct{}
	once    sync.Once
}

func (*smallBlockingStore) Ready(context.Context) bool { return true }
func (store *smallBlockingStore) Save(ctx context.Context, _ requestcapture.PreparedSmallExchange) error {
	store.once.Do(func() { close(store.entered) })
	<-store.finish
	return ctx.Err()
}
func (*smallBlockingStore) StoredBytes(context.Context) (int64, error)                 { return 0, nil }
func (*smallBlockingStore) AddSkipped(context.Context, time.Time, string, int64) error { return nil }
func (*smallBlockingStore) Cleanup(context.Context, time.Time) error                   { return nil }

func TestSmallRetentionQueuedWriterHoldsMaintenanceLease(t *testing.T) {
	store := &smallBlockingStore{entered: make(chan struct{}), finish: make(chan struct{})}
	recorder := requestcapture.NewSmallRecorderContext(context.Background(), store, nil, common.EnterMaintenanceOperation)
	defer recorder.Close()
	recorder.ApplyEnabled(true)
	require.Eventually(t, func() bool { return recorder.Ready() && !recorder.QuotaFull() }, time.Second, time.Millisecond)
	parent, release, err := common.EnterMaintenanceOperation(context.Background())
	require.NoError(t, err)
	handle := recorder.BeginContext(parent, "POST", "/v1/chat/completions", 11, 12, 0)
	require.NotNil(t, handle)
	handle.ClientRequest([]byte(`{"messages":[{"role":"user","content":"hello"}]}`), nil)
	handle.Response([]byte(`{"answer":"hello"}`), nil)
	handle.Usage(requestcapture.SmallUsage{InputTokens: 1, ActualCost: "0", RequestID: "fixture"})
	handle.Finish(200, nil, false)
	release()
	<-store.entered
	maintenance, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	_, _, err = common.BeginMaintenance(maintenance)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	stopped := make(chan struct{})
	go func() { recorder.Close(); close(stopped) }()
	select {
	case <-stopped:
		t.Fatal("close returned while a storage call remained active")
	case <-time.After(20 * time.Millisecond):
	}
	close(store.finish)
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("recorder did not finish after storage returned")
	}
	_, resume, err := common.BeginMaintenance(context.Background())
	require.NoError(t, err)
	resume(true)
}
