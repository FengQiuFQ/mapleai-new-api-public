package common

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func waitForMaintenanceBlocked(t *testing.T, gate *maintenanceGate) {
	t.Helper()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for {
		gate.mu.Lock()
		blocked, changed := gate.blocked, gate.changed
		gate.mu.Unlock()
		if blocked {
			return
		}
		select {
		case <-changed:
		case <-deadline.C:
			t.Fatal("maintenance did not close admission")
		}
	}
}

func TestMaintenanceDrainsCompleteNestedOperations(t *testing.T) {
	gate := newMaintenanceGate()
	parent, releaseParent, err := gate.enter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan func(bool), 1)
	go func() {
		_, finish, err := gate.begin(context.Background())
		if err != nil {
			t.Error(err)
			return
		}
		ready <- finish
	}()
	waitForMaintenanceBlocked(t, gate)
	_, _, err = gate.enter(context.Background())
	if !errors.Is(err, ErrMaintenanceActive) {
		t.Fatalf("new operation entered during drain: %v", err)
	}
	_, releaseNested, err := gate.enter(parent)
	if err != nil {
		t.Fatal(err)
	}
	releaseParent()
	releaseParent()
	select {
	case <-ready:
		t.Fatal("maintenance ignored live nested work")
	default:
	}
	_, _, err = gate.enter(parent)
	if !errors.Is(err, ErrMaintenanceActive) {
		t.Fatalf("released parent bypassed admission: %v", err)
	}
	releaseNested()
	select {
	case finish := <-ready:
		finish(true)
	case <-time.After(time.Second):
		t.Fatal("maintenance did not finish draining")
	}
	_, release, err := gate.enter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestMaintenanceCancelledDrainResumesAdmission(t *testing.T) {
	gate := newMaintenanceGate()
	_, release, err := gate.enter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, _, err := gate.begin(ctx); done <- err }()
	waitForMaintenanceBlocked(t, gate)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("maintenance drain ignored cancellation")
	}
	_, nextRelease, err := gate.enter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	nextRelease()
}

func TestMaintenanceOwnerLifetimeAndPersistentFence(t *testing.T) {
	gate := newMaintenanceGate()
	ctx, finish, err := gate.begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, release, err := gate.enter(ctx)
	if err != nil {
		t.Fatal(err)
	}
	release()
	finish(false)
	finish(true)
	for _, stale := range []context.Context{ctx, context.Background()} {
		_, _, err := gate.enter(stale)
		if !errors.Is(err, ErrMaintenanceActive) {
			t.Fatalf("durable maintenance was lifted by stale context: %v", err)
		}
	}
}

func TestMaintenanceCannotDrainItsOwnLease(t *testing.T) {
	gate := newMaintenanceGate()
	ctx, release, err := gate.enter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	_, _, err = gate.begin(ctx)
	if !errors.Is(err, ErrMaintenanceInsideOperation) {
		t.Fatal(err)
	}
}

func TestMaintenanceForcedFenceSurvivesCancelledDrain(t *testing.T) {
	gate := newMaintenanceGate()
	_, release, err := gate.enter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, _, err := gate.begin(ctx); done <- err }()
	waitForMaintenanceBlocked(t, gate)
	gate.block()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled drain remained active")
	}
	_, _, err = gate.enter(context.Background())
	if !errors.Is(err, ErrMaintenanceActive) {
		t.Fatal("cancelled drain removed a persistent maintenance fence")
	}
}

func TestMaintenanceOwnerWitnessExpires(t *testing.T) {
	ctx, finish, err := BeginMaintenance(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !IsMaintenanceOwner(context.WithoutCancel(ctx)) || IsMaintenanceOwner(context.Background()) {
		t.Fatal("maintenance owner witness did not match its real lifetime")
	}
	finish(true)
	if IsMaintenanceOwner(ctx) {
		t.Fatal("released owner retained its witness")
	}
}

func TestMaintenanceWorkerCancellationWaitsForItsCompletePass(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, cancelled, proceed, done := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		RunMaintenanceWorker(ctx, time.Hour, true, func(operation context.Context) {
			close(entered)
			<-operation.Done()
			close(cancelled)
			<-proceed
		})
	}()
	<-entered
	cancel()
	<-cancelled
	select {
	case <-done:
		t.Fatal("worker returned before its actual pass")
	default:
	}
	drainCtx, stopDrain := context.WithCancel(context.Background())
	drained := make(chan error, 1)
	go func() {
		_, finish, err := BeginMaintenance(drainCtx)
		if err == nil {
			finish(true)
		}
		drained <- err
	}()
	waitForMaintenanceBlocked(t, databaseMaintenance)
	select {
	case <-drained:
		t.Fatal("maintenance passed an active worker")
	default:
	}
	close(proceed)
	<-done
	require.NoError(t, <-drained)
	stopDrain()
}

func TestMaintenanceWorkerRejectsCancelledAndMaintenancePasses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ran := false
	RunMaintenanceWorker(ctx, time.Hour, true, func(context.Context) { ran = true })
	require.False(t, ran)
	_, finish, err := BeginMaintenance(context.Background())
	require.NoError(t, err)
	defer finish(true)
	live, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		RunMaintenanceWorker(live, time.Hour, true, func(context.Context) { ran = true })
	}()
	stop()
	<-done
	require.False(t, ran)
}

func TestMaintenanceWaitsForDetachedWorkFromCancelledParent(t *testing.T) {
	parent, releaseParent, err := EnterMaintenanceOperation(context.Background())
	require.NoError(t, err)
	parent, cancelParent := context.WithCancel(parent)
	cancelParent()
	entered, proceed, complete := make(chan struct{}), make(chan struct{}), make(chan struct{})
	require.NoError(t, GoWithMaintenance(parent, func() {
		close(entered)
		<-proceed
		close(complete)
	}))
	<-entered
	releaseParent()
	drained := make(chan error, 1)
	go func() {
		_, finish, err := BeginMaintenance(context.Background())
		if err == nil {
			finish(true)
		}
		drained <- err
	}()
	waitForMaintenanceBlocked(t, databaseMaintenance)
	require.ErrorIs(t, GoWithMaintenance(context.Background(), func() { t.Error("work entered maintenance") }), ErrMaintenanceActive)
	select {
	case <-drained:
		t.Fatal("maintenance ignored queued work after the parent returned")
	default:
	}
	close(proceed)
	<-complete
	require.NoError(t, <-drained)
}
