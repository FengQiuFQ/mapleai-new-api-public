package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// This helper enters the real main function in a disposable process. The
// ordinary test process never enters HTTP startup or exits through main.
func TestAdminRecoveryMainChild(t *testing.T) {
	raw := os.Getenv("MAPLE_RECOVERY_MAIN_ARGS")
	if raw == "" {
		t.Skip("subprocess entry only")
	}
	var args []string
	require.NoError(t, json.Unmarshal([]byte(raw), &args))
	os.Args = append([]string{os.Args[0]}, args...)
	main()
	os.Exit(0)
}

func runAdminRecoveryMain(t *testing.T, directory, database string, args []string) ([]byte, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAdminRecoveryMainChild$")
	command.Dir = directory
	command.Env = append(os.Environ(), "MAPLE_RECOVERY_MAIN_ARGS="+string(raw),
		"SQL_DSN=local", "SQLITE_PATH="+database, "REDIS_CONN_STRING=",
		"BACKUP_STATE_DIR="+filepath.Join(directory, "backup-state"),
		"TOTP_ENCRYPTION_KEY=deliberately-invalid-for-breakglass",
		"LOG_SQL_DSN=", "PORT=0")
	output, err := command.CombinedOutput()
	require.NoError(t, ctx.Err(), string(output))
	return output, err
}

func TestAdminRecoveryMainConsumesInvalidIntentBeforeStartup(t *testing.T) {
	for _, args := range [][]string{
		{"-reset-admin-2fa=false"}, {"-confirm"},
		{"plugin", "-reset-admin-2fa", "-user-id", "1", "-confirm"},
		{"--", "-reset-admin-2fa", "-user-id", "1", "-confirm"},
	} {
		t.Run(args[0], func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "must-not-create.db")
			output, err := runAdminRecoveryMain(t, directory, path, args)
			require.Error(t, err)
			assert.Contains(t, string(output), service.ErrAdminRecoveryArguments.Error())
			_, statErr := os.Stat(path)
			assert.True(t, os.IsNotExist(statErr), "invalid intent never opens the database")
		})
	}
}

func TestAdminRecoveryMainCommitsWithoutNormalInitialization(t *testing.T) {
	for _, clear := range []bool{false, true} {
		t.Run(strconv.FormatBool(clear), func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "recovery.db")
			db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			require.NoError(t, db.AutoMigrate(&model.User{}, &model.TwoFA{}, &model.TwoFABackupCode{},
				&model.PasskeyCredential{}, &model.UserSession{}, &model.AuthFlow{}, &model.UserAccessToken{}))
			user := model.User{Username: "offline-main", AffCode: "offline-main", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AuthVersion: 4}
			require.NoError(t, db.Create(&user).Error)
			require.NoError(t, db.Create(&model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
			require.NoError(t, db.Create(&model.PasskeyCredential{UserID: user.Id, CredentialID: "retained-private-id", PublicKey: "fixture"}).Error)
			args := []string{"-reset-admin-2fa", "-user-id", strconv.Itoa(user.Id), "-confirm"}
			if clear {
				args = append(args, "-clear-admin-passkeys")
			}
			output, err := runAdminRecoveryMain(t, directory, path, args)
			require.NoError(t, err, string(output))
			assert.Contains(t, string(output), "Administrator authentication recovery committed")
			assert.NotContains(t, string(output), "retained-private-id")
			assert.False(t, db.Migrator().HasTable(&model.Option{}))
			assert.False(t, db.Migrator().HasTable(&model.Setup{}))
			var result struct{ AuthVersion int64 }
			require.NoError(t, db.Model(&model.User{}).Select("auth_version").First(&result, user.Id).Error)
			assert.EqualValues(t, 5, result.AuthVersion)
			var factors, passkeys int64
			require.NoError(t, db.Model(&model.TwoFA{}).Count(&factors).Error)
			require.NoError(t, db.Model(&model.PasskeyCredential{}).Count(&passkeys).Error)
			assert.Zero(t, factors)
			if clear {
				assert.Zero(t, passkeys)
			} else {
				assert.EqualValues(t, 1, passkeys)
			}
		})
	}
}
