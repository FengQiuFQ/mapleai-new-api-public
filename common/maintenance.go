package common

import (
	"context"
	"errors"
	"sync"
)

var ErrMaintenanceActive = errors.New("database maintenance is active")
var ErrMaintenanceInsideOperation = errors.New("database maintenance must begin outside an active operation")

type maintenanceLeaseKey struct{}
type maintenanceOwnerKey struct{}

type maintenanceLease struct {
	gate   *maintenanceGate
	active bool // guarded by gate.mu
}

type maintenanceOwner struct {
	gate   *maintenanceGate
	active bool // guarded by gate.mu
}

type maintenanceGate struct {
	mu      sync.Mutex
	changed chan struct{}
	active  int
	blocked bool
	forced  bool
	owner   *maintenanceOwner
}

var databaseMaintenance = newMaintenanceGate()

func newMaintenanceGate() *maintenanceGate {
	return &maintenanceGate{changed: make(chan struct{})}
}

func (gate *maintenanceGate) notify() {
	close(gate.changed)
	gate.changed = make(chan struct{})
}

// EnterMaintenanceOperation covers a complete request, transaction or worker
// operation. Callers propagate the returned context into nested work. A live
// nested lease may finish during draining; an old released context grants no
// admission. Every nested lease must be released, including asynchronous work.
func EnterMaintenanceOperation(ctx context.Context) (context.Context, func(), error) {
	return databaseMaintenance.enter(ctx)
}

func (gate *maintenanceGate) enter(ctx context.Context) (context.Context, func(), error) {
	if err := ctx.Err(); err != nil {
		return ctx, nil, err
	}
	gate.mu.Lock()
	defer gate.mu.Unlock()
	if owner, _ := ctx.Value(maintenanceOwnerKey{}).(*maintenanceOwner); owner != nil && owner.gate == gate && owner.active && gate.owner == owner {
		return ctx, func() {}, nil
	}
	parent, _ := ctx.Value(maintenanceLeaseKey{}).(*maintenanceLease)
	if gate.blocked && (parent == nil || parent.gate != gate || !parent.active) {
		return ctx, nil, ErrMaintenanceActive
	}
	lease := &maintenanceLease{gate: gate, active: true}
	gate.active++
	release := func() {
		gate.mu.Lock()
		defer gate.mu.Unlock()
		if lease.active {
			lease.active = false
			gate.active--
			gate.notify()
		}
	}
	return context.WithValue(ctx, maintenanceLeaseKey{}, lease), release, nil
}

// BeginMaintenance stops admission before draining complete operation leases.
// finish(true) resumes ordinary work only when no persistent restore was begun;
// finish(false) leaves the process fenced for operator reconciliation/restart.
func BeginMaintenance(ctx context.Context) (context.Context, func(bool), error) {
	return databaseMaintenance.begin(ctx)
}

func (gate *maintenanceGate) begin(ctx context.Context) (context.Context, func(bool), error) {
	if err := ctx.Err(); err != nil {
		return ctx, nil, err
	}
	gate.mu.Lock()
	if parent, _ := ctx.Value(maintenanceLeaseKey{}).(*maintenanceLease); parent != nil && parent.gate == gate && parent.active {
		gate.mu.Unlock()
		return ctx, nil, ErrMaintenanceInsideOperation
	}
	if gate.blocked {
		gate.mu.Unlock()
		return ctx, nil, ErrMaintenanceActive
	}
	owner := &maintenanceOwner{gate: gate}
	gate.owner, gate.blocked = owner, true
	gate.notify()
	for gate.active > 0 {
		changed := gate.changed
		gate.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
		}
		gate.mu.Lock()
		if err := ctx.Err(); err != nil {
			gate.owner, gate.blocked = nil, gate.forced
			gate.notify()
			gate.mu.Unlock()
			return ctx, nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		gate.owner, gate.blocked = nil, gate.forced
		gate.notify()
		gate.mu.Unlock()
		return ctx, nil, err
	}
	owner.active = true
	gate.mu.Unlock()
	finish := func(resume bool) {
		gate.mu.Lock()
		defer gate.mu.Unlock()
		if owner.active && gate.owner == owner {
			owner.active = false
			gate.owner = nil
			gate.blocked = gate.forced || !resume
			gate.notify()
		}
	}
	return context.WithValue(ctx, maintenanceOwnerKey{}, owner), finish, nil
}

// BlockMaintenance restores the durable fence at startup before workers or
// migrations are allowed to write. Reconciliation removes the marker and
// restarts the process; stale request contexts cannot lift this fence.
func BlockMaintenance() {
	databaseMaintenance.block()
}

func (gate *maintenanceGate) block() {
	gate.mu.Lock()
	gate.blocked, gate.forced = true, true
	gate.notify()
	gate.mu.Unlock()
}

func MaintenanceActive() bool {
	databaseMaintenance.mu.Lock()
	defer databaseMaintenance.mu.Unlock()
	return databaseMaintenance.blocked
}

func IsMaintenanceOwner(ctx context.Context) bool {
	databaseMaintenance.mu.Lock()
	defer databaseMaintenance.mu.Unlock()
	owner, _ := ctx.Value(maintenanceOwnerKey{}).(*maintenanceOwner)
	return owner != nil && owner.gate == databaseMaintenance && owner.active && databaseMaintenance.owner == owner
}
