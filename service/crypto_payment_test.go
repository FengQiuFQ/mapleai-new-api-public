package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/payment_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func cryptoPaymentTestConfig() payment_setting.CryptoPaymentConfig {
	cfg := payment_setting.DefaultCryptoPaymentConfig()
	cfg.Enabled = true
	cfg.MerchantID = "merchant-fixture"
	cfg.APIBase = "https://upstream.example"
	cfg.NotifyURL = "https://site.example/api/crypto-payment/notify"
	cfg.ReturnURL = "https://site.example/wallet"
	cfg.SecretCiphertext = "sealed-fixture"
	return cfg
}

func cryptoPaymentSignedBody(t *testing.T, values map[string]any, secret string) []byte {
	t.Helper()
	values["signature"] = signEPUSDTPayload(values, secret)
	body, err := common.Marshal(values)
	require.NoError(t, err)
	return body
}

func TestCryptoPaymentProviderSignatureAndValidation(t *testing.T) {
	const secret = "fixture-secret"
	provider, err := NewEPUSDTPaymentProvider(cryptoPaymentTestConfig(), secret)
	require.NoError(t, err)
	t.Run("canonical protocol signing", func(t *testing.T) {
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte("amount=1.23&bool=true&pid=fixture"))
		assert.Equal(t, hex.EncodeToString(mac.Sum(nil)), signEPUSDTPayload(map[string]any{"pid": "fixture", "bool": true, "amount": 1.23, "signature": "ignored", "empty": "", "null": nil, "object": map[string]any{}}, secret))
	})
	base := func() map[string]any {
		return map[string]any{"pid": "merchant-fixture", "order_id": strings.Repeat("1", 32), "trade_id": "trade-fixture", "amount": 1.23, "status": float64(2), "token": "USDT"}
	}
	t.Run("signed payment accepted and tampering rejected", func(t *testing.T) {
		body := cryptoPaymentSignedBody(t, base(), secret)
		notification, err := provider.Verify(body)
		require.NoError(t, err)
		assert.True(t, notification.Paid)
		assert.Equal(t, "1.23", notification.Amount.String())
		_, err = provider.Verify([]byte(strings.Replace(string(body), "1.23", "9.23", 1)))
		require.Error(t, err)
		_, err = provider.Verify(append(body, []byte(` {}`)...))
		require.Error(t, err)
	})
	t.Run("another merchant never authenticates", func(t *testing.T) {
		values := base()
		values["pid"] = "another-merchant"
		_, err := provider.Verify(cryptoPaymentSignedBody(t, values, secret))
		require.Error(t, err)
	})
}

func TestCryptoPaymentProviderCheckoutBoundaries(t *testing.T) {
	const id = "11111111111111111111111111111111"
	var paymentURL string
	var statusCode = 200
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "check-status") {
			_, _ = io.WriteString(w, `{"status_code":200,"data":{"trade_id":"trade-1","status":2}}`)
			return
		}
		var payload map[string]any
		require.NoError(t, common.DecodeJsonBody(r.Body, &payload))
		signature, _ := payload["signature"].(string)
		assert.Equal(t, signEPUSDTPayload(payload, "fixture-secret"), signature)
		assert.Equal(t, "https://site.example/api/crypto-payment/notify/"+id, payload["notify_url"])
		if statusCode == 302 {
			w.Header().Set("Location", "https://other.example/credential-sink")
			w.WriteHeader(302)
			return
		}
		encoded, err := common.Marshal(map[string]any{"status_code": 200, "data": map[string]any{"trade_id": "trade-1", "order_id": id, "amount": 1.23, "payment_url": paymentURL}})
		require.NoError(t, err)
		_, _ = w.Write(encoded)
	}))
	defer server.Close()
	cfg := cryptoPaymentTestConfig()
	cfg.APIBase = server.URL
	provider, err := NewEPUSDTPaymentProvider(cfg, "fixture-secret")
	require.NoError(t, err)
	provider.client.Transport = server.Client().Transport
	paymentURL = "/checkout/1"
	checkout, err := provider.Create(context.Background(), id, "1.23")
	require.NoError(t, err)
	assert.Equal(t, server.URL+"/checkout/1", checkout.PaymentURL)
	paymentURL = "https://other.example/checkout/1"
	_, err = provider.Create(context.Background(), id, "1.23")
	require.Error(t, err)
	statusCode = 302
	_, err = provider.Create(context.Background(), id, "1.23")
	require.Error(t, err, "signed POST bodies must not follow redirects")
	status, err := provider.Status(context.Background(), "trade-1")
	require.NoError(t, err)
	assert.Equal(t, 2, status, "status-only confirmation is not a wallet credit")
}

func TestCryptoPaymentCredentialSealing(t *testing.T) {
	oldSecret := common.CryptoSecret
	common.CryptoSecret = "fixture-stable-key"
	t.Cleanup(func() { common.CryptoSecret = oldSecret })
	sealed, err := sealCryptoPayment([]byte("fixture-merchant-secret"), "merchant-secret")
	require.NoError(t, err)
	assert.NotContains(t, sealed, "fixture-merchant-secret")
	decoded, err := openCryptoPayment(sealed, "merchant-secret")
	require.NoError(t, err)
	assert.Equal(t, "fixture-merchant-secret", string(decoded))
	_, err = openCryptoPayment(sealed, "order:other")
	require.Error(t, err, "credential purpose binding prevents snapshot substitution")
	common.CryptoSecret = "different-stable-key"
	_, err = openCryptoPayment(sealed, "merchant-secret")
	require.Error(t, err)
}

func TestCryptoPaymentCallbackReceiptAndRecovery(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:crypto_callback_fixture?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldSecret := common.CryptoSecret
	oldRedis, oldBatch := common.RedisEnabled, common.BatchUpdateEnabled
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	model.DB, model.LOG_DB = db, nil
	common.CryptoSecret = "fixture-stable-key"
	common.RedisEnabled, common.BatchUpdateEnabled = false, false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.CryptoSecret = oldSecret
		common.RedisEnabled, common.BatchUpdateEnabled = oldRedis, oldBatch
		common.SetDatabaseTypes(oldMain, oldLog)
		assert.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.CryptoPaymentOrder{}, &model.CryptoPaymentReceipt{}))
	user := model.User{Username: "crypto-fixture", Status: common.UserStatusEnabled, Quota: common.MaxWalletQuota - 2}
	require.NoError(t, db.Create(&user).Error)
	cfg := cryptoPaymentTestConfig()
	cfg.SecretCiphertext, err = sealCryptoPayment([]byte("fixture-secret"), "merchant-secret")
	require.NoError(t, err)
	encoded, err := common.Marshal(cfg)
	require.NoError(t, err)
	const id = "11111111111111111111111111111111"
	snapshot, err := sealCryptoPayment(encoded, "order:"+id)
	require.NoError(t, err)
	order := model.CryptoPaymentOrder{ID: id, RequestKey: strings.Repeat("1", 64), UserID: user.Id, Provider: "epusdt", ProviderSnapshot: snapshot, Amount: "1.23", Currency: "USD", Token: "USDT", Network: "trc20", CreditQuota: 100, CreditUSD: "1.23", Status: model.CryptoPaymentExpired, CreatedAt: time.Now().Unix(), ExpiresAt: time.Now().Unix() - 1}
	require.NoError(t, db.Create(&order).Error)
	values := map[string]any{"pid": cfg.MerchantID, "order_id": id, "trade_id": "trade-callback", "amount": 1.23, "status": float64(2), "token": "USDT"}
	for _, change := range []struct {
		key   string
		value any
	}{{"amount", 1.24}, {"token", "OTHER"}, {"network", "other"}, {"currency", "EUR"}} {
		wrong := map[string]any{}
		for key, value := range values {
			wrong[key] = value
		}
		wrong[change.key] = change.value
		require.Error(t, ProcessCryptoPaymentNotification(context.Background(), id, cryptoPaymentSignedBody(t, wrong, "fixture-secret")), fmt.Sprintf("mismatched %s is rejected", change.key))
	}
	body := cryptoPaymentSignedBody(t, values, "fixture-secret")
	require.NoError(t, ProcessCryptoPaymentNotification(context.Background(), id, body), "receipt persists even when wallet is full")
	saved, err := model.GetCryptoPaymentOrder(id, user.Id)
	require.NoError(t, err)
	assert.Equal(t, model.CryptoPaymentPaid, saved.Status)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 10).Error)
	require.NoError(t, db.Model(&model.CryptoPaymentOrder{}).Where("id = ?", id).Update("next_retry_at", 0).Error)
	require.NoError(t, RunCryptoPaymentRecoveryPass(context.Background()))
	require.NoError(t, ProcessCryptoPaymentNotification(context.Background(), id, body), "signed callback replay is harmless")
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 110, user.Quota)
	saved, err = model.GetCryptoPaymentOrder(id, user.Id)
	require.NoError(t, err)
	assert.Equal(t, model.CryptoPaymentCompleted, saved.Status)
	serialized, err := common.Marshal(saved)
	require.NoError(t, err)
	assert.NotContains(t, string(serialized), snapshot)
	assert.NotContains(t, string(serialized), "fixture-secret")
}
