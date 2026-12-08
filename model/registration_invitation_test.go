package model

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestRegistrationInvitationDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(filepath.Join(t.TempDir(), "invitations.db") + "?_pragma=busy_timeout(10000)&_txlock=immediate")
			case "mysql":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}
			config := &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "reg_inv_test_"}}
			db, err := gorm.Open(driver, config)
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			previousDB, previousType := DB, common.MainDatabaseType()
			common.OptionMapRWMutex.Lock()
			optionMapWasNil := common.OptionMap == nil
			if optionMapWasNil {
				common.OptionMap = make(map[string]string)
			}
			previousRequired, hadRequired := common.OptionMap[RegistrationInvitationRequiredOption]
			common.OptionMap[RegistrationInvitationRequiredOption] = "true"
			common.OptionMapRWMutex.Unlock()
			DB = db
			common.SetMainDatabaseType(common.DatabaseType(dialect))
			initCol()
			t.Cleanup(func() {
				assert.NoError(t, db.Migrator().DropTable(&RegistrationInvitation{}, &Option{}, &User{}))
				DB = previousDB
				common.SetMainDatabaseType(previousType)
				initCol()
				common.OptionMapRWMutex.Lock()
				if optionMapWasNil {
					common.OptionMap = nil
				} else if hadRequired {
					common.OptionMap[RegistrationInvitationRequiredOption] = previousRequired
				} else {
					delete(common.OptionMap, RegistrationInvitationRequiredOption)
				}
				common.OptionMapRWMutex.Unlock()
				assert.NoError(t, sqlDB.Close())
			})
			require.NoError(t, db.Migrator().DropTable(&RegistrationInvitation{}, &Option{}, &User{}))
			require.NoError(t, db.AutoMigrate(&User{}, &Option{}))
			legacy := User{Username: "existing-before-invitations", AffCode: "old-aff", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default"}
			require.NoError(t, db.Create(&legacy).Error)
			require.NoError(t, db.Create(&Option{Key: "existing-option", Value: "preserved"}).Error)
			// A storage failure must not return usable, unpersisted codes.
			generated, err := GenerateRegistrationInvitations("before-migration", 1, 0, 1)
			require.Error(t, err)
			assert.Nil(t, generated)
			for range 2 {
				require.NoError(t, db.AutoMigrate(&User{}, &Option{}, &RegistrationInvitation{}))
			}
			var retained User
			require.NoError(t, db.First(&retained, legacy.Id).Error)
			assert.Equal(t, legacy.Username, retained.Username)
			var option Option
			require.NoError(t, db.Where(&Option{Key: "existing-option"}).First(&option).Error)
			assert.Equal(t, "preserved", option.Value)
			var version string
			query := "SELECT version()"
			if dialect == "sqlite" {
				query = "SELECT sqlite_version()"
			}
			require.NoError(t, db.Raw(query).Scan(&version).Error)
			t.Logf("database version: %s", version)

			t.Run("hash_only_batch_and_masked_listing", func(t *testing.T) {
				generated, err := GenerateRegistrationInvitations("launch batch", 2, 0, legacy.Id)
				require.NoError(t, err)
				require.Len(t, generated, 2)
				assert.NotEqual(t, generated[0].Code, generated[1].Code)
				for _, item := range generated {
					var stored RegistrationInvitation
					require.NoError(t, db.First(&stored, item.Invitation.Id).Error)
					assert.Equal(t, RegistrationInvitationDigest(item.Code), stored.CodeHash)
					assert.NotEqual(t, item.Code, stored.CodeHash)
					require.NoError(t, ValidateRegistrationInvitation(item.Code))
					require.NoError(t, ValidateRegistrationInvitation(item.Code))
					duplicate := stored
					duplicate.Id = 0
					assert.Error(t, db.Create(&duplicate).Error, "digest uniqueness survives repeated migration")
				}
				rows, total, err := ListRegistrationInvitations("launch batch", "active", 0, 20)
				require.NoError(t, err)
				assert.EqualValues(t, 2, total)
				serialized, err := common.Marshal(rows)
				require.NoError(t, err)
				for _, item := range generated {
					assert.NotContains(t, string(serialized), item.Code)
					assert.NotContains(t, string(serialized), item.Invitation.CodeHash)
					assert.Contains(t, string(serialized), item.Invitation.CodePrefix)
				}
			})

			t.Run("single_use_and_downstream_failure_rollback", func(t *testing.T) {
				generated, err := GenerateRegistrationInvitations("rollback", 1, 0, legacy.Id)
				require.NoError(t, err)
				code := generated[0].Code
				failure := errors.New("binding write failed")
				err = db.Transaction(func(tx *gorm.DB) error {
					user := User{Username: "rolled-back-account", AffCode: "rollback-aff"}
					if err := tx.Create(&user).Error; err != nil {
						return err
					}
					if err := ClaimRegistrationInvitationWithTx(tx, code, user.Id); err != nil {
						return err
					}
					return failure
				})
				assert.ErrorIs(t, err, failure)
				var count int64
				require.NoError(t, db.Model(&User{}).Where("username = ?", "rolled-back-account").Count(&count).Error)
				assert.Zero(t, count)
				require.NoError(t, ValidateRegistrationInvitation(code))
				err = db.Transaction(func(tx *gorm.DB) error {
					duplicate := User{Username: legacy.Username, AffCode: "duplicate-aff"}
					if err := tx.Create(&duplicate).Error; err != nil {
						return err
					}
					return ClaimRegistrationInvitationWithTx(tx, code, duplicate.Id)
				})
				require.Error(t, err)
				require.NoError(t, ValidateRegistrationInvitation(code))
				require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
					return ClaimRegistrationInvitationWithTx(tx, code, legacy.Id)
				}))
				assert.ErrorIs(t, ValidateRegistrationInvitation(code), ErrRegistrationInvitationInvalid)
				assert.ErrorIs(t, db.Transaction(func(tx *gorm.DB) error {
					return ClaimRegistrationInvitationWithTx(tx, code, legacy.Id)
				}), ErrRegistrationInvitationInvalid)
				failedUser := User{Username: "failed-invitation-account", AffCode: "bad-aff"}
				assert.ErrorIs(t, InsertUserWithRegistrationInvitation(&failedUser, 0, code), ErrRegistrationInvitationInvalid)
				require.NoError(t, db.Model(&User{}).Where("username = ?", failedUser.Username).Count(&count).Error)
				assert.Zero(t, count, "failed claim must roll back the real user insertion")
			})

			t.Run("disabled_mode_does_not_consume_code", func(t *testing.T) {
				generated, err := GenerateRegistrationInvitations("open registration", 1, 0, legacy.Id)
				require.NoError(t, err)
				common.OptionMapRWMutex.Lock()
				common.OptionMap[RegistrationInvitationRequiredOption] = "false"
				common.OptionMapRWMutex.Unlock()
				defer func() {
					common.OptionMapRWMutex.Lock()
					common.OptionMap[RegistrationInvitationRequiredOption] = "true"
					common.OptionMapRWMutex.Unlock()
				}()
				assert.False(t, RegistrationInvitationRequired())
				require.NoError(t, ClaimRegistrationInvitationWithTx(nil, generated[0].Code, legacy.Id))
				require.NoError(t, ClaimRegistrationInvitationWithTx(nil, "", legacy.Id))
				require.NoError(t, ValidateRegistrationInvitation(generated[0].Code))
			})

			t.Run("expiry_revocation_deletion_and_stale_edits", func(t *testing.T) {
				generated, err := GenerateRegistrationInvitations("management", 3, 0, legacy.Id)
				require.NoError(t, err)
				expired, revoked, deleted := generated[0], generated[1], generated[2]
				require.NoError(t, db.Model(&RegistrationInvitation{}).Where("id = ?", expired.Invitation.Id).Update("expires_at", time.Now().Unix()-1).Error)
				assert.ErrorIs(t, ValidateRegistrationInvitation(expired.Code), ErrRegistrationInvitationInvalid)
				require.NoError(t, UpdateRegistrationInvitation(revoked.Invitation.Id, 1, "revoked", RegistrationInvitationRevoked, 0))
				assert.ErrorIs(t, ValidateRegistrationInvitation(revoked.Code), ErrRegistrationInvitationInvalid)
				assert.ErrorIs(t, UpdateRegistrationInvitation(revoked.Invitation.Id, 1, "stale", RegistrationInvitationActive, 0), ErrRegistrationInvitationConflict)
				assert.ErrorIs(t, DeleteRegistrationInvitation(revoked.Invitation.Id, 1), ErrRegistrationInvitationConflict)
				require.NoError(t, UpdateRegistrationInvitation(revoked.Invitation.Id, 2, "reactivated", RegistrationInvitationActive, 0))
				require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
					return ClaimRegistrationInvitationWithTx(tx, revoked.Code, legacy.Id)
				}))
				assert.ErrorIs(t, UpdateRegistrationInvitation(revoked.Invitation.Id, 4, "claimed", RegistrationInvitationActive, 0), ErrRegistrationInvitationConflict)
				require.NoError(t, DeleteRegistrationInvitation(deleted.Invitation.Id, 1))
				assert.ErrorIs(t, ValidateRegistrationInvitation(deleted.Code), ErrRegistrationInvitationInvalid)
				rows, total, err := ListRegistrationInvitations("management", "expired", 0, 20)
				require.NoError(t, err)
				assert.EqualValues(t, 1, total)
				require.Len(t, rows, 1)
				assert.Equal(t, expired.Invitation.Id, rows[0].Id)
			})

			t.Run("independent_connections_commit_one_account", func(t *testing.T) {
				generated, err := GenerateRegistrationInvitations("race", 1, 0, legacy.Id)
				require.NoError(t, err)
				const workers = 4
				connections := make([]*gorm.DB, workers)
				for i := range workers {
					connections[i], err = gorm.Open(driver, config)
					require.NoError(t, err)
					pool, err := connections[i].DB()
					require.NoError(t, err)
					pool.SetMaxOpenConns(1)
					t.Cleanup(func() { assert.NoError(t, pool.Close()) })
				}
				start := make(chan struct{})
				results := make(chan error, workers)
				var wait sync.WaitGroup
				for i := range workers {
					wait.Go(func() {
						<-start
						results <- connections[i].Transaction(func(tx *gorm.DB) error {
							user := User{Username: fmt.Sprintf("race-user-%d", i), AffCode: fmt.Sprintf("race-aff-%d", i)}
							if err := tx.Create(&user).Error; err != nil {
								return err
							}
							return ClaimRegistrationInvitationDigestWithTx(tx, RegistrationInvitationDigest(generated[0].Code), user.Id)
						})
					})
				}
				close(start)
				wait.Wait()
				close(results)
				committed := 0
				for err := range results {
					if err == nil {
						committed++
					}
				}
				assert.Equal(t, 1, committed)
				var count int64
				require.NoError(t, db.Model(&User{}).Where("username LIKE ?", "race-user-%").Count(&count).Error)
				assert.EqualValues(t, 1, count, "losing claims must not leave orphan accounts")
				var claimed RegistrationInvitation
				require.NoError(t, db.First(&claimed, generated[0].Invitation.Id).Error)
				var winner User
				require.NoError(t, db.First(&winner, claimed.ClaimedUserId).Error)
				assert.True(t, strings.HasPrefix(winner.Username, "race-user-"))
				assert.Equal(t, RegistrationInvitationClaimed, claimed.Status)
				assert.EqualValues(t, 2, claimed.Version)
			})

			t.Run("invalid_generation_and_admission_inputs", func(t *testing.T) {
				for _, count := range []int{0, 101} {
					codes, err := GenerateRegistrationInvitations("invalid", count, 0, legacy.Id)
					assert.ErrorIs(t, err, ErrRegistrationInvitationInput)
					assert.Nil(t, codes)
				}
				for _, name := range []string{" ", strings.Repeat("名", 81)} {
					_, err := GenerateRegistrationInvitations(name, 1, 0, legacy.Id)
					assert.ErrorIs(t, err, ErrRegistrationInvitationInput)
				}
				_, err := GenerateRegistrationInvitations("expired", 1, time.Now().Unix()-1, legacy.Id)
				assert.ErrorIs(t, err, ErrRegistrationInvitationInput)
				assert.ErrorIs(t, ClaimRegistrationInvitationWithTx(db, "", legacy.Id), ErrRegistrationInvitationRequired)
				assert.ErrorIs(t, ClaimRegistrationInvitationWithTx(db, strings.Repeat("x", 129), legacy.Id), ErrRegistrationInvitationInvalid)
				assert.ErrorIs(t, ClaimRegistrationInvitationDigestWithTx(nil, strings.Repeat("a", 64), legacy.Id), ErrRegistrationInvitationInvalid)
			})
		})
	}
}
