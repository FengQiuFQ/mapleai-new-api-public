package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	invoiceapi "github.com/QuantumNous/new-api/pkg/invoice"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupInvoiceService(t *testing.T) (*gorm.DB, model.User, model.InvoiceConfig) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sql, err := db.DB()
	require.NoError(t, err)
	sql.SetMaxOpenConns(1)
	oldDB, oldSecret, oldRedis := model.DB, common.CryptoSecret, common.RedisEnabled
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldClient := invoiceClient
	model.DB, common.CryptoSecret, common.RedisEnabled = db, "invoice-fixture-secret", false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	invoiceClient = invoiceapi.NewClientForTest()
	t.Setenv("CRYPTO_SECRET", "invoice-fixture-secret")
	t.Cleanup(func() {
		model.DB, common.CryptoSecret, common.RedisEnabled = oldDB, oldSecret, oldRedis
		common.SetDatabaseTypes(oldMain, oldLog)
		invoiceClient = oldClient
		invoiceOptionsCache.Lock()
		invoiceOptionsCache.key = ""
		invoiceOptionsCache.Unlock()
		assert.NoError(t, sql.Close())
	})
	for _, table := range append([]any{&model.User{}, &model.TopUp{}, &model.Redemption{}, &model.SubscriptionOrder{}, &model.PaymentRefundSourceLock{}}, model.InvoiceMigrationModels()...) {
		require.NoError(t, db.AutoMigrate(table))
	}
	user := model.User{Username: "invoice-service", AffCode: "invoice-service", Password: "unused", Status: common.UserStatusEnabled, Quota: 4000000}
	require.NoError(t, db.Create(&user).Error)
	cfg, err := model.ReadInvoiceConfig(context.Background())
	require.NoError(t, err)
	return db, user, cfg
}

func TestInvoiceServiceUnknownSubmissionSyncsOriginalWithoutRecreate(t *testing.T) {
	db, user, cfg := setupInvoiceService(t)
	creates, syncs := 0, 0
	var submitted invoiceapi.CreateInvoiceRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer private-fixture-key", r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/api/v1/options":
			_, _ = w.Write([]byte(`{"rates":{"EXEMPT":"0"},"tax_rates":{"default_normal":["EXEMPT"]}}`))
		case "/api/v1/invoices":
			creates++
			require.NoError(t, common.DecodeJsonBody(r.Body, &submitted))
			w.WriteHeader(http.StatusGatewayTimeout)
		default:
			if r.Method == http.MethodPost {
				syncs++
				body, err := common.Marshal(invoiceapi.InvoiceSnapshot{ID: "upstream-id", Request: submitted, Status: model.InvoiceCompleted, Downloadable: true, RedFlushStatus: "NONE"})
				require.NoError(t, err)
				_, _ = w.Write(body)
			} else {
				w.WriteHeader(404)
			}
		}
	}))
	defer server.Close()
	cfg.Enabled, cfg.APIBaseURL = true, server.URL
	var err error
	cfg.APIKeyCiphertext, err = sealCryptoPayment([]byte("private-fixture-key"), "invoice-api:"+invoiceapi.BaseURLOrigin(cfg.APIBaseURL))
	require.NoError(t, err)
	require.NoError(t, db.Save(&cfg).Error)
	code := model.Redemption{Key: "12345678901234567890123456789012", Name: "fixture", Status: common.RedemptionCodeStatusUsed, Quota: 500000, UsedUserId: user.Id, RedeemedTime: 1, InvoiceSourceType: "balance", InvoiceAmountCNY: "100.00"}
	require.NoError(t, db.Create(&code).Error)
	input := InvoiceSubmitInput{InvoicePreviewInput: InvoicePreviewInput{SourceIDs: []string{"redeem:1"}, Category: "normal", Seller: "default", TaxRate: "EXEMPT"}, IdempotencyKey: "invoice-idempotency-fixture", BuyerName: "Fixture Buyer"}
	preview, err := PreviewInvoice(context.Background(), user.Id, input.InvoicePreviewInput)
	require.NoError(t, err)
	assert.Equal(t, "1.00", preview.FeeAmountCNY)
	assert.Equal(t, 500000, preview.FeeQuota)
	row, replay, err := SubmitInvoice(context.Background(), user.Id, input)
	require.NoError(t, err)
	assert.False(t, replay)
	_, err = ApproveInvoice(context.Background(), row.ID, row.Version, user.Id)
	require.Error(t, err)
	row, err = model.GetInvoice(context.Background(), row.ID, user.Id)
	require.NoError(t, err)
	assert.Equal(t, model.InvoiceUnknown, row.Status)
	_, err = ApproveInvoice(context.Background(), row.ID, row.Version, user.Id)
	require.ErrorIs(t, err, model.ErrInvoiceConflict)
	assert.Equal(t, 1, creates)
	row, err = SyncInvoice(context.Background(), row.ID, user.Id)
	require.NoError(t, err)
	assert.Equal(t, model.InvoiceCompleted, row.Status)
	assert.Equal(t, 1, syncs)
	assert.Equal(t, 1, creates)
	_, replay, err = SubmitInvoice(context.Background(), user.Id, input)
	require.NoError(t, err)
	assert.True(t, replay)
	// A later switch to a different issuer account must not retarget a previously
	// issued invoice or expose its original key in responses.
	cfg.APIBaseURL = "https://another-issuer.example"
	_, err = SaveInvoiceConfig(context.Background(), InvoiceConfigUpdate{Configuration: cfg, APIKey: "new-account-key"})
	require.NoError(t, err)
	row, err = SyncInvoice(context.Background(), row.ID, user.Id)
	require.NoError(t, err)
	assert.Equal(t, 2, syncs)
	assert.Equal(t, 1, creates)
	encoded, err := common.Marshal(row)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "private-fixture-key")
	assert.NotContains(t, string(encoded), row.UpstreamAPIKeyCiphertext)
	other := row
	other.ID++
	_, err = invoiceRequestRuntime(context.Background(), other)
	require.ErrorIs(t, err, model.ErrInvoiceConflict)
}

func TestInvoiceConfigCredentialOriginAndUnknownClaimFence(t *testing.T) {
	db, user, cfg := setupInvoiceService(t)
	cfg.Enabled, cfg.APIBaseURL = true, "https://invoice.example"
	saved, err := SaveInvoiceConfig(context.Background(), InvoiceConfigUpdate{Configuration: cfg, APIKey: "private-one", WebhookSecret: "webhook-one"})
	require.NoError(t, err)
	encoded, err := common.Marshal(saved)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "private-one")
	assert.NotContains(t, string(encoded), "v1:")
	changed := saved
	changed.APIBaseURL = "https://another.example"
	changed.Enabled = false
	next, err := SaveInvoiceConfig(context.Background(), InvoiceConfigUpdate{Configuration: changed})
	require.NoError(t, err)
	assert.Empty(t, next.APIKeyCiphertext)
	assert.Empty(t, next.WebhookSecretCiphertext)
	next.Enabled = true
	next, err = SaveInvoiceConfig(context.Background(), InvoiceConfigUpdate{Configuration: next, APIKey: "new-account-key"})
	require.NoError(t, err)
	row := model.InvoiceRequest{UserID: user.Id, InvoiceNo: "INV-unknown-config", IdempotencyKey: "unknown-config-key", Status: model.InvoiceUnknown, Version: 2, UpstreamOrigin: next.APIBaseURL}
	require.NoError(t, db.Create(&row).Error)
	_, err = SaveInvoiceConfig(context.Background(), InvoiceConfigUpdate{Configuration: next, APIKey: "rotate-while-unknown"})
	require.ErrorIs(t, err, model.ErrInvoiceConflict)
	next.APIBaseURL = "https://third.example"
	_, err = SaveInvoiceConfig(context.Background(), InvoiceConfigUpdate{Configuration: next, APIKey: "new-account-key"})
	require.ErrorIs(t, err, model.ErrInvoiceConflict)
	next.APIBaseURL = row.UpstreamOrigin
	for _, status := range []string{model.InvoiceQueued, model.InvoicePending} {
		require.NoError(t, db.Model(&row).Update("status", status).Error)
		_, err = SaveInvoiceConfig(context.Background(), InvoiceConfigUpdate{Configuration: next, APIKey: "different-account-key"})
		require.ErrorIs(t, err, model.ErrInvoiceConflict)
	}
}

func TestInvoiceOperationBindsExactPayloadAndTenantIsRejected(t *testing.T) {
	one, err := InvoiceOperation("configure", 0, 1, []byte(`{"api_key":"first"}`))
	require.NoError(t, err)
	two, err := InvoiceOperation("configure", 0, 1, []byte(`{"api_key":"second"}`))
	require.NoError(t, err)
	a, err := BindVerificationOperation(one)
	require.NoError(t, err)
	b, err := BindVerificationOperation(two)
	require.NoError(t, err)
	assert.NotEqual(t, a.ContextHash, b.ContextHash)
	assert.NotContains(t, string(one.Context), "first")
	_, err = InvoiceOperation("approve", 0, 1, []byte(`{}`))
	require.ErrorIs(t, err, ErrVerificationContextInvalid)
	ctx := WithSubsiteTenant(context.Background(), &SubsiteTenant{ID: 7})
	_, _, err = invoiceRuntimeConfig(ctx, true)
	require.True(t, errors.Is(err, model.ErrInvoiceDisabled))
}
