package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/backup/processlock"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestAdminRecoveryDispatchConsumesEveryRecoveryIntent(t *testing.T) {
	for _, args := range [][]string{
		{"-reset-admin-2fa"}, {"-reset-admin-2fa=false"}, {"-user-id", "1"}, {"-confirm"}, {"-clear-admin-passkeys"},
		{"-reset-admin-2fa", "-user-id", "0", "-confirm"},
		{"-reset-admin-2fa", "-user-id", "1", "-confirm=false"},
		{"-reset-admin-2fa", "-user-id", "1", "-confirm", "-clear-admin-passkeys=false"},
		{"-reset-admin-2fa", "-user-id", "1", "-confirm", "-port", "3000"},
		{"unexpected", "-reset-admin-2fa", "-user-id", "1", "-confirm"},
		{"--", "-reset-admin-2fa", "-user-id", "1", "-confirm"},
		{"-reset-admin-2fa", "-user-id", "1", "-confirm", "unexpected"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			calls := 0
			handled, err := DispatchAdminRecovery(args, func(int, bool) error { calls++; return nil })
			assert.True(t, handled)
			assert.ErrorIs(t, err, ErrAdminRecoveryArguments)
			assert.Zero(t, calls)
		})
	}
	for _, args := range [][]string{nil, {"-port", "3000"}, {"-version"}, {"-help"}} {
		handled, err := DispatchAdminRecovery(args, func(int, bool) error { t.Fatal("normal startup reached recovery"); return nil })
		assert.False(t, handled)
		assert.NoError(t, err)
	}
}

func TestAdminRecoveryDispatchRunsOneExactCommand(t *testing.T) {
	for _, clear := range []bool{false, true} {
		args := []string{"-reset-admin-2fa", "-user-id", "41", "-confirm"}
		if clear {
			args = append(args, "-clear-admin-passkeys")
		}
		failure := errors.New("fixture operation error")
		calls := 0
		handled, err := DispatchAdminRecovery(args, func(userID int, clearPasskeys bool) error {
			calls++
			require.Equal(t, 41, userID)
			require.Equal(t, clear, clearPasskeys)
			return failure
		})
		assert.True(t, handled)
		assert.ErrorIs(t, err, failure)
		assert.Equal(t, 1, calls)
	}
}

type adminRecoveryBrokenOutput struct{}

func (adminRecoveryBrokenOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

type adminRecoveryLockOutput struct {
	t      *testing.T
	path   string
	target io.Writer
}

func (output adminRecoveryLockOutput) Write(data []byte) (int, error) {
	require.NotNil(output.t, backupWriterLock())
	other, err := processlock.OpenShared(output.path + ".maple-writers.lock")
	require.NoError(output.t, err)
	assert.ErrorIs(output.t, other.Upgrade(), processlock.ErrBusy)
	require.NoError(output.t, other.Close())
	return output.target.Write(data)
}

func TestAdminRecoveryCommittedCacheFailureAndOutputFailure(t *testing.T) {
	if mode := os.Getenv("MAPLE_ADMIN_RECOVERY_RESULT_FIXTURE"); mode == "" {
		for _, mode := range []string{"cache", "output", "maintenance"} {
			t.Run(mode, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAdminRecoveryCommittedCacheFailureAndOutputFailure$")
				command.Dir = t.TempDir()
				command.Env = append(os.Environ(), "MAPLE_ADMIN_RECOVERY_RESULT_FIXTURE="+mode)
				output, err := command.CombinedOutput()
				require.NoError(t, err, string(output))
			})
		}
		return
	} else if mode == "maintenance" {
		directory := t.TempDir()
		t.Setenv("BACKUP_STATE_DIR", directory)
		t.Setenv("SQL_DSN", "local")
		path := filepath.Join(directory, "never-open.db")
		t.Setenv("SQLITE_PATH", path)
		require.NoError(t, os.WriteFile(filepath.Join(directory, "restore.json"), []byte(`{"state":"restoring"}`), 0600))
		assert.ErrorIs(t, RunAdminRecovery(1, true, io.Discard), common.ErrMaintenanceActive)
		_, err := os.Stat(path)
		assert.True(t, os.IsNotExist(err))
		return
	}
	for _, outputFailure := range []bool{false, true} {
		if outputFailure != (os.Getenv("MAPLE_ADMIN_RECOVERY_RESULT_FIXTURE") == "output") {
			continue
		}
		t.Run(map[bool]string{false: "cache_publication_partial", true: "output_acknowledgement_lost"}[outputFailure], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "recovery.db")
			t.Setenv("SQL_DSN", "local")
			t.Setenv("SQLITE_PATH", path)
			t.Setenv("REDIS_CONN_STRING", "fixture-invalid-redis-configuration")
			t.Setenv("BACKUP_STATE_DIR", filepath.Join(t.TempDir(), "state"))
			previousPath, previousType := common.SQLitePath, common.MainDatabaseType()
			t.Cleanup(func() { common.SQLitePath = previousPath; common.SetMainDatabaseType(previousType) })
			db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			require.NoError(t, db.AutoMigrate(&model.User{}, &model.TwoFA{}, &model.TwoFABackupCode{}, &model.PasskeyCredential{}, &model.UserSession{}, &model.AuthFlow{}, &model.UserAccessToken{}))
			user := model.User{Username: "offline-recovery", AffCode: "offline-recovery", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AuthVersion: 4}
			require.NoError(t, db.Create(&user).Error)
			require.NoError(t, db.Create(&model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
			require.NoError(t, db.Create(&model.PasskeyCredential{UserID: user.Id, CredentialID: "retained-factor", PublicKey: "fixture"}).Error)
			var output bytes.Buffer
			var writer io.Writer = &output
			if outputFailure {
				writer = adminRecoveryBrokenOutput{}
			}
			err = RunAdminRecovery(user.Id, false, adminRecoveryLockOutput{t: t, path: path, target: writer})
			assert.Nil(t, backupWriterLock())
			lock, lockErr := processlock.OpenShared(path + ".maple-writers.lock")
			require.NoError(t, lockErr)
			require.NoError(t, lock.Upgrade())
			require.NoError(t, lock.Close())
			if outputFailure {
				require.ErrorIs(t, err, io.ErrClosedPipe)
			} else {
				require.NoError(t, err)
				assert.Contains(t, output.String(), "database recovery committed; authentication cache publication is incomplete")
				assert.Contains(t, output.String(), "Passkey credentials were retained")
				assert.NotContains(t, output.String(), "retained-factor")
				assert.NotContains(t, output.String(), "fixture-invalid")
			}
			var stored model.User
			require.NoError(t, db.First(&stored, user.Id).Error)
			assert.EqualValues(t, 5, stored.AuthVersion, "one durable action despite missing cache/output receipt")
			var factors, passkeys int64
			require.NoError(t, db.Model(&model.TwoFA{}).Count(&factors).Error)
			require.NoError(t, db.Model(&model.PasskeyCredential{}).Count(&passkeys).Error)
			assert.Zero(t, factors)
			assert.EqualValues(t, 1, passkeys)
		})
	}
}
