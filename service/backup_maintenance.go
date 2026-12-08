package service

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/backup/processlock"
)

var ErrBackupMaintenance = common.ErrMaintenanceActive
var errBackupSQLiteEphemeral = errors.New("backup restore requires a persistent SQLite database")
var backupWriterRuntime struct {
	sync.Mutex
	lock *processlock.Lock
}

func backupMaintenancePath() string {
	root := os.Getenv("BACKUP_STATE_DIR")
	if root == "" {
		root = filepath.Join("data", "backup-state")
	}
	return filepath.Join(root, "restore.json")
}

func backupMaintenanceMarkerExists() bool {
	_, err := os.Stat(backupMaintenancePath())
	return err == nil || !errors.Is(err, os.ErrNotExist)
}

func backupSQLitePath() (string, error) {
	parts := strings.SplitN(common.SQLitePath, "?", 2)
	path := parts[0]
	path = strings.TrimPrefix(path, "file:")
	decoded, err := url.PathUnescape(path)
	if err != nil || decoded == "" {
		return "", errors.New("SQLite database path is invalid")
	}
	if decoded == ":memory:" {
		return "", errBackupSQLiteEphemeral
	}
	if len(parts) == 2 {
		query, err := url.ParseQuery(parts[1])
		if err != nil {
			return "", err
		}
		if query.Get("mode") == "memory" {
			return "", errBackupSQLiteEphemeral
		}
	}
	path, err = filepath.Abs(decoded)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved, nil
	}
	// A fresh deployment may not have created its database directory yet. Walk
	// to the existing ancestor to resolve symlinks without creating a second
	// lock identity for the same eventual database path.
	parent := filepath.Dir(path)
	tail := []string{filepath.Base(path)}
	for {
		resolved, err := filepath.EvalSymlinks(parent)
		if err == nil {
			return filepath.Join(append([]string{resolved}, tail...)...), nil
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(parent) == parent {
			return "", err
		}
		tail = append([]string{filepath.Base(parent)}, tail...)
		parent = filepath.Dir(parent)
	}
}

// InitializeBackupMaintenance runs before database migrations or any worker.
// Every SQLite application process participates even when backups are disabled.
// The returned release belongs to process shutdown, after writers have stopped.
func InitializeBackupMaintenance() (func(), error) {
	if backupMaintenanceMarkerExists() {
		common.BlockMaintenance()
		return nil, ErrBackupMaintenance
	}
	if dsn := strings.TrimSpace(os.Getenv("SQL_DSN")); dsn != "" && !strings.HasPrefix(dsn, "local") {
		return func() {}, nil
	}
	path, err := backupSQLitePath()
	if errors.Is(err, errBackupSQLiteEphemeral) {
		return func() {}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	backupWriterRuntime.Lock()
	defer backupWriterRuntime.Unlock()
	if backupWriterRuntime.lock != nil {
		return nil, errors.New("database writer lock is already initialized")
	}
	lock, err := processlock.OpenShared(path + ".maple-writers.lock")
	if err != nil {
		common.BlockMaintenance()
		return nil, err
	}
	backupWriterRuntime.lock = lock
	var once sync.Once
	return func() {
		once.Do(func() {
			common.BlockMaintenance()
			backupWriterRuntime.Lock()
			backupWriterRuntime.lock = nil
			_ = lock.Close()
			backupWriterRuntime.Unlock()
		})
	}, nil
}

func backupWriterLock() *processlock.Lock {
	backupWriterRuntime.Lock()
	defer backupWriterRuntime.Unlock()
	return backupWriterRuntime.lock
}

func BackupRestoreStatus() (bool, string) {
	if !BackupEnabled() || !common.GetEnvOrDefaultBool("BACKUP_ALLOW_RESTORE", false) {
		return false, "Restore is disabled in deployment settings"
	}
	if model.DB == nil || model.DB.Dialector.Name() != "sqlite" {
		return false, "Application restore requires SQLite; restore other database engines offline"
	}
	if lock := backupWriterLock(); lock == nil || !lock.Valid() {
		return false, "Database writer process coordination is not initialized"
	}
	if BackupMaintenanceActive() {
		return false, "Database maintenance requires operator reconciliation"
	}
	return true, ""
}

func BackupMaintenanceActive() bool {
	return common.MaintenanceActive() || backupMaintenanceMarkerExists()
}

func EnterBackupRequestContext(ctx context.Context) (context.Context, func(), error) {
	if backupMaintenanceMarkerExists() {
		common.BlockMaintenance()
	}
	return common.EnterMaintenanceOperation(ctx)
}

func EnterBackupRequest() (func(), bool) {
	_, release, err := EnterBackupRequestContext(context.Background())
	return release, err == nil
}

type backupRestoreSessionKey struct{}
type backupRestoreSession struct {
	started bool
}

// enterBackupRestoreSession owns the full asynchronous restore, including its
// final metadata and cleanup. The persistent destructive boundary is entered
// only after the archive has been downloaded and validated by the adapter.
func enterBackupRestoreSession(ctx context.Context) (context.Context, func(error), error) {
	if allowed, reason := BackupRestoreStatus(); !allowed {
		return ctx, nil, errors.New(reason)
	}
	ctx, finishGate, err := common.BeginMaintenance(ctx)
	if err != nil {
		return ctx, nil, err
	}
	session := &backupRestoreSession{}
	ctx = context.WithValue(ctx, backupRestoreSessionKey{}, session)
	var once sync.Once
	finish := func(result error) {
		once.Do(func() {
			lock := backupWriterLock()
			if !session.started && lock != nil && lock.Valid() {
				finishGate(true)
				return
			}
			phase := "completed_restart_required"
			if result != nil {
				phase = "interrupted_reconciliation_required"
			}
			data, _ := common.Marshal(map[string]any{"phase": phase, "finished_at": time.Now().UTC().Format(time.RFC3339)})
			if err := updateBackupMaintenanceMarker(backupMaintenancePath(), data); err != nil {
				common.SysError("Backup restore maintenance marker update failed; reconciliation is required")
			}
			finishGate(false)
		})
	}
	return ctx, finish, nil
}

func beginBackupRestoreMaintenance(ctx context.Context) (func(error), error) {
	if session, _ := ctx.Value(backupRestoreSessionKey{}).(*backupRestoreSession); session != nil && common.IsMaintenanceOwner(ctx) {
		if session.started {
			return nil, ErrBackupMaintenance
		}
		lock := backupWriterLock()
		if lock == nil {
			return nil, errors.New("database writer process coordination is not initialized")
		}
		if err := lock.Upgrade(); err != nil {
			return nil, err
		}
		// Keep the exclusive process lock until shutdown, including failures.
		// New application processes cannot write while reconciliation is pending.
		session.started = true
		path := backupMaintenancePath()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, ErrBackupMaintenance
		}
		payload, _ := common.Marshal(map[string]any{"phase": "running", "started_at": time.Now().UTC().Format(time.RFC3339)})
		_, writeErr := file.Write(payload)
		err = errors.Join(writeErr, file.Sync(), file.Close())
		if err != nil {
			return nil, err
		}
		if err := syncBackupMaintenanceDirectory(filepath.Dir(path)); err != nil {
			return nil, err
		}
		return func(error) {}, nil
	}
	// Direct adapter callers get the same real process/operation protection.
	ownerCtx, finish, err := enterBackupRestoreSession(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := beginBackupRestoreMaintenance(ownerCtx); err != nil {
		finish(err)
		return nil, err
	}
	return finish, nil
}

func syncBackupMaintenanceDirectory(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

func updateBackupMaintenanceMarker(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.WriteAt(data, 0); err != nil {
		return err
	}
	if err := file.Truncate(int64(len(data))); err != nil {
		return err
	}
	return file.Sync()
}
