package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSmallRequestOperationBinding(t *testing.T) {
	one, err := BindVerificationOperation(SmallRequestOperation("detail", 8, nil))
	require.NoError(t, err)
	two, err := BindVerificationOperation(SmallRequestOperation("detail", 9, nil))
	require.NoError(t, err)
	require.NotEqual(t, one.ContextHash, two.ContextHash)
	configured, err := BindVerificationOperation(SmallRequestOperation("configure", 0, []byte(`{"enabled":true}`)))
	require.NoError(t, err)
	changed, err := BindVerificationOperation(SmallRequestOperation("configure", 0, []byte(`{"enabled":false}`)))
	require.NoError(t, err)
	require.NotEqual(t, configured.ContextHash, changed.ContextHash)
	for _, op := range []VerificationOperation{SmallRequestOperation("detail", 0, nil), SmallRequestOperation("export", -1, nil), SmallRequestOperation("configure", 8, nil), SmallRequestOperation("clear", 8, nil), SmallRequestOperation("unknown", 0, nil)} {
		_, err := BindVerificationOperation(op)
		require.Error(t, err)
	}
	operation := SmallRequestOperation("detail", 8, nil)
	var fields map[string]any
	require.NoError(t, common.Unmarshal(operation.Context, &fields))
	fields["secret"] = "unexpected"
	operation.Context, _ = common.Marshal(fields)
	_, err = BindVerificationOperation(operation)
	require.Error(t, err)
}

func TestSmallRequestVerificationRejectsMachineIdentityBeforeLookup(t *testing.T) {
	identity := AuthIdentity{UserID: 7, SessionID: model.AccessTokenSessionID(13), UserAuthVersion: 1, SessionVersion: 1}
	_, err := GetVerificationRequirements(identity, VerificationScopeSmallRequest)
	require.ErrorIs(t, err, ErrVerificationForbidden)
}

func TestSmallRequestStopRetainsRuntimeUntilWriterCompletes(t *testing.T) {
	database := useProviderPluginDatabase(t)
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		// Canceling the blocked write can replace SQLite's sole connection.
		// Keep this restart fixture's tables beyond that connection's lifetime.
		persistent, err := gorm.Open(sqlite.Open(t.TempDir()+"/small-stop.db"), &gorm.Config{NamingStrategy: database.NamingStrategy})
		require.NoError(t, err)
		sqlDB, err := persistent.DB()
		require.NoError(t, err)
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
		database = persistent
		model.DB, model.LOG_DB = persistent, persistent
	}
	tables := append(model.RequestCaptureMigrationModels(), model.SmallRequestMigrationModels()...)
	require.NoError(t, database.AutoMigrate(tables...))
	t.Cleanup(func() { require.NoError(t, database.Migrator().DropTable(tables...)) })
	require.NoError(t, database.Create(&model.RequestCaptureSetting{ID: 1, Revision: 1, Payload: `{"small_request_enabled":true,"quota_mib":64,"retention_days":1}`}).Error)
	require.NoError(t, StartSmallRequestCapture(context.Background()))
	recorder := GetSmallRequestRecorder()
	require.NotNil(t, recorder)
	started, proceed := make(chan struct{}), make(chan struct{})
	var blockOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(proceed) }) }
	t.Cleanup(func() { release(); require.NoError(t, StopSmallRequestCapture(context.Background())) })
	callbackName := "small_stop_fixture"
	require.NoError(t, database.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*model.SmallRequestOccurrence); ok {
			blockOnce.Do(func() { close(started); <-proceed })
		}
	}))
	t.Cleanup(func() { require.NoError(t, database.Callback().Create().Remove(callbackName)) })
	require.Eventually(t, func() bool { return recorder.Enabled() && !recorder.QuotaFull() }, time.Second, 5*time.Millisecond)
	handle := recorder.Begin("POST", "/v1/responses", 11, 12, 0)
	require.NotNil(t, handle)
	handle.ClientRequest([]byte(`{"input":"fixture"}`), nil)
	handle.Response([]byte(`{"answer":"fixture"}`), nil)
	handle.Usage(requestcapture.SmallUsage{InputTokens: 1, ActualCost: "0", Settlement: "settled", RequestID: "fixture"})
	handle.Finish(200, nil, false)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("small request worker did not reach queued persistence")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, StopSmallRequestCapture(ctx), context.DeadlineExceeded)
	require.Same(t, recorder, GetSmallRequestRecorder())
	release()
	require.NoError(t, StopSmallRequestCapture(context.Background()))
	require.Nil(t, GetSmallRequestRecorder())
	require.NoError(t, StartSmallRequestCapture(context.Background()))
	require.NoError(t, StopSmallRequestCapture(context.Background()))
}
