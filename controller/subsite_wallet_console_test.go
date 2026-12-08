package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSubsiteWalletGETHasNoWriteEffects(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	connection.SetMaxOpenConns(1)
	previous := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = previous; require.NoError(t, connection.Close()) })
	require.NoError(t, db.AutoMigrate(&model.SubsiteWallet{}))
	wallet := model.SubsiteWallet{SubsiteID: 321, FrozenCommission: 70, AvailableCommission: 10}
	require.NoError(t, db.Create(&wallet).Error)
	var writes atomic.Int32
	block := func(tx *gorm.DB) { writes.Add(1); tx.AddError(errors.New("GET attempted a write")) }
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register("fixture_get_write", block))
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("fixture_get_write", block))
	require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register("fixture_get_write", block))
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/subsite-admin/wallet", nil)
	c.Set("managed_subsite", &model.Subsite{ID: 321})
	GetSubsiteWallet(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Contains(t, recorder.Body.String(), `"success":true`)
	require.Contains(t, recorder.Body.String(), `"frozen_commission":70`)
	require.Contains(t, recorder.Body.String(), `"available_commission":10`)
	require.Zero(t, writes.Load())
}
