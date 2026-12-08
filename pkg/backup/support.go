package backup

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"
)

// RuntimeConfig contains only backup-owned deployment values. Credentials are
// supplied by the application adapter and never returned by a management API.
type RuntimeConfig struct {
	Database             DatabaseConfig
	Backup               BackupConfig
	PersistentEncryption bool
}
type DatabaseConfig struct {
	// ConnectionString is supplied only to the child process environment. Keeping
	// it intact preserves libpq TLS verification, certificates and connection policy.
	ConnectionString string
	Host             string
	Port             int
	User             string
	Password         string
	DBName           string
	SSLMode          string
	Dialect          string
}
type BackupConfig struct {
	PgDumpPath       string
	ExcludeTableData []string
	AgeRecipients    []string
	MaxArchiveBytes  int64
}
type SettingRepository interface {
	GetValue(context.Context, string) (string, error)
	Set(context.Context, string, string) error
}
type SecretEncryptor interface {
	Encrypt(string) (string, error)
	Decrypt(string) (string, error)
}
type SettingCacheInvalidationBus interface {
	PublishSettingsChanged(context.Context) error
	SubscribeSettingsChanged(context.Context, func()) error
}
type LeaderLockCache interface {
	TryAcquireLeaderLock(context.Context, string, string, time.Duration) (bool, error)
	ReleaseLeaderLock(context.Context, string, string) error
}

const settingsInvalidationRetryMin = time.Second
const settingsInvalidationRetryMax = 30 * time.Second

var ErrSettingNotFound = errors.New("backup setting was not found")

// Error keeps public diagnostics independent of provider errors, credentials or
// filesystem paths. Controllers must use Code/Message rather than raw errors.
type Error struct {
	Code    string
	Message string
	Status  int
}

func (e *Error) Error() string          { return e.Message }
func badRequest(c, m string) *Error     { return &Error{c, m, http.StatusBadRequest} }
func notFound(c, m string) *Error       { return &Error{c, m, http.StatusNotFound} }
func conflict(c, m string) *Error       { return &Error{c, m, http.StatusConflict} }
func internalServer(c, m string) *Error { return &Error{c, m, http.StatusInternalServerError} }
func unavailable(c, m string) *Error    { return &Error{c, m, http.StatusServiceUnavailable} }
func BackgroundJobsDisabled() bool      { return false }

// A configured deployment always injects a database lease. Tests without a
// coordination backend remain single-process; a failing backend fails closed.
func tryAcquireSingletonLeaderLock(ctx context.Context, cache LeaderLockCache, _ *sql.DB, key, owner string, ttl time.Duration) (func(), bool) {
	if cache == nil {
		return func() {}, true
	}
	acquired, err := cache.TryAcquireLeaderLock(ctx, key, owner, ttl)
	if err != nil || !acquired {
		return nil, false
	}
	return func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = cache.ReleaseLeaderLock(c, key, owner)
	}, true
}
