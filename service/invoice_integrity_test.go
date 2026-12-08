package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	invoiceapi "github.com/QuantumNous/new-api/pkg/invoice"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInvoiceSnapshotRejectsChangedDocumentFields(t *testing.T) {
	db, user, _ := setupInvoiceService(t)
	row := model.InvoiceRequest{UserID: user.Id, InvoiceNo: "INV-document-integrity", IdempotencyKey: "document-integrity", Status: model.InvoiceSubmitting, Version: 1, UpstreamOrigin: "https://issuer.example", InvoiceAmountCNY: "100.00", BuyerName: "Fixture Buyer", BuyerTaxID: "fixture-tax-id", Category: "normal", Seller: "default", TaxRate: "6%", ItemName: "Technical services", Specification: "Usage", Unit: "Service", Remark: "First line\nSecond line"}
	require.NoError(t, db.Create(&row).Error)
	for _, test := range []struct {
		name   string
		mutate func(*invoiceapi.CreateInvoiceRequest)
	}{
		{"buyer", func(r *invoiceapi.CreateInvoiceRequest) { r.Buyer.Name = "Another buyer" }},
		{"tax identifier", func(r *invoiceapi.CreateInvoiceRequest) { r.Buyer.TaxID = "another-id" }},
		{"amount", func(r *invoiceapi.CreateInvoiceRequest) { r.Amount = "99" }},
		{"category", func(r *invoiceapi.CreateInvoiceRequest) { r.Category = "special" }},
		{"seller", func(r *invoiceapi.CreateInvoiceRequest) { r.Seller = "tech" }},
		{"tax rate", func(r *invoiceapi.CreateInvoiceRequest) { r.TaxRate = "EXEMPT" }},
		{"item", func(r *invoiceapi.CreateInvoiceRequest) { r.Item = "Another item" }},
		{"specification", func(r *invoiceapi.CreateInvoiceRequest) { r.Specification = "Another specification" }},
		{"unit", func(r *invoiceapi.CreateInvoiceRequest) { r.Unit = "Another unit" }},
		{"remark", func(r *invoiceapi.CreateInvoiceRequest) { r.Remark = "Another remark" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := invoiceUpstreamRequest(row)
			test.mutate(&request)
			_, err := applyInvoiceSnapshot(context.Background(), row, &invoiceapi.InvoiceSnapshot{ID: "issued-fixture", Request: request, Status: model.InvoiceCompleted}, "", 0)
			require.ErrorIs(t, err, model.ErrInvoiceConflict)
		})
	}
	stored, err := model.GetInvoice(context.Background(), row.ID, user.Id)
	require.NoError(t, err)
	assert.Equal(t, model.InvoiceSubmitting, stored.Status)
	request := invoiceUpstreamRequest(row)
	request.Amount = "100.000"
	stored, err = applyInvoiceSnapshot(context.Background(), row, &invoiceapi.InvoiceSnapshot{ID: "issued-fixture", Request: request, Status: model.InvoiceCompleted}, "", 0)
	require.NoError(t, err)
	assert.Equal(t, model.InvoiceCompleted, stored.Status)
	assert.True(t, InvoiceAdminReasonValid("First line\nSecond line\tNote"))
	assert.False(t, InvoiceAdminReasonValid("Bad\x00reason"))
}

func TestInvoiceDownloadRechecksRedFlushAfterFetchingBytes(t *testing.T) {
	db, user, _ := setupInvoiceService(t)
	row := model.InvoiceRequest{UserID: user.Id, InvoiceNo: "INV-download-race", IdempotencyKey: "download-race", Status: model.InvoiceCompleted, Version: 1, Downloadable: true, RedFlushStatus: "NONE", UpstreamID: "issued-fixture"}
	require.NoError(t, db.Create(&row).Error)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/api/v1/invoices/INV-download-race/download", r.URL.Path)
		assert.Equal(t, "Bearer fixture-original-key", r.Header.Get("Authorization"))
		_, err := model.ApplyInvoiceSnapshot(r.Context(), model.InvoiceSnapshotUpdate{InvoiceNo: row.InvoiceNo, UpstreamID: row.UpstreamID, Status: model.InvoiceCompleted, RedFlushStatus: "COMPLETED"})
		require.NoError(t, err)
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("%PDF-fixture"))
	}))
	defer server.Close()
	row.UpstreamOrigin = server.URL
	var err error
	row.UpstreamAPIKeyCiphertext, err = sealCryptoPayment([]byte("fixture-original-key"), invoiceRequestCredentialPurpose(row.ID, row.UpstreamOrigin))
	require.NoError(t, err)
	require.NoError(t, db.Save(&row).Error)
	file, latest, err := DownloadInvoice(context.Background(), row.ID, user.Id, "pdf")
	require.ErrorIs(t, err, model.ErrInvoiceConflict)
	assert.Nil(t, file)
	assert.Equal(t, "COMPLETED", latest.RedFlushStatus)
	assert.False(t, latest.Downloadable)
}
