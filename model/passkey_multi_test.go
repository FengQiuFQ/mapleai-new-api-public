package model

import (
	"encoding/base64"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Match the released columns/indexes before named multi-credential support.
type legacySinglePasskey struct {
	ID              int     `gorm:"primaryKey"`
	UserID          int     `gorm:"uniqueIndex:idx_passkey_credentials_user_id;not null"`
	RPID            *string `gorm:"column:rp_id;type:varchar(253)"`
	CredentialID    string  `gorm:"type:varchar(512);uniqueIndex:idx_passkey_credentials_credential_id;not null"`
	PublicKey       string  `gorm:"type:text;not null"`
	AttestationType string  `gorm:"type:varchar(255)"`
	AAGUID          string  `gorm:"type:varchar(512)"`
	SignCount       uint32  `gorm:"default:0"`
	CloneWarning    bool
	UserPresent     bool
	UserVerified    bool
	BackupEligible  bool
	BackupState     bool
	Transports      string `gorm:"type:text"`
	Attachment      string `gorm:"type:varchar(32)"`
	LastUsedAt      *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
	DeletedAt       gorm.DeletedAt `gorm:"index:idx_passkey_credentials_deleted_at"`
}

func (legacySinglePasskey) TableName() string { return "passkey_credentials" }

func TestPasskeyMultiCredentialMigrationDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				if os.Getenv("TEST_MYSQL_DSN") == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(os.Getenv("TEST_MYSQL_DSN"))
			case "postgres":
				if os.Getenv("TEST_POSTGRES_DSN") == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(os.Getenv("TEST_POSTGRES_DSN"))
			}
			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })
			for _, scenario := range []string{"fresh", "upgrade"} {
				t.Run(scenario, func(t *testing.T) {
					require.NoError(t, db.Migrator().DropTable(&PasskeyCredential{}))
					var legacy legacySinglePasskey
					if scenario == "upgrade" {
						require.NoError(t, db.AutoMigrate(&legacySinglePasskey{}))
						rpID := "example.com"
						legacy = legacySinglePasskey{UserID: 71, RPID: &rpID, CredentialID: "legacy-credential", PublicKey: "legacy-public-key", SignCount: 47, CreatedAt: time.Now().UTC().Truncate(time.Second), AttestationType: "none", AAGUID: "legacy-aaguid", UserPresent: true, UserVerified: true, BackupEligible: true, BackupState: true, Transports: `["usb","internal"]`, Attachment: "platform"}
						require.NoError(t, db.Create(&legacy).Error)
					}
					for range 2 {
						require.NoError(t, MigratePasskeyCredentials(db))
					}
					if scenario == "upgrade" {
						var restored PasskeyCredential
						require.NoError(t, db.First(&restored, legacy.ID).Error)
						assert.Equal(t, legacy.UserID, restored.UserID)
						assert.Equal(t, legacy.CredentialID, restored.CredentialID)
						assert.Equal(t, legacy.PublicKey, restored.PublicKey)
						assert.Equal(t, legacy.SignCount, restored.SignCount)
						assert.Equal(t, legacy.RPID, restored.RPID)
						assert.True(t, legacy.CreatedAt.Equal(restored.CreatedAt))
						assert.Equal(t, "Passkey", restored.Name)
						assert.Equal(t, legacy.AttestationType, restored.AttestationType)
						assert.Equal(t, legacy.AAGUID, restored.AAGUID)
						assert.Equal(t, legacy.Transports, restored.Transports)
						assert.Equal(t, legacy.Attachment, restored.Attachment)
						assert.True(t, restored.UserVerified && restored.UserPresent && restored.BackupEligible && restored.BackupState)
					}
					first := PasskeyCredential{UserID: 71, CredentialID: scenario + "-first", PublicKey: "key-a", Name: "Phone"}
					second := PasskeyCredential{UserID: 71, CredentialID: scenario + "-second", PublicKey: "key-b", Name: "Security key"}
					require.NoError(t, db.Create(&first).Error)
					require.NoError(t, db.Create(&second).Error)
					require.Error(t, db.Create(&PasskeyCredential{UserID: 72, CredentialID: second.CredentialID, PublicKey: "other-key"}).Error, "credential ownership must remain globally unique")
					indexes, err := db.Migrator().GetIndexes(&PasskeyCredential{})
					require.NoError(t, err)
					for _, index := range indexes {
						if cols := index.Columns(); len(cols) == 1 && cols[0] == "user_id" {
							unique, _ := index.Unique()
							assert.False(t, unique)
						}
					}
				})
			}
			require.NoError(t, db.Migrator().DropTable(&PasskeyCredential{}))
		})
	}
}

func TestMultiplePasskeysKeepIndependentIdentityAndAssertionState(t *testing.T) {
	truncateTables(t)
	require.NoError(t, DB.AutoMigrate(&Option{}))
	previousSettings := *system_setting.GetPasskeySettings()
	previousServer := system_setting.ServerAddress
	domainKeys := map[string]any{"key": []string{"ServerAddress", "passkey.rp_id", "passkey.legacy_rp_ids", "passkey.origins"}}
	var previousOptions []Option
	require.NoError(t, DB.Where(domainKeys).Find(&previousOptions).Error)
	t.Cleanup(func() {
		*system_setting.GetPasskeySettings() = previousSettings
		system_setting.ServerAddress = previousServer
		require.NoError(t, DB.Where(domainKeys).Delete(&Option{}).Error)
		if len(previousOptions) > 0 {
			require.NoError(t, DB.Create(&previousOptions).Error)
		}
	})
	*system_setting.GetPasskeySettings() = system_setting.PasskeySettings{RPID: "example.com", Origins: "https://example.com"}
	system_setting.ServerAddress = "https://example.com"
	for _, option := range []Option{{Key: "ServerAddress", Value: "https://example.com"}, {Key: "passkey.rp_id", Value: "example.com"}, {Key: "passkey.legacy_rp_ids", Value: ""}, {Key: "passkey.origins", Value: "https://example.com"}} {
		require.NoError(t, DB.Save(&option).Error)
	}
	user := User{Username: "multi-passkey", AuthVersion: 1, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	first := &PasskeyCredential{UserID: user.Id, CredentialID: base64.StdEncoding.EncodeToString([]byte("first")), PublicKey: "first-key", Name: "Phone", SignCount: 4}
	second := &PasskeyCredential{UserID: user.Id, CredentialID: base64.StdEncoding.EncodeToString([]byte("second")), PublicKey: "second-key", Name: "Laptop", SignCount: 9}
	require.NoError(t, UpsertPasskeyCredentialWithAuthVersion(first))
	require.NoError(t, UpsertPasskeyCredentialWithAuthVersion(second))
	credentials, err := GetPasskeysByUserID(user.Id)
	require.NoError(t, err)
	require.Len(t, credentials, 2)
	assert.Equal(t, first.ID, credentials[0].ID)
	assert.Equal(t, uint32(4), credentials[0].SignCount)
	assert.Equal(t, second.ID, credentials[1].ID)
	updated := second.ToWebAuthnCredential()
	updated.Authenticator.SignCount = 10
	updated.Flags.UserVerified = true
	require.NoError(t, UpdatePasskeyAssertionState(user.Id, &updated, time.Now(), "example.com"))
	require.NoError(t, DB.First(first, first.ID).Error)
	require.NoError(t, DB.First(second, second.ID).Error)
	assert.Equal(t, uint32(4), first.SignCount)
	assert.Equal(t, uint32(10), second.SignCount)
	assert.Equal(t, "Laptop", second.Name)
	t.Run("reversed assertion completion", func(t *testing.T) {
		newerTime := time.Now().UTC().Truncate(time.Millisecond)
		newer := second.ToWebAuthnCredential()
		newer.Authenticator.SignCount, newer.Authenticator.CloneWarning = 20, true
		require.NoError(t, UpdatePasskeyAssertionState(user.Id, &newer, newerTime, "example.com"))
		delayed := updated
		delayed.Authenticator.SignCount, delayed.Authenticator.CloneWarning = 11, false
		require.NoError(t, UpdatePasskeyAssertionState(user.Id, &delayed, newerTime.Add(-time.Second), "example.com"))
		require.NoError(t, DB.First(second, second.ID).Error)
		assert.Equal(t, uint32(20), second.SignCount)
		assert.True(t, second.CloneWarning)
		require.NotNil(t, second.LastUsedAt)
		assert.WithinDuration(t, newerTime, *second.LastUsedAt, time.Millisecond)
		// A higher counter from an older snapshot must retain the sticky warning.
		newer.Authenticator.SignCount, newer.Authenticator.CloneWarning = 21, false
		require.NoError(t, UpdatePasskeyAssertionState(user.Id, &newer, newerTime.Add(time.Second), "example.com"))
		require.NoError(t, DB.First(second, second.ID).Error)
		assert.True(t, second.CloneWarning)
	})
	t.Run("concurrent assertion completion", func(t *testing.T) {
		start := make(chan struct{})
		failures := make(chan error, 8)
		var workers sync.WaitGroup
		baseTime := time.Now().UTC().Add(time.Minute).Truncate(time.Millisecond)
		for index := range 8 {
			workers.Add(1)
			go func() {
				defer workers.Done()
				assertion := updated
				assertion.Authenticator.SignCount = uint32(22 + index)
				<-start
				failures <- UpdatePasskeyAssertionState(user.Id, &assertion, baseTime.Add(time.Duration(index)*time.Second), "example.com")
			}()
		}
		close(start)
		workers.Wait()
		close(failures)
		for err := range failures {
			require.NoError(t, err)
		}
		require.NoError(t, DB.First(second, second.ID).Error)
		assert.Equal(t, uint32(29), second.SignCount)
		require.NotNil(t, second.LastUsedAt)
		assert.True(t, baseTime.Add(7*time.Second).Equal(*second.LastUsedAt))
	})
	require.Error(t, UpsertPasskeyCredentialWithAuthVersion(&PasskeyCredential{UserID: user.Id, CredentialID: second.CredentialID, PublicKey: "replacement"}))
	require.NoError(t, DB.First(&user, user.Id).Error)
	assert.EqualValues(t, 3, user.AuthVersion, "failed duplicate enrollment must roll back the version change")
	require.NoError(t, DeletePasskeyByUserIDWithAuthVersion(user.Id))
	credentials, err = GetPasskeysByUserID(user.Id)
	require.NoError(t, err)
	assert.Empty(t, credentials, "administrator reset revokes every credential")
}

func TestPasskeyNameAndPerCredentialRevokePreserveOtherCredentials(t *testing.T) {
	truncateTables(t)
	require.NoError(t, DB.AutoMigrate(&Option{}))
	domainKeys := map[string]any{"key": []string{"ServerAddress", "passkey.rp_id", "passkey.legacy_rp_ids", "passkey.origins"}}
	var previousOptions []Option
	require.NoError(t, DB.Where(domainKeys).Find(&previousOptions).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Where(domainKeys).Delete(&Option{}).Error)
		if len(previousOptions) > 0 {
			require.NoError(t, DB.Create(&previousOptions).Error)
		}
	})
	user := User{Username: "passkey-owner", AuthVersion: 1, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	session := UserSession{SID: "multi-passkey-session", UserID: user.Id, Version: 1, UserAuthVersion: 1, Status: UserSessionStatusActive, ExpiresAt: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, DB.Create(&session).Error)
	identity := AuthSessionIdentity{UserID: user.Id, SessionID: session.SID, UserAuthVersion: 1, SessionVersion: 1}
	first := PasskeyCredential{UserID: user.Id, CredentialID: "multi-first", PublicKey: "key-first", Name: "First"}
	second := PasskeyCredential{UserID: user.Id, CredentialID: "multi-second", PublicKey: "key-second", Name: "Second"}
	require.NoError(t, DB.Create(&first).Error)
	require.NoError(t, DB.Create(&second).Error)
	require.NoError(t, RenamePasskeyForSession(identity, second.ID, "  Laptop  "))
	require.NoError(t, DB.First(&second, second.ID).Error)
	assert.Equal(t, "Laptop", second.Name)
	require.ErrorIs(t, RenamePasskeyForSession(identity, second.ID+1000, "Other"), ErrPasskeyNotFound)
	require.Error(t, RenamePasskeyForSession(identity, second.ID, "\n"))
	require.NoError(t, RevokePasskeyForSession(identity, first.ID, AccountLoginMethods{Passkey: true}))
	credentials, err := GetPasskeysByUserID(user.Id)
	require.NoError(t, err)
	require.Len(t, credentials, 1)
	assert.Equal(t, second.ID, credentials[0].ID)
	require.NoError(t, DB.Model(&session).Updates(map[string]any{"user_auth_version": 2}).Error)
	identity.UserAuthVersion = 2
	require.ErrorIs(t, RevokePasskeyForSession(identity, second.ID, AccountLoginMethods{Passkey: true}), ErrLastLoginMethod)
	require.NoError(t, DB.First(&second, second.ID).Error)
}

func TestPasskeyRevokeKeepsAnAvailableRPBinding(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&Option{}))
	domainKeys := map[string]any{"key": []string{"ServerAddress", "passkey.rp_id", "passkey.legacy_rp_ids", "passkey.origins"}}
	var previousOptions []Option
	require.NoError(t, DB.Where(domainKeys).Find(&previousOptions).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Where(domainKeys).Delete(&Option{}).Error)
		if len(previousOptions) > 0 {
			require.NoError(t, DB.Create(&previousOptions).Error)
		}
	})
	for _, option := range []Option{{Key: "ServerAddress", Value: "https://example.com"}, {Key: "passkey.rp_id", Value: "example.com"}, {Key: "passkey.legacy_rp_ids", Value: "old.example.com"}, {Key: "passkey.origins", Value: "https://example.com,https://old.example.com"}} {
		require.NoError(t, DB.Save(&option).Error)
	}
	for _, test := range []struct {
		name, rpID string
		allowed    bool
	}{{"current", "example.com", true}, {"trusted legacy", "old.example.com", true}, {"unknown legacy", "", true}, {"removed", "removed.example.com", false}, {"different historical case", "Example.com", false}} {
		t.Run(test.name, func(t *testing.T) {
			truncateTables(t)
			user := User{Username: "rp-passkey-owner", AuthVersion: 1, Status: common.UserStatusEnabled}
			require.NoError(t, DB.Create(&user).Error)
			session := UserSession{SID: "rp-passkey-session", UserID: user.Id, Version: 1, UserAuthVersion: 1, Status: UserSessionStatusActive, ExpiresAt: time.Now().Add(time.Hour).Unix()}
			require.NoError(t, DB.Create(&session).Error)
			identity := AuthSessionIdentity{UserID: user.Id, SessionID: session.SID, UserAuthVersion: 1, SessionVersion: 1}
			currentRPID := "example.com"
			current := PasskeyCredential{UserID: user.Id, CredentialID: "rp-current", PublicKey: "key", RPID: &currentRPID}
			remaining := PasskeyCredential{UserID: user.Id, CredentialID: "rp-remaining", PublicKey: "other", RPID: &test.rpID}
			require.NoError(t, DB.Create(&current).Error)
			require.NoError(t, DB.Create(&remaining).Error)
			err := RevokePasskeyForSession(identity, current.ID, AccountLoginMethods{Passkey: true})
			if test.allowed {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrLastLoginMethod)
				require.NoError(t, DB.First(&current, current.ID).Error)
				require.NoError(t, DB.First(&user, user.Id).Error)
				assert.EqualValues(t, 1, user.AuthVersion)
			}
			require.NoError(t, DB.First(&remaining, remaining.ID).Error)
		})
	}
}
