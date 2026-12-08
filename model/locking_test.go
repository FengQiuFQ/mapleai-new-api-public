package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/utils/tests"
)

// lockForUpdate must emit FOR UPDATE on databases that support it and skip
// it on SQLite, where the syntax does not exist.
//
// The dummy dialector is used because SQLite drivers strip locking clauses
// from the generated SQL, which would mask what the helper itself does.
type namedLockingDialector struct {
	gorm.Dialector
	name string
}

func (d namedLockingDialector) Name() string { return d.name }

func TestLockForUpdateEmitsRowLock(t *testing.T) {
	originalMain, originalLog := common.MainDatabaseType(), common.LogDatabaseType()
	t.Cleanup(func() {
		common.SetDatabaseTypes(originalMain, originalLog)
	})
	for _, global := range []common.DatabaseType{common.DatabaseTypeMySQL, common.DatabaseTypePostgreSQL, common.DatabaseTypeSQLite} {
		common.SetDatabaseTypes(global, common.DatabaseTypeSQLite)
		for _, actual := range []string{"mysql", "postgres", "sqlite"} {
			t.Run(string(global)+"/actual-"+actual, func(t *testing.T) {
				db, err := gorm.Open(namedLockingDialector{Dialector: tests.DummyDialector{}, name: actual}, &gorm.Config{DryRun: true})
				require.NoError(t, err)
				var rows []Redemption
				sql := lockForUpdate(db).Where("id = ?", 1).Find(&rows).Statement.SQL.String()
				if actual == "sqlite" {
					assert.NotContains(t, sql, "FOR UPDATE")
				} else {
					assert.Contains(t, sql, "FOR UPDATE")
				}
			})
		}
	}
}
