package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	invoiceapi "github.com/QuantumNous/new-api/pkg/invoice"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func invoiceWebhookFixture(t *testing.T, handler http.HandlerFunc) (*gorm.DB, model.InvoiceConfig) {
	t.Helper()
	db, _, cfg := setupInvoiceService(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	cfg.APIBaseURL = server.URL
	var err error
	cfg.APIKeyCiphertext, err = sealCryptoPayment([]byte("fixture-api-key"), "invoice-api:"+invoiceapi.BaseURLOrigin(server.URL))
	require.NoError(t, err)
	cfg.WebhookSecretCiphertext, err = sealCryptoPayment([]byte("old-secret"), "invoice-webhook:"+invoiceapi.BaseURLOrigin(server.URL))
	require.NoError(t, err)
	require.NoError(t, db.Save(&cfg).Error)
	previous := constant.TrustedRedirectDomains
	constant.TrustedRedirectDomains = []string{"invoice-app.example"}
	t.Cleanup(func() { constant.TrustedRedirectDomains = previous })
	return db, cfg
}

func TestInvoiceWebhookOneTimeSecretPersistsBehindLeaseAndIsNotReturned(t *testing.T) {
	const callback = "https://invoice-app.example/api/invoice/webhook"
	db, cfg := invoiceWebhookFixture(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPut, r.Method)
		assert.Equal(t, "/api/v1/webhook", r.URL.Path)
		assert.Equal(t, "Bearer fixture-api-key", r.Header.Get("Authorization"))
		// The provider HTTP call runs after the short database transaction has
		// committed its lease, so a single-connection database remains readable.
		current, err := model.ReadInvoiceConfig(r.Context())
		require.NoError(t, err)
		assert.NotEmpty(t, current.WebhookLeaseOwner)
		changed := current
		changed.APIBaseURL = "https://different-issuer.example"
		_, err = SaveInvoiceConfig(r.Context(), InvoiceConfigUpdate{Configuration: changed, APIKey: "other-key"})
		assert.ErrorIs(t, err, model.ErrInvoiceConflict)
		_, _ = w.Write([]byte(`{"url":"https://invoice-app.example/api/invoice/webhook","enabled":true,"secret":"one-time-secret"}`))
	})
	out, err := SaveInvoiceUpstreamWebhook(context.Background(), cfg.Version, callback, true)
	require.NoError(t, err)
	assert.Empty(t, out.Secret)
	stored, err := model.ReadInvoiceConfig(context.Background())
	require.NoError(t, err)
	assert.Equal(t, cfg.Version+1, stored.Version)
	assert.Empty(t, stored.WebhookLeaseOwner)
	assert.Zero(t, stored.WebhookLeaseUntil)
	assert.Equal(t, callback, stored.WebhookURL)
	secret, err := openCryptoPayment(stored.WebhookSecretCiphertext, "invoice-webhook:"+invoiceapi.BaseURLOrigin(stored.APIBaseURL))
	require.NoError(t, err)
	assert.Equal(t, "one-time-secret", string(secret))
	encoded, err := common.Marshal(stored)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "one-time-secret")
	assert.NotContains(t, string(encoded), stored.WebhookSecretCiphertext)
	assert.NotNil(t, db)
}

func TestInvoiceWebhookPersistenceFailureIsNotReportedAsSuccess(t *testing.T) {
	const callback = "https://invoice-app.example/api/invoice/webhook"
	var requests atomic.Int32
	db, cfg := invoiceWebhookFixture(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"url":"https://invoice-app.example/api/invoice/webhook","enabled":true,"secret":"replacement-secret"}`))
	})
	injected := errors.New("fixture database failure")
	var attempts atomic.Int32
	name := "invoice-fixture:webhook-secret-persistence"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
		if values, ok := tx.Statement.Dest.(map[string]any); ok && values["webhook_secret_ciphertext"] != nil {
			attempts.Add(1)
			tx.AddError(injected)
		}
	}))
	out, err := SaveInvoiceUpstreamWebhook(context.Background(), cfg.Version, callback, true)
	require.Error(t, err)
	assert.Nil(t, out)
	assert.EqualValues(t, 3, attempts.Load())
	assert.EqualValues(t, 1, requests.Load())
	require.NoError(t, db.Callback().Update().Remove(name))
	stored, err := model.ReadInvoiceConfig(context.Background())
	require.NoError(t, err)
	assert.Equal(t, cfg.Version, stored.Version)
	assert.Equal(t, cfg.WebhookSecretCiphertext, stored.WebhookSecretCiphertext)
	// Explicit repair after the expired lease performs one new configuration
	// request; no background code blindly resends the uncertain original one.
	require.NoError(t, db.Model(&model.InvoiceConfig{}).Where("id = 1").Update("webhook_lease_until", time.Now().Add(-time.Minute).Unix()).Error)
	out, err = SaveInvoiceUpstreamWebhook(context.Background(), cfg.Version, callback, true)
	require.NoError(t, err)
	assert.Empty(t, out.Secret)
	assert.EqualValues(t, 2, requests.Load())
}

func TestInvoiceWebhookEnabledResponseRequiresItsNewSecret(t *testing.T) {
	_, cfg := invoiceWebhookFixture(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"url":"https://invoice-app.example/api/invoice/webhook","enabled":true}`))
	})
	_, err := SaveInvoiceUpstreamWebhook(context.Background(), cfg.Version, "https://invoice-app.example/api/invoice/webhook", true)
	require.ErrorIs(t, err, model.ErrInvoiceConflict)
	stored, err := model.ReadInvoiceConfig(context.Background())
	require.NoError(t, err)
	assert.Equal(t, cfg.Version, stored.Version)
	assert.Equal(t, cfg.WebhookSecretCiphertext, stored.WebhookSecretCiphertext)
}
