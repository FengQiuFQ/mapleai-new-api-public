package service

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/go-redis/redis/v8"
	"github.com/joho/godotenv"
)

var ErrAdminRecoveryArguments = errors.New("administrator recovery requires only -reset-admin-2fa -user-id <positive ID> -confirm [-clear-admin-passkeys]")

// DispatchAdminRecovery consumes any recovery-related flag, including invalid
// or misplaced flags, before the caller can enter normal HTTP startup.
func DispatchAdminRecovery(args []string, run func(int, bool) error) (bool, error) {
	requested := false
	for _, arg := range args {
		name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if name == "reset-admin-2fa" || name == "user-id" || name == "confirm" || name == "clear-admin-passkeys" {
			requested = true
		}
	}
	if !requested {
		return false, nil
	}
	fs := flag.NewFlagSet("administrator recovery", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	enabled := fs.Bool("reset-admin-2fa", false, "")
	userID := fs.Int("user-id", 0, "")
	confirmed := fs.Bool("confirm", false, "")
	clearPasskeys := fs.Bool("clear-admin-passkeys", false, "")
	if err := fs.Parse(args); err != nil {
		return true, ErrAdminRecoveryArguments
	}
	passkeysRequested := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "clear-admin-passkeys" {
			passkeysRequested = true
		}
	})
	if !*enabled || *userID <= 0 || !*confirmed || fs.NArg() != 0 || run == nil || passkeysRequested && !*clearPasskeys {
		return true, ErrAdminRecoveryArguments
	}
	return true, run(*userID, *clearPasskeys)
}

func RunAdminRecovery(userID int, clearPasskeys bool, out io.Writer) error {
	_ = godotenv.Load(".env")
	common.ConfigureSQLitePathFromEnv()
	releaseWriter, err := InitializeBackupMaintenance()
	if err != nil {
		return err
	}
	defer releaseWriter()
	db, err := model.OpenAdminRecoveryDatabase()
	if err != nil {
		return errors.New("administrator recovery database connection failed")
	}
	sqlDB, err := db.DB()
	if err != nil {
		return errors.New("administrator recovery database connection failed")
	}
	defer func() { _ = sqlDB.Close() }()
	// Normal Redis initialization has not run on this CLI path. Durable
	// revocation uses the selected DB; Redis publication follows its commit.
	previousDB, previousRedis, previousRDB := model.DB, common.RedisEnabled, common.RDB
	model.DB, common.RedisEnabled = db, false
	defer func() { model.DB, common.RedisEnabled, common.RDB = previousDB, previousRedis, previousRDB }()
	result, err := model.ResetAdminFactorsForRecovery(db, userID, clearPasskeys)
	if err != nil {
		return err
	}
	// The database commit already happened. Publish cache state separately;
	// a cache outage must be reported as committed cleanup needing attention.
	cleanupErr := error(nil)
	if connection := strings.TrimSpace(os.Getenv("REDIS_CONN_STRING")); connection != "" {
		options, parseErr := redis.ParseURL(connection)
		if parseErr != nil {
			cleanupErr = parseErr
		} else {
			options.PoolSize, options.MinIdleConns = 1, 0
			options.DialTimeout, options.ReadTimeout, options.WriteTimeout = 3*time.Second, 3*time.Second, 3*time.Second
			client := redis.NewClient(options)
			defer func() { _ = client.Close() }()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cleanupErr = client.Ping(ctx).Err()
			if cleanupErr == nil {
				common.RDB, common.RedisEnabled = client, true
			}
		}
	}
	if cleanupErr == nil {
		cleanupErr = model.PublishUserAuthCache(userID)
	}
	message := fmt.Sprintf("Administrator authentication recovery committed. Sessions revoked: %d; access tokens revoked: %d; authorizations revoked: %d.\n", result.SessionsRevoked, result.TokensRevoked, result.AuthorizationsRevoked)
	if clearPasskeys {
		message += fmt.Sprintf("Removed %d Passkey credential(s). Enroll TOTP or a new Passkey after signing in.\n", result.PasskeysRemoved)
	} else {
		message += "Passkey credentials were retained.\n"
	}
	if cleanupErr != nil {
		message += "Warning: database recovery committed; authentication cache publication is incomplete. Verify current authentication state before another recovery attempt.\n"
	}
	_, err = io.WriteString(out, message)
	if err != nil {
		return fmt.Errorf("administrator recovery committed; output acknowledgement failed: %w", err)
	}
	return nil
}
