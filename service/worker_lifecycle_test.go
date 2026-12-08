package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestWorkerLifecycleStopWaitsForActualCompletion(t *testing.T) {
	var worker workerLifecycle
	entered, cancelled, proceed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(proceed) }) }
	t.Cleanup(func() { release(); require.NoError(t, worker.stop(context.Background())) })
	worker.start(context.Background(), func(ctx context.Context) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-proceed
	})
	<-entered
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, worker.stop(ctx), context.DeadlineExceeded)
	<-cancelled
	release()
	require.NoError(t, worker.stop(context.Background()))
}

func TestSystemTaskRunnerStopWaitsForDispatchedTask(t *testing.T) {
	truncate(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SystemInstance{}))
	t.Cleanup(func() { require.NoError(t, model.DB.Migrator().DropTable(&model.SystemInstance{})) })
	previousMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = previousMaster; systemTaskRunner = workerLifecycle{} })
	entered, cancelled, proceed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(proceed) }) }
	t.Cleanup(func() { release(); require.NoError(t, StopSystemTaskRunner(context.Background())) })
	handler := &stubScheduledHandler{taskType: "worker_stop", onRun: func(ctx context.Context, task *model.SystemTask, runnerID string) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-proceed
		_ = model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusFailed, nil, ctx.Err().Error())
	}}
	withSystemTaskRegistry(t, handler)
	_, err := model.CreateSystemTask(handler.Type(), nil, nil)
	require.NoError(t, err)
	StartSystemTaskRunnerContext(context.Background())
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("runner did not dispatch the fixture task")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, StopSystemTaskRunner(ctx), context.DeadlineExceeded)
	<-cancelled
	release()
	require.NoError(t, StopSystemTaskRunner(context.Background()))
	task, err := model.GetLatestSystemTask(handler.Type())
	require.NoError(t, err)
	require.Equal(t, model.SystemTaskStatusFailed, task.Status)
}

func TestSystemTaskMaintenanceWaitsForDispatchedTask(t *testing.T) {
	truncate(t)
	entered, proceed := make(chan context.Context, 1), make(chan struct{})
	var dispatched sync.WaitGroup
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(proceed) }) }
	t.Cleanup(func() { release(); dispatched.Wait() })
	handler := &stubScheduledHandler{taskType: "worker_drain", onRun: func(ctx context.Context, task *model.SystemTask, runnerID string) {
		entered <- ctx
		<-proceed
		_ = model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, nil, "")
	}}
	withSystemTaskRegistry(t, handler)
	_, err := model.CreateSystemTask(handler.Type(), nil, nil)
	require.NoError(t, err)
	runSystemTaskClaimPassContext(context.Background(), "drain-fixture", &dispatched)
	ctx := <-entered
	finished := make(chan error, 1)
	drainCtx, cancelDrain := context.WithTimeout(context.Background(), time.Second)
	defer cancelDrain()
	go func() {
		_, finish, err := common.BeginMaintenance(drainCtx)
		if err == nil {
			finish(true)
		}
		finished <- err
	}()
	require.Eventually(t, common.MaintenanceActive, time.Second, time.Millisecond)
	_, releaseNested, err := common.EnterMaintenanceOperation(ctx)
	require.NoError(t, err)
	releaseNested()
	select {
	case <-finished:
		t.Fatal("maintenance passed a running dispatched task")
	default:
	}
	release()
	dispatched.Wait()
	require.NoError(t, <-finished)
}

func TestSystemWorkersRespectMaintenanceAndCancellation(t *testing.T) {
	database := useNodeSync(t)
	_, finish, err := common.BeginMaintenance(context.Background())
	require.NoError(t, err)
	defer finish(true)
	handler := &stubScheduledHandler{taskType: "blocked_scheduler", enabled: true, interval: time.Second}
	withSystemTaskRegistry(t, handler)
	runSystemTaskSchedulerContext(context.Background())
	require.Zero(t, countSystemTasks(t, handler.Type()))
	require.ErrorIs(t, ReportCurrentSystemInstanceContext(context.Background()), common.ErrMaintenanceActive)
	var count int64
	require.NoError(t, database.Model(&model.SystemInstance{}).Count(&count).Error)
	require.Zero(t, count)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, ReportCurrentSystemInstanceContext(cancelled), context.Canceled)
	var ran bool
	RegisterSyncTopic("blocked", func(context.Context) error { ran = true; return errors.New("must not run") })
	require.False(t, syncNodeTopics(cancelled))
	require.False(t, ran)
}
