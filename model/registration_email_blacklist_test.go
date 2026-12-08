package model

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestRegistrationEmailBlacklistUsesGmailOnlyAliasIdentity(t *testing.T) {
	for _, test := range []struct{ input, expected string }{
		{" A.B+news@GMAIL.com ", "ab@gmail.com"},
		{"a.b@googlemail.com.", "ab@gmail.com"},
		{"a.b+news@outlook.com", "a.b+news@outlook.com"},
		{"ab@outlook.com", "ab@outlook.com"},
		{"person@sub.gmail.com", "person@sub.gmail.com"},
		{"Person@Example.com", "person@example.com"},
		{"Name <ab@gmail.com>", ""},
		{"a@@example.com", ""},
		{"a\n@example.com", ""},
	} {
		assert.Equal(t, test.expected, RegistrationEmailIdentity(test.input), test.input)
	}
	saved, err := NormalizeRegistrationEmailBlacklist([]string{" A.B+news@gmail.com ", "a.b+news@gmail.com", "", "other@example.com."})
	require.NoError(t, err)
	assert.Equal(t, []string{"a.b+news@gmail.com", "other@example.com"}, saved)
	for _, invalid := range [][]string{{"valid@example.com", "bad"}, {strings.Repeat("a", 65) + "@example.com"}, make([]string, MaxRegistrationEmailBlacklistSize+1)} {
		_, err := NormalizeRegistrationEmailBlacklist(invalid)
		require.ErrorIs(t, err, ErrEmailBlacklistInput)
	}
}

func TestRegistrationEmailBlacklistDatabaseMatrix(t *testing.T) {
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
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "email_blacklist_test_"}})
			require.NoError(t, err)
			connection, err := db.DB()
			require.NoError(t, err)
			connection.SetMaxOpenConns(1)
			previousDB := DB
			common.OptionMapRWMutex.Lock()
			previousOptions := common.OptionMap
			common.OptionMap = map[string]string{}
			common.OptionMapRWMutex.Unlock()
			DB = db
			t.Cleanup(func() {
				assert.NoError(t, db.Migrator().DropTable(&Option{}, &User{}, &SystemTask{}))
				DB = previousDB
				common.OptionMapRWMutex.Lock()
				common.OptionMap = previousOptions
				common.OptionMapRWMutex.Unlock()
				assert.NoError(t, connection.Close())
			})
			require.NoError(t, db.Migrator().DropTable(&Option{}, &User{}, &SystemTask{}))
			require.NoError(t, db.AutoMigrate(&Option{}, &User{}, &SystemTask{}))
			saved, added, err := SetRegistrationEmailBlacklist([]string{"A.B@gmail.com", "a.b+suffix@outlook.com"})
			require.NoError(t, err)
			assert.Equal(t, saved, added)
			blocked, err := IsRegistrationEmailBlacklisted("ab+new@googlemail.com")
			require.NoError(t, err)
			assert.True(t, blocked)
			blocked, err = IsRegistrationEmailBlacklisted("a.b+different@outlook.com")
			require.NoError(t, err)
			assert.False(t, blocked)
			for index, fixture := range []struct {
				email        string
				role, status int
			}{
				{"ab+new@googlemail.com", common.RoleCommonUser, common.UserStatusEnabled},
				{"a.b+suffix@outlook.com", common.RoleCommonUser, common.UserStatusEnabled},
				{"ab@outlook.com", common.RoleCommonUser, common.UserStatusEnabled},
				{"a.b+different@outlook.com", common.RoleCommonUser, common.UserStatusEnabled},
				{"ab@gmail.com", common.RoleAdminUser, common.UserStatusEnabled},
				{"ab@gmail.com", common.RoleCommonUser, common.UserStatusDisabled},
			} {
				user := User{Username: strings.Repeat("x", index+1), AffCode: fmt.Sprint(index + 1), Email: fixture.email, Role: fixture.role, Status: fixture.status}
				require.NoError(t, DB.Create(&user).Error)
			}
			matches, err := FindActiveUsersByBlacklistedEmails(context.Background(), saved)
			require.NoError(t, err)
			require.Len(t, matches, 2)
			assert.Equal(t, "ab+new@googlemail.com", matches[0].Email)
			assert.Equal(t, "a.b+suffix@outlook.com", matches[1].Email)
			_, _, err = SetRegistrationEmailBlacklist([]string{"broken"})
			require.ErrorIs(t, err, ErrEmailBlacklistInput)
			retained, err := GetRegistrationEmailBlacklist()
			require.NoError(t, err)
			assert.Equal(t, saved, retained)
			_, _, err = SetRegistrationEmailBlacklist([]string{})
			require.NoError(t, err)
			blocked, err = IsRegistrationEmailBlacklisted("ab@gmail.com")
			require.NoError(t, err)
			assert.False(t, blocked, "clearing the option must immediately replace its cached index")
			common.OptionMapRWMutex.Lock()
			common.OptionMap[RegistrationEmailBlacklistOption] = `{"bad":"shape"}`
			common.OptionMapRWMutex.Unlock()
			_, err = IsRegistrationEmailBlacklisted("ab@gmail.com")
			require.ErrorIs(t, err, ErrEmailBlacklistPolicy, "corrupt policy is not treated as an empty blacklist")
			_, _, err = SetRegistrationEmailBlacklist([]string{})
			require.NoError(t, err, "an administrator can replace a corrupt policy")
		})
	}
}
