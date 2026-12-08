package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestRequestCaptureStopRetainsRuntimeUntilQueuedWriteCompletes(t *testing.T) {
	database := useProviderPluginDatabase(t)
	tables := model.RequestCaptureMigrationModels()
	require.NoError(t, database.AutoMigrate(tables...))
	t.Cleanup(func() { require.NoError(t, database.Migrator().DropTable(tables...)) })
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("MAPLE_CAPTURE_INSTANCE", "shutdown-fixture")
	require.NoError(t, database.Create(&model.RequestCaptureSetting{ID: 1, Revision: 1, Payload: `{"enabled":true,"quota_mib":64,"retention_days":1}`}).Error)
	require.NoError(t, StartRequestCapture(context.Background()))
	manager := GetRequestCaptureManager()
	require.NotNil(t, manager)
	started, proceed := make(chan struct{}), make(chan struct{})
	var blockOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(proceed) }) }
	t.Cleanup(func() { release(); require.NoError(t, StopRequestCapture(context.Background())) })
	callbackName := "capture_stop_fixture"
	require.NoError(t, database.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*model.RequestCaptureRecord); ok {
			blockOnce.Do(func() { close(started); <-proceed })
		}
	}))
	t.Cleanup(func() { require.NoError(t, database.Callback().Create().Remove(callbackName)) })
	_, err := manager.Create(context.Background(), requestcapture.CreateTask{TargetType: "user", TargetID: 7, DurationMinutes: 5}, "fixture")
	require.NoError(t, err)
	session := manager.BeginContext(context.Background(), requestcapture.Meta{UserID: 7})
	require.NotNil(t, session)
	session.Finish(500)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("capture worker did not reach the queued record")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, StopRequestCapture(ctx), context.DeadlineExceeded)
	require.Same(t, manager, GetRequestCaptureManager())
	release()
	require.NoError(t, StopRequestCapture(context.Background()))
	require.Nil(t, GetRequestCaptureManager())
	var records int64
	require.NoError(t, database.Model(&model.RequestCaptureRecord{}).Count(&records).Error)
	require.EqualValues(t, 1, records)
}

func TestRequestCaptureOperationBinding(t *testing.T) {
	task, record := uuid.NewString(), uuid.NewString()
	a := RequestCaptureOperation("content", task, record, "client_request.txt", 0, nil)
	b := RequestCaptureOperation("content", task, record, "client_request.txt", 1, nil)
	one, err := BindVerificationOperation(a)
	require.NoError(t, err)
	two, err := BindVerificationOperation(b)
	require.NoError(t, err)
	require.NotEqual(t, one.ContextHash, two.ContextHash)
	configured, err := BindVerificationOperation(RequestCaptureOperation("configure", "", "", "", 0, []byte(`{"enabled":true}`)))
	require.NoError(t, err)
	changed, err := BindVerificationOperation(RequestCaptureOperation("configure", "", "", "", 0, []byte(`{"enabled":false}`)))
	require.NoError(t, err)
	require.NotEqual(t, configured.ContextHash, changed.ContextHash)
	for _, bad := range []VerificationOperation{
		RequestCaptureOperation("content", task, record, "../private.txt", 0, nil),
		RequestCaptureOperation("content", task, record, "client_request.txt", -1, nil),
		RequestCaptureOperation("export", "", "", "", 0, nil),
		RequestCaptureOperation("stop", task, record, "", 0, nil),
		RequestCaptureOperation("unknown", task, record, "", 0, nil),
	} {
		_, err := BindVerificationOperation(bad)
		require.Error(t, err)
	}
	var context map[string]any
	require.NoError(t, common.Unmarshal(a.Context, &context))
	context["secret"] = "unexpected"
	a.Context, _ = common.Marshal(context)
	_, err = BindVerificationOperation(a)
	require.Error(t, err)
}
