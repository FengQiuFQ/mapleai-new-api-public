package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	backupcore "github.com/QuantumNous/new-api/pkg/backup"
	mysqlconfig "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrBackupDisabled = errors.New("Backups are disabled in deployment settings")
var backupRuntime struct {
	sync.Mutex
	service *backupcore.BackupService
}

type backupSettings struct{}

func (backupSettings) GetValue(ctx context.Context, key string) (string, error) {
	value, _, err := model.LoadBackupSetting(ctx, key)
	return value, err
}
func (backupSettings) Set(ctx context.Context, key, value string) error {
	if lock := backupWriterLock(); lock != nil && !lock.Valid() {
		return ErrBackupMaintenance
	}
	if expected, ok := ctx.Value(backupExpectedRevisionKey{}).(backupExpectedRevision); ok && expected.key == key {
		return model.SaveBackupSettingAtRevision(ctx, key, value, expected.revision)
	}
	return model.SaveBackupSetting(ctx, key, value)
}

type backupEncryptor struct{}

func backupSecretAEAD() (cipher.AEAD, error) {
	if os.Getenv("CRYPTO_SECRET") == "" && os.Getenv("SESSION_SECRET") == "" {
		return nil, errors.New("persistent backup encryption is not configured")
	}
	sum := sha256.Sum256([]byte("mapleai:backup:v1:" + common.CryptoSecret))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func (backupEncryptor) Encrypt(plain string) (string, error) {
	aead, err := backupSecretAEAD()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return "v1:" + base64.RawURLEncoding.EncodeToString(aead.Seal(nonce, nonce, []byte(plain), []byte("backup-settings"))), nil
}
func (backupEncryptor) Decrypt(box string) (string, error) {
	if !strings.HasPrefix(box, "v1:") {
		return "", errors.New("backup credential envelope is invalid")
	}
	aead, err := backupSecretAEAD()
	if err != nil {
		return "", err
	}
	sealed, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(box, "v1:"))
	if err != nil || len(sealed) < aead.NonceSize() {
		return "", errors.New("backup credential envelope is invalid")
	}
	plain, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], []byte("backup-settings"))
	if err != nil {
		return "", errors.New("backup credentials need replacement")
	}
	return string(plain), nil
}

type backupLeaderLease struct{}

func (backupLeaderLease) TryAcquireLeaderLock(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	return model.ClaimBackupLease(ctx, name, owner, ttl)
}
func (backupLeaderLease) ReleaseLeaderLock(ctx context.Context, name, owner string) error {
	return model.ReleaseBackupLease(ctx, name, owner)
}
func BackupEnabled() bool { return common.GetEnvOrDefaultBool("BACKUP_ENABLED", false) }
func BackupRestoreAllowed() bool {
	allowed, _ := BackupRestoreStatus()
	return allowed
}

func backupOperationContextLease(ctx context.Context) (context.Context, func(), error) {
	ctx, releaseOperation, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return ctx, nil, err
	}
	releaseDatabase, err := backupOperationLease(ctx)
	if err != nil {
		releaseOperation()
		return ctx, nil, err
	}
	return ctx, func() { releaseDatabase(); releaseOperation() }, nil
}
func backupOperationLease(ctx context.Context) (func(), error) {
	owner := uuid.NewString()
	acquired, err := model.ClaimBackupLease(ctx, "backup-operation", owner, 35*time.Minute)
	if err != nil {
		return nil, err
	}
	if !acquired {
		return nil, model.ErrBackupLeaseBusy
	}
	release := func() {
		if lock := backupWriterLock(); lock != nil && !lock.Valid() {
			return
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = model.ReleaseBackupLease(ctx, "backup-operation", owner)
	}
	if expected, ok := ctx.Value(backupExpectedRevisionKey{}).(backupExpectedRevision); ok {
		_, revision, err := model.LoadBackupSetting(ctx, expected.key)
		if err != nil || revision != expected.revision {
			release()
			if err != nil {
				return nil, err
			}
			return nil, model.ErrBackupRevisionConflict
		}
	}
	return release, nil
}
func backupConfigAndDumper() (*backupcore.RuntimeConfig, backupcore.DBDumper, error) {
	sqlDB, err := model.DB.DB()
	if err != nil {
		return nil, nil, err
	}
	cfg := &backupcore.RuntimeConfig{PersistentEncryption: os.Getenv("CRYPTO_SECRET") != "" || os.Getenv("SESSION_SECRET") != ""}
	cfg.Database.Dialect = model.DB.Dialector.Name()
	cfg.Database.DBName = "mapleai"
	cfg.Backup.PgDumpPath = os.Getenv("BACKUP_PG_DUMP_PATH")
	cfg.Backup.MaxArchiveBytes = int64(common.GetEnvOrDefault("BACKUP_MAX_ARCHIVE_BYTES", 10<<30))
	if raw := strings.TrimSpace(os.Getenv("BACKUP_AGE_RECIPIENTS")); raw != "" {
		cfg.Backup.AgeRecipients, err = backupcore.NormalizeAndValidateBackupAgeRecipients(strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }))
		if err != nil {
			return nil, nil, err
		}
	}
	switch cfg.Database.Dialect {
	case "sqlite":
		path, err := backupSQLitePath()
		if err != nil {
			return nil, nil, err
		}
		return cfg, &backupcore.SQLiteDumper{DB: sqlDB, Path: path, Binary: os.Getenv("BACKUP_SQLITE_BINARY"), RestoreGuard: beginBackupRestoreMaintenance}, nil
	case "mysql":
		parsed, e := mysqlconfig.ParseDSN(os.Getenv("SQL_DSN"))
		if e != nil || parsed.DBName == "" {
			return nil, nil, errors.New("MySQL backup connection is invalid")
		}
		cfg.Database.DBName = parsed.DBName
		return cfg, &backupcore.MySQLDumper{DB: sqlDB, Schema: parsed.DBName, RestoreGuard: beginBackupRestoreMaintenance}, nil
	case "postgres":
		parsed, e := pgx.ParseConfig(os.Getenv("SQL_DSN"))
		if e != nil {
			return nil, nil, errors.New("PostgreSQL backup connection is invalid")
		}
		cfg.Database.Host = parsed.Host
		cfg.Database.Port = int(parsed.Port)
		cfg.Database.User = parsed.User
		cfg.Database.Password = parsed.Password
		cfg.Database.DBName = parsed.Database
		cfg.Database.ConnectionString = os.Getenv("SQL_DSN")
		if parsed.TLSConfig == nil {
			cfg.Database.SSLMode = "disable"
		} else {
			cfg.Database.SSLMode = "require"
		}
		return cfg, &backupMaintenanceDumper{DBDumper: backupcore.NewPgDumper(cfg, sqlDB)}, nil
	default:
		return nil, nil, errors.New("database engine is not supported by backups")
	}
}

type backupMaintenanceDumper struct{ backupcore.DBDumper }

func (d *backupMaintenanceDumper) DumpWithOptions(ctx context.Context, opts backupcore.BackupDumpOptions) (io.ReadCloser, error) {
	return d.DBDumper.(backupcore.ScopedDBDumper).DumpWithOptions(ctx, opts)
}
func (d *backupMaintenanceDumper) Restore(ctx context.Context, src io.Reader) (result error) {
	finish, err := beginBackupRestoreMaintenance(ctx)
	if err != nil {
		return err
	}
	defer func() { finish(result) }()
	return d.DBDumper.Restore(ctx, src)
}
func GetBackupService() (*backupcore.BackupService, error) {
	if !BackupEnabled() {
		return nil, ErrBackupDisabled
	}
	backupRuntime.Lock()
	defer backupRuntime.Unlock()
	if backupRuntime.service != nil {
		return backupRuntime.service, nil
	}
	cfg, dumper, err := backupConfigAndDumper()
	if err != nil {
		return nil, err
	}
	instance := backupcore.NewBackupService(backupSettings{}, cfg, backupEncryptor{}, backupcore.NewS3BackupStoreFactory(), dumper)
	instance.OperationContextLease = backupOperationContextLease
	instance.RestoreOperationLease = backupOperationLease
	instance.RestoreMaintenance = enterBackupRestoreSession
	sqlDB, _ := model.DB.DB()
	instance.SetLeaderLock(backupLeaderLease{}, sqlDB)
	backupRuntime.service = instance
	return instance, nil
}
func StartBackupWorker(ctx context.Context) error {
	if !BackupEnabled() {
		return nil
	}
	instance, err := GetBackupService()
	if err != nil {
		return err
	}
	instance.SetLifetime(ctx)
	instance.Start()
	go func() { <-ctx.Done(); _ = instance.StopAndWait(context.Background()) }()
	return nil
}

// StopBackupWorker must complete before the database writer process lock is
// released. A deadline error is not a successful writer shutdown.
func StopBackupWorker(ctx context.Context) error {
	backupRuntime.Lock()
	instance := backupRuntime.service
	backupRuntime.Unlock()
	if instance == nil {
		return nil
	}
	return instance.StopAndWait(ctx)
}

func BackupSettingsRevision(ctx context.Context, action string) (int64, error) {
	key := ""
	switch action {
	case "s3_config", "test_s3":
		key = "backup_s3_config"
	case "github_config", "test_github":
		key = "backup_github_config"
	case "schedule", "create":
		key = "backup_schedule"
	default:
		key = "backup_records"
	}
	_, revision, err := model.LoadBackupSetting(ctx, key)
	return revision, err
}
