package model

import (
	"fmt"
	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"os"
	"strings"
	"testing"
	"time"
)

func subsiteIdentityDatabase(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	var driver gorm.Dialector
	switch dialect {
	case "sqlite":
		driver = sqlite.Open(":memory:")
	case "mysql":
		dsn := strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN"))
		if dsn == "" {
			t.Skip("TEST_MYSQL_DSN is not configured")
		}
		driver = mysql.Open(dsn)
	case "postgres":
		dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN is not configured")
		}
		driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
	}
	db, err := gorm.Open(driver, &gorm.Config{})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	connection.SetMaxOpenConns(1)
	t.Cleanup(func() { assert.NoError(t, connection.Close()) })
	name := fmt.Sprintf("subsite_identity_%d", time.Now().UnixNano())
	if dialect == "mysql" {
		require.NoError(t, db.Exec("CREATE DATABASE ?", clause.Table{Name: name}).Error)
		require.NoError(t, db.Exec("USE ?", clause.Table{Name: name}).Error)
		t.Cleanup(func() { assert.NoError(t, db.Exec("DROP DATABASE ?", clause.Table{Name: name}).Error) })
	} else if dialect == "postgres" {
		require.NoError(t, db.Exec("CREATE SCHEMA ?", clause.Table{Name: name}).Error)
		require.NoError(t, db.Exec("SET search_path TO ?", clause.Table{Name: name}).Error)
		t.Cleanup(func() { assert.NoError(t, db.Exec("DROP SCHEMA ? CASCADE", clause.Table{Name: name}).Error) })
	}
	versionQuery := "SELECT VERSION()"
	if dialect == "sqlite" {
		versionQuery = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database: %s %s", dialect, version)
	previousDB, previousType := DB, common.MainDatabaseType()
	DB = db
	common.SetMainDatabaseType(common.DatabaseType(dialect))
	t.Cleanup(func() { DB = previousDB; common.SetMainDatabaseType(previousType) })
	return db
}
