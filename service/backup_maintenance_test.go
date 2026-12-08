package service

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func runBackupMaintenanceFixture(t *testing.T, root, mode string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBackupMaintenanceProcessFixture$", "-test.v")
	command.Env = append(os.Environ(), "MAPLE_BACKUP_MAINTENANCE_FIXTURE="+root, "MAPLE_BACKUP_MAINTENANCE_MODE="+mode)
	output, err := command.CombinedOutput()
	require.NoError(t, err, "%s", output)
	t.Logf("maintenance fixture %s completed", mode)
}

func TestBackupMaintenanceDrainsAndPersists(t *testing.T) {
	root := t.TempDir()
	runBackupMaintenanceFixture(t, root, "completed")
	runBackupMaintenanceFixture(t, root, "restart")
}

func TestBackupMaintenanceFailureAndCancellationStayFenced(t *testing.T) {
	root := t.TempDir()
	runBackupMaintenanceFixture(t, root, "interrupted")
	runBackupMaintenanceFixture(t, root, "restart")
	runBackupMaintenanceFixture(t, t.TempDir(), "cancelled_drain")
	runBackupMaintenanceFixture(t, t.TempDir(), "before_restore")
}

func TestBackupWriterInitializationSupportsFreshAndMemoryDatabases(t *testing.T) {
	runBackupMaintenanceFixture(t, t.TempDir(), "fresh")
	runBackupMaintenanceFixture(t, t.TempDir(), "memory")
}

func TestBackupSQLitePathRejectsEphemeralStorage(t *testing.T) {
	old := common.SQLitePath
	t.Cleanup(func() { common.SQLitePath = old })
	for _, path := range []string{":memory:", "file::memory:?cache=shared", "file:fixture?mode=memory&cache=shared"} {
		common.SQLitePath = path
		_, err := backupSQLitePath()
		require.ErrorIs(t, err, errBackupSQLiteEphemeral)
	}
}

// Each subprocess has a fresh real process gate. Removing a marker alone never
// resets a running process's fence; a restart is a separate verification step.
func TestBackupMaintenanceProcessFixture(t *testing.T) {
	root := os.Getenv("MAPLE_BACKUP_MAINTENANCE_FIXTURE")
	if root == "" {
		return
	}
	t.Setenv("BACKUP_ENABLED", "true")
	t.Setenv("BACKUP_ALLOW_RESTORE", "true")
	t.Setenv("BACKUP_STATE_DIR", filepath.Join(root, "state"))
	t.Setenv("SQL_DSN", "")
	common.SQLitePath = filepath.Join(root, "main.db")
	mode := os.Getenv("MAPLE_BACKUP_MAINTENANCE_MODE")
	if mode == "fresh" {
		common.SQLitePath = filepath.Join(root, "fresh", "nested", "main.db")
	}
	if mode == "memory" {
		common.SQLitePath = "file:fixture?mode=memory&cache=shared"
	}
	if mode == "restart" {
		_, err := InitializeBackupMaintenance()
		require.ErrorIs(t, err, common.ErrMaintenanceActive)
		_, _, err = common.EnterMaintenanceOperation(context.Background())
		require.ErrorIs(t, err, common.ErrMaintenanceActive)
		return
	}
	shutdown, err := InitializeBackupMaintenance()
	require.NoError(t, err)
	defer shutdown()
	if mode == "fresh" {
		require.FileExists(t, common.SQLitePath+".maple-writers.lock")
		return
	}
	if mode == "memory" {
		require.Nil(t, backupWriterLock())
		_, release, err := common.EnterMaintenanceOperation(context.Background())
		require.NoError(t, err)
		release()
		return
	}
	model.DB, err = gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	db, err := model.DB.DB()
	require.NoError(t, err)
	defer db.Close()
	if mode == "before_restore" {
		_, finish, err := enterBackupRestoreSession(context.Background())
		require.NoError(t, err)
		finish(errors.New("archive validation fixture failure"))
		require.False(t, BackupMaintenanceActive())
		require.NoFileExists(t, backupMaintenancePath())
		return
	}
	ctx, release, err := EnterBackupRequestContext(context.Background())
	require.NoError(t, err)
	_, releaseNested, err := common.EnterMaintenanceOperation(ctx)
	require.NoError(t, err)
	type result struct {
		ctx    context.Context
		finish func(error)
		err    error
	}
	ready := make(chan result, 1)
	request, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		owner, finish, err := enterBackupRestoreSession(request)
		ready <- result{owner, finish, err}
	}()
	require.Eventually(t, common.MaintenanceActive, time.Second, time.Millisecond)
	if mode == "cancelled_drain" {
		cancel()
		select {
		case outcome := <-ready:
			require.ErrorIs(t, outcome.err, context.Canceled)
		case <-time.After(time.Second):
			t.Fatal("restore drain ignored cancellation")
		}
		releaseNested()
		release()
		require.False(t, BackupMaintenanceActive())
		require.NoFileExists(t, backupMaintenancePath())
		_, release, err := EnterBackupRequestContext(context.Background())
		require.NoError(t, err)
		release()
		return
	}
	release()
	select {
	case <-ready:
		t.Fatal("restore ignored an active nested worker")
	default:
	}
	releaseNested()
	var owner result
	select {
	case owner = <-ready:
	case <-time.After(time.Second):
		t.Fatal("restore did not drain complete operation leases")
	}
	require.NoError(t, owner.err)
	require.NoFileExists(t, backupMaintenancePath())
	_, err = beginBackupRestoreMaintenance(owner.ctx)
	require.NoError(t, err)
	require.FileExists(t, backupMaintenancePath())
	var restoreErr error
	if mode == "interrupted" {
		restoreErr = context.Canceled
	}
	owner.finish(restoreErr)
	owner.finish(errors.New("late duplicate"))
	data, err := os.ReadFile(backupMaintenancePath())
	require.NoError(t, err)
	phase := "completed_restart_required"
	if restoreErr != nil {
		phase = "interrupted_reconciliation_required"
	}
	require.Contains(t, string(data), phase)
	_, _, err = EnterBackupRequestContext(context.Background())
	require.ErrorIs(t, err, common.ErrMaintenanceActive)
	_, _, err = common.EnterMaintenanceOperation(owner.ctx)
	require.ErrorIs(t, err, common.ErrMaintenanceActive)
}
