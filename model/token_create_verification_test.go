package model

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	sqlmysql "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type tokenCreateWitness struct {
	ID     int
	UserID int
}

// A separate database/schema also isolates models with explicit TableName methods.
func tokenCreateVerificationFixture(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	require.NoError(t, common.ConfigureAuthDataKey("1919191919191919191919191919191919191919191919191919191919191919"))
	var driver gorm.Dialector
	name := fmt.Sprintf("key_create_contract_%d", time.Now().UnixNano())
	if dialect == "sqlite" {
		driver = sqlite.Open(t.TempDir() + "/key_create.db?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_txlock=immediate")
	} else {
		dsnName := "TEST_MYSQL_DSN"
		if dialect == "postgres" {
			dsnName = "TEST_POSTGRES_DSN"
		}
		dsn := os.Getenv(dsnName)
		if dsn == "" {
			t.Skip(dsnName + " is not configured")
		}
		var adminDriver gorm.Dialector
		if dialect == "mysql" {
			adminDriver = mysql.Open(dsn)
		} else {
			adminDriver = postgres.Open(dsn)
		}
		admin, err := gorm.Open(adminDriver, &gorm.Config{})
		require.NoError(t, err)
		adminSQL, err := admin.DB()
		require.NoError(t, err)
		if dialect == "mysql" {
			require.NoError(t, admin.Exec("CREATE DATABASE "+name).Error)
			cfg, err := sqlmysql.ParseDSN(dsn)
			require.NoError(t, err)
			cfg.DBName = name
			driver = mysql.Open(cfg.FormatDSN())
			t.Cleanup(func() {
				require.NoError(t, admin.Exec("DROP DATABASE "+name).Error)
				require.NoError(t, adminSQL.Close())
			})
		} else {
			require.NoError(t, admin.Exec("CREATE SCHEMA "+name).Error)
			u, err := url.Parse(dsn)
			require.NoError(t, err)
			q := u.Query()
			q.Set("search_path", name)
			u.RawQuery = q.Encode()
			driver = postgres.Open(u.String())
			t.Cleanup(func() {
				require.NoError(t, admin.Exec("DROP SCHEMA "+name+" CASCADE").Error)
				require.NoError(t, adminSQL.Close())
			})
		}
	}
	db, err := gorm.Open(driver, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(8)
	previous, previousType := DB, common.MainDatabaseType()
	DB = db
	common.SetMainDatabaseType(common.DatabaseType(dialect))
	t.Cleanup(func() { DB = previous; common.SetMainDatabaseType(previousType); require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&User{}, &UserSession{}, &TwoFA{}, &PasskeyCredential{}, &TokenCreateVerificationPreference{}, &AuthFlow{}, &tokenCreateWitness{}))
	return db
}

func tokenCreateAccount(t *testing.T, db *gorm.DB, factors TokenCreateVerificationFactors) AuthSessionIdentity {
	t.Helper()
	name := fmt.Sprintf("cv%d", time.Now().UnixNano())
	u := User{Username: name, AffCode: name, Status: common.UserStatusEnabled, AuthVersion: 1, SubsiteID: 7}
	if factors.Password {
		u.Password = "fixture-hash-not-a-password"
	}
	require.NoError(t, db.Create(&u).Error)
	s := UserSession{SID: name, UserID: u.Id, SubsiteID: u.SubsiteID, Version: 1, UserAuthVersion: 1, Status: UserSessionStatusActive, ExpiresAt: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, db.Create(&s).Error)
	if factors.TwoFA {
		factor := TwoFA{UserId: u.Id, Secret: "fixture", IsEnabled: true}
		if factors.TwoFALocked {
			locked := time.Now().Add(time.Hour)
			factor.LockedUntil = &locked
		}
		require.NoError(t, db.Create(&factor).Error)
	}
	if factors.Passkey {
		require.NoError(t, db.Create(&PasskeyCredential{UserID: u.Id, CredentialID: name, PublicKey: "fixture"}).Error)
	}
	return AuthSessionIdentity{UserID: u.Id, SubsiteID: u.SubsiteID, SessionID: s.SID, UserAuthVersion: 1, SessionVersion: 1}
}

func tokenCreateProof(identity AuthSessionIdentity, scope, method string) *AuthFlowAuthorization {
	_, flow, err := CreateAuthFlow(AuthFlowCreate{Purpose: AuthFlowPurposeSecurityProof, UserId: identity.UserID, SubsiteID: identity.SubsiteID, SessionId: identity.SessionID, ExpiresAt: time.Now().Add(time.Minute)})
	if err != nil {
		panic(err)
	}
	return &AuthFlowAuthorization{AuthSessionIdentity: identity, ProofID: flow.Id, Scope: scope, ContextHash: "fixture-binding", Method: method}
}

func TestTokenCreateVerificationStrength(t *testing.T) {
	require.Equal(t, 2, TokenCreateVerificationStrength("on"))
	require.Equal(t, 1, TokenCreateVerificationStrength("auto"))
	require.Equal(t, 0, TokenCreateVerificationStrength("off"))
	for _, unknown := range []string{"", "ON", "unknown"} {
		require.Equal(t, 1, TokenCreateVerificationStrength(unknown))
	}
	mode, err := NormalizeTokenCreateVerificationMode(" ON ")
	require.NoError(t, err)
	require.Equal(t, "on", mode)
	_, err = NormalizeTokenCreateVerificationMode("other")
	require.ErrorIs(t, err, ErrTokenCreateVerificationMode)
}

func TestTokenCreateVerificationDatabaseMatrix(t *testing.T) {
	ctx := context.Background()
	enabled := TokenCreateVerificationAvailability{PasswordEnabled: true, PasskeyEnabled: true}
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := tokenCreateVerificationFixture(t, dialect)
			t.Run("all transitions preserve strength without proof", func(t *testing.T) {
				for _, from := range []string{"auto", "on", "off"} {
					for _, to := range []string{"auto", "on", "off"} {
						t.Run(from+"_to_"+to, func(t *testing.T) {
							identity := tokenCreateAccount(t, db, TokenCreateVerificationFactors{Password: true})
							require.NoError(t, db.Create(&TokenCreateVerificationPreference{UserID: identity.UserID, SubsiteID: identity.SubsiteID, Mode: from, Version: 1}).Error)
							change, err := SetTokenCreateVerificationPreference(ctx, identity, to, 1, nil, enabled)
							if TokenCreateVerificationStrength(to) < TokenCreateVerificationStrength(from) {
								require.ErrorIs(t, err, ErrTokenCreateVerificationRequired)
								change, err = SetTokenCreateVerificationPreference(ctx, identity, to, 1, tokenCreateProof(identity, "token.create.preference", "password"), enabled)
							}
							require.NoError(t, err)
							require.Equal(t, to, change.State.Mode)
							require.Equal(t, from != to, change.Changed)
							wantVersion := int64(1)
							if from != to {
								wantVersion++
							}
							require.Equal(t, wantVersion, change.State.Version)
						})
					}
				}
			})
			t.Run("missing record auto to off needs password and stale version writes nothing", func(t *testing.T) {
				identity := tokenCreateAccount(t, db, TokenCreateVerificationFactors{Password: true})
				state, err := GetTokenCreateVerificationState(ctx, identity, enabled)
				require.NoError(t, err)
				require.Equal(t, int64(0), state.Version)
				require.False(t, state.Required)
				_, err = SetTokenCreateVerificationPreference(ctx, identity, "off", 0, nil, enabled)
				require.ErrorIs(t, err, ErrTokenCreateVerificationRequired)
				var count int64
				require.NoError(t, db.Model(&TokenCreateVerificationPreference{}).Where("user_id = ?", identity.UserID).Count(&count).Error)
				require.Zero(t, count)
				_, err = SetTokenCreateVerificationPreference(ctx, identity, "on", 0, nil, enabled)
				require.NoError(t, err)
				_, err = SetTokenCreateVerificationPreference(ctx, identity, "off", 0, tokenCreateProof(identity, "token.create.preference", "password"), enabled)
				require.ErrorIs(t, err, ErrTokenCreateVerificationConflict)
			})
			t.Run("no factor never strands issuance but only auto is configurable", func(t *testing.T) {
				identity := tokenCreateAccount(t, db, TokenCreateVerificationFactors{})
				for _, mode := range []string{"on", "off"} {
					_, err := SetTokenCreateVerificationPreference(ctx, identity, mode, 0, nil, enabled)
					require.ErrorIs(t, err, ErrTokenCreateVerificationUnavailable)
				}
				require.NoError(t, db.Create(&TokenCreateVerificationPreference{UserID: identity.UserID, SubsiteID: identity.SubsiteID, Mode: "on", Version: 1}).Error)
				state, err := GetTokenCreateVerificationState(ctx, identity, enabled)
				require.NoError(t, err)
				require.False(t, state.Required)
				require.False(t, state.Configurable)
				_, err = SetTokenCreateVerificationPreference(ctx, identity, "auto", 1, nil, enabled)
				require.NoError(t, err)
				require.NoError(t, WithTokenCreateVerification(ctx, &TokenCreateAuthorization{Identity: identity, PreferenceVersion: 2, Availability: enabled}, func(tx *gorm.DB) error { return tx.Create(&tokenCreateWitness{UserID: identity.UserID}).Error }))
			})
			t.Run("auto strong factors and explicit invalid proof in off", func(t *testing.T) {
				for _, method := range []string{"2fa", "passkey"} {
					identity := tokenCreateAccount(t, db, TokenCreateVerificationFactors{TwoFA: method == "2fa", Passkey: method == "passkey"})
					auth := &TokenCreateAuthorization{Identity: identity, Availability: enabled}
					called := false
					fn := func(*gorm.DB) error { called = true; return nil }
					require.ErrorIs(t, WithTokenCreateVerification(ctx, auth, fn), ErrTokenCreateVerificationRequired)
					require.False(t, called)
					auth.Authorization = tokenCreateProof(identity, "token.create", method)
					require.NoError(t, WithTokenCreateVerification(ctx, auth, fn))
					require.True(t, called)
				}
				identity := tokenCreateAccount(t, db, TokenCreateVerificationFactors{Password: true})
				_, err := SetTokenCreateVerificationPreference(ctx, identity, "off", 0, tokenCreateProof(identity, "token.create.preference", "password"), enabled)
				require.NoError(t, err)
				auth := &TokenCreateAuthorization{Identity: identity, PreferenceVersion: 1, Availability: enabled, Authorization: tokenCreateProof(identity, "token.create", "2fa")}
				called := false
				require.ErrorIs(t, WithTokenCreateVerification(ctx, auth, func(*gorm.DB) error { called = true; return nil }), ErrTokenCreateVerificationRequired)
				require.False(t, called)
			})
			t.Run("locked enrolled factor stays required and wrong identity scope rejected", func(t *testing.T) {
				identity := tokenCreateAccount(t, db, TokenCreateVerificationFactors{TwoFA: true, TwoFALocked: true})
				state, err := GetTokenCreateVerificationState(ctx, identity, enabled)
				require.NoError(t, err)
				require.True(t, state.Required)
				require.True(t, state.Factors.TwoFALocked)
				auth := &TokenCreateAuthorization{Identity: identity, Availability: enabled, Authorization: tokenCreateProof(identity, "token.create", "2fa")}
				require.ErrorIs(t, WithTokenCreateVerification(ctx, auth, func(*gorm.DB) error { t.Fatal("locked factor authorized"); return nil }), ErrTokenCreateVerificationRequired)
				identity = tokenCreateAccount(t, db, TokenCreateVerificationFactors{Password: true})
				auth = &TokenCreateAuthorization{Identity: identity, Availability: enabled, Authorization: tokenCreateProof(identity, "token.create.preference", "password")}
				require.ErrorIs(t, WithTokenCreateVerification(ctx, auth, func(*gorm.DB) error { t.Fatal("wrong scope authorized"); return nil }), ErrTokenCreateVerificationRequired)
				auth.Authorization.Scope = "token.create"
				auth.Authorization.SessionID += "wrong"
				require.ErrorIs(t, WithTokenCreateVerification(ctx, auth, func(*gorm.DB) error { t.Fatal("wrong session authorized"); return nil }), ErrTokenCreateVerificationRequired)
			})
			t.Run("delayed create rechecks preference factors and active session with atomic rollback", func(t *testing.T) {
				identity := tokenCreateAccount(t, db, TokenCreateVerificationFactors{Password: true})
				auth := &TokenCreateAuthorization{Identity: identity, Availability: enabled}
				_, err := SetTokenCreateVerificationPreference(ctx, identity, "on", 0, nil, enabled)
				require.NoError(t, err)
				require.ErrorIs(t, WithTokenCreateVerification(ctx, auth, func(*gorm.DB) error { t.Fatal("stale preference issued"); return nil }), ErrTokenCreateVerificationConflict)
				auth.PreferenceVersion = 1
				auth.Authorization = tokenCreateProof(identity, "token.create", "password")
				sentinel := errors.New("issuance failed")
				err = WithTokenCreateVerification(ctx, auth, func(tx *gorm.DB) error {
					require.NoError(t, tx.Create(&tokenCreateWitness{UserID: identity.UserID}).Error)
					return sentinel
				})
				require.ErrorIs(t, err, sentinel)
				var count int64
				require.NoError(t, db.Model(&tokenCreateWitness{}).Where("user_id = ?", identity.UserID).Count(&count).Error)
				require.Zero(t, count)
				require.NoError(t, db.Model(&UserSession{}).Where("sid = ?", identity.SessionID).Update("status", UserSessionStatusRevoked).Error)
				require.ErrorIs(t, WithTokenCreateVerification(ctx, auth, func(*gorm.DB) error { t.Fatal("revoked session issued"); return nil }), ErrUserSessionInactive)
			})
			t.Run("factor enrollment after preparation and auto version ABA", func(t *testing.T) {
				identity := tokenCreateAccount(t, db, TokenCreateVerificationFactors{Password: true})
				auth := &TokenCreateAuthorization{Identity: identity, Availability: enabled}
				state, err := GetTokenCreateVerificationState(ctx, identity, enabled)
				require.NoError(t, err)
				require.False(t, state.Required)
				require.NoError(t, db.Create(&TwoFA{UserId: identity.UserID, Secret: "fixture", IsEnabled: true}).Error)
				require.ErrorIs(t, WithTokenCreateVerification(ctx, auth, func(*gorm.DB) error { t.Fatal("newly enrolled factor skipped"); return nil }), ErrTokenCreateVerificationRequired)
				_, err = SetTokenCreateVerificationPreference(ctx, identity, "on", 0, nil, enabled)
				require.NoError(t, err)
				change, err := SetTokenCreateVerificationPreference(ctx, identity, "auto", 1, tokenCreateProof(identity, "token.create.preference", "password"), enabled)
				require.NoError(t, err)
				require.Equal(t, int64(2), change.State.Version, "returning to auto keeps a durable version")
				auth.Authorization = tokenCreateProof(identity, "token.create", "password")
				require.ErrorIs(t, WithTokenCreateVerification(ctx, auth, func(*gorm.DB) error { t.Fatal("ABA reused missing-record version"); return nil }), ErrTokenCreateVerificationConflict)
			})
			t.Run("proof claim rolls back with mutation and concurrent replay wins once", func(t *testing.T) {
				identity := tokenCreateAccount(t, db, TokenCreateVerificationFactors{Passkey: true})
				proof := tokenCreateProof(identity, "token.create", "passkey")
				auth := &TokenCreateAuthorization{Identity: identity, Availability: enabled, Authorization: proof}
				failure := errors.New("fixture mutation failed")
				require.ErrorIs(t, WithTokenCreateVerification(ctx, auth, func(tx *gorm.DB) error {
					if err := tx.Create(&tokenCreateWitness{UserID: identity.UserID}).Error; err != nil {
						return err
					}
					return failure
				}), failure)
				var flow AuthFlow
				require.NoError(t, db.First(&flow, proof.ProofID).Error)
				require.Nil(t, flow.ConsumedAt)
				var count int64
				require.NoError(t, db.Model(&tokenCreateWitness{}).Where("user_id = ?", identity.UserID).Count(&count).Error)
				require.Zero(t, count)
				start := make(chan struct{})
				results := make(chan error, 4)
				var requests sync.WaitGroup
				for range 4 {
					requests.Go(func() {
						<-start
						results <- WithTokenCreateVerification(ctx, auth, func(tx *gorm.DB) error {
							return tx.Create(&tokenCreateWitness{UserID: identity.UserID}).Error
						})
					})
				}
				close(start)
				requests.Wait()
				close(results)
				wins := 0
				for err := range results {
					if err == nil {
						wins++
					} else {
						require.ErrorIs(t, err, ErrAuthFlowConsumed)
					}
				}
				require.Equal(t, 1, wins)
				require.NoError(t, db.Model(&tokenCreateWitness{}).Where("user_id = ?", identity.UserID).Count(&count).Error)
				require.EqualValues(t, 1, count)
			})
			t.Run("preference update and issuance serialize under user lock", func(t *testing.T) {
				identity := tokenCreateAccount(t, db, TokenCreateVerificationFactors{Password: true})
				entered, release := make(chan struct{}), make(chan struct{})
				issueDone := make(chan error, 1)
				go func() {
					issueDone <- WithTokenCreateVerification(ctx, &TokenCreateAuthorization{Identity: identity, Availability: enabled}, func(tx *gorm.DB) error {
						close(entered)
						<-release
						return tx.Create(&tokenCreateWitness{UserID: identity.UserID}).Error
					})
				}()
				<-entered
				updateDone := make(chan error, 1)
				go func() {
					_, err := SetTokenCreateVerificationPreference(ctx, identity, "on", 0, nil, enabled)
					updateDone <- err
				}()
				select {
				case err := <-updateDone:
					close(release)
					require.NoError(t, <-issueDone)
					t.Fatalf("preference passed live issuance lock: %v", err)
				case <-time.After(80 * time.Millisecond):
				}
				close(release)
				require.NoError(t, <-issueDone)
				require.NoError(t, <-updateDone)
				require.ErrorIs(t, WithTokenCreateVerification(ctx, &TokenCreateAuthorization{Identity: identity, Availability: enabled}, func(*gorm.DB) error { return errors.New("stale callback reached") }), ErrTokenCreateVerificationConflict)
			})
		})
	}
}
