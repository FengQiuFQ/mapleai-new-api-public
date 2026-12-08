package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/payment_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestCryptoPaymentAdminCredentialProjectionAndOwnership(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := payment_setting.DefaultCryptoPaymentConfig()
	cfg.SecretCiphertext = "opaque-sealed-credential"
	raw, err := common.Marshal(cfg)
	require.NoError(t, err)
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = map[string]string{payment_setting.CryptoPaymentOption: string(raw)}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})
	db, err := gorm.Open(sqlite.Open("file:crypto_controller_fixture?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	oldDB := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = oldDB; assert.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.CryptoPaymentOrder{}))
	order := model.CryptoPaymentOrder{ID: strings.Repeat("1", 32), UserID: 1, RequestKey: strings.Repeat("1", 64), ProviderSnapshot: "sealed-order-snapshot", Status: model.CryptoPaymentPending}
	require.NoError(t, db.Create(&order).Error)
	t.Run("root sees configured marker without ciphertext", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Set("id", 1)
		ctx.Set("role", common.RoleRootUser)
		GetAdminCryptoPaymentConfig(ctx)
		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Contains(t, recorder.Body.String(), `"secret_configured":true`)
		assert.NotContains(t, recorder.Body.String(), "opaque-sealed-credential")
		assert.NotContains(t, recorder.Body.String(), "secret_ciphertext")
	})
	t.Run("ordinary administrator cannot read merchant configuration", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Set("id", 2)
		ctx.Set("role", common.RoleAdminUser)
		GetAdminCryptoPaymentConfig(ctx)
		assert.Equal(t, http.StatusForbidden, recorder.Code)
	})
	t.Run("user cannot read another users payment order", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Set("id", 2)
		ctx.Params = gin.Params{{Key: "id", Value: order.ID}}
		GetSelfCryptoPayment(ctx)
		assert.Equal(t, http.StatusNotFound, recorder.Code)
		assert.NotContains(t, recorder.Body.String(), "sealed-order-snapshot")
	})
	t.Run("owner projection excludes provider snapshot", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Set("id", 1)
		ctx.Params = gin.Params{{Key: "id", Value: order.ID}}
		GetSelfCryptoPayment(ctx)
		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.NotContains(t, recorder.Body.String(), "sealed-order-snapshot")
		assert.NotContains(t, recorder.Body.String(), "provider_snapshot")
	})
}

func TestCryptoPaymentNotificationRejectsOversizedBodyBeforeLookup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/notify/invalid", strings.NewReader(strings.Repeat("x", (1<<20)+1)))
	ctx.Params = gin.Params{{Key: "id", Value: "invalid"}}
	NotifyCryptoPayment(ctx)
	assert.Equal(t, http.StatusBadRequest, recorder.Code)
	assert.Equal(t, "fail", recorder.Body.String())
}
