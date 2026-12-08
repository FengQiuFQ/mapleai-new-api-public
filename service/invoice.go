package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	invoiceapi "github.com/QuantumNous/new-api/pkg/invoice"
	"github.com/shopspring/decimal"
	"golang.org/x/sync/singleflight"
)

var invoiceClient = invoiceapi.NewClient()
var invoiceOptionsGroup singleflight.Group
var invoiceOptionsCache struct {
	sync.Mutex
	key     string
	until   time.Time
	options *invoiceapi.OptionsResponse
}

func invoiceOptions(ctx context.Context, cfg model.InvoiceConfig, key string) (*invoiceapi.OptionsResponse, error) {
	hash := sha256.Sum256([]byte(cfg.APIBaseURL + "\x00" + key))
	cacheKey := hex.EncodeToString(hash[:])
	invoiceOptionsCache.Lock()
	if invoiceOptionsCache.key == cacheKey && time.Now().Before(invoiceOptionsCache.until) {
		options := invoiceOptionsCache.options
		invoiceOptionsCache.Unlock()
		return options, nil
	}
	invoiceOptionsCache.Unlock()
	result := invoiceOptionsGroup.DoChan(cacheKey, func() (any, error) {
		c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		options, err := invoiceClient.GetOptions(c, cfg.APIBaseURL, key)
		if err == nil {
			invoiceOptionsCache.Lock()
			invoiceOptionsCache.key, invoiceOptionsCache.until, invoiceOptionsCache.options = cacheKey, time.Now().Add(5*time.Minute), options
			invoiceOptionsCache.Unlock()
		}
		return options, err
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case value := <-result:
		if value.Err != nil {
			return nil, errors.New("Invoice rates are temporarily unavailable")
		}
		return value.Val.(*invoiceapi.OptionsResponse), nil
	}
}

type InvoiceOptions struct {
	Enabled          bool                `json:"enabled"`
	DefaultItem      string              `json:"default_item"`
	MinAmountCNY     string              `json:"min_amount_cny"`
	SurchargePercent string              `json:"surcharge_percent"`
	CNYToBalanceRate string              `json:"cny_to_balance_rate"`
	UserBalance      int                 `json:"user_balance"`
	UpstreamRates    map[string]string   `json:"upstream_rates"`
	TaxRates         map[string][]string `json:"tax_rates"`
	ProcessingDays   string              `json:"processing_days"`
}

func GetInvoiceOptions(ctx context.Context, userID int) (InvoiceOptions, error) {
	out := InvoiceOptions{UpstreamRates: map[string]string{}, TaxRates: map[string][]string{}}
	cfg, key, err := invoiceRuntimeConfig(ctx, true)
	if errors.Is(err, model.ErrInvoiceDisabled) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var user model.User
	if err := model.DB.WithContext(ctx).Select("id", "quota", "subsite_id").First(&user, userID).Error; err != nil {
		return out, err
	}
	if user.SubsiteID != 0 {
		return out, nil
	}
	options, err := invoiceOptions(ctx, cfg, key)
	if err != nil {
		return out, err
	}
	out.Enabled, out.DefaultItem, out.MinAmountCNY, out.SurchargePercent, out.CNYToBalanceRate, out.UserBalance = true, cfg.DefaultItem, cfg.MinAmountCNY, cfg.SurchargePercent, cfg.CNYToBalanceRate, user.Quota
	out.ProcessingDays = options.ProcessingDays
	for rate, value := range options.Rates {
		if value.Exponent() >= -8 && value.Exponent() <= 4 && value.Coefficient().BitLen() <= 64 && !value.IsNegative() && value.LessThanOrEqual(decimal.NewFromInt(100)) {
			out.UpstreamRates[rate] = value.String()
		}
	}
	for combo, rates := range options.TaxRates {
		for _, rate := range rates {
			if _, ok := out.UpstreamRates[rate]; ok {
				out.TaxRates[combo] = append(out.TaxRates[combo], rate)
			}
		}
	}
	return out, nil
}

type InvoicePreviewInput struct {
	SourceIDs []string `json:"source_ids"`
	Category  string   `json:"category"`
	Seller    string   `json:"seller"`
	TaxRate   string   `json:"tax_rate"`
}
type InvoiceSubmitInput struct {
	InvoicePreviewInput
	IdempotencyKey string `json:"idempotency_key"`
	BuyerName      string `json:"buyer_name"`
	BuyerTaxID     string `json:"buyer_tax_id"`
	ItemName       string `json:"item_name"`
	Specification  string `json:"specification"`
	Unit           string `json:"unit"`
	Remark         string `json:"remark"`
}
type InvoicePreview struct {
	SourceIDs         []string `json:"source_ids"`
	InvoiceAmountCNY  string   `json:"invoice_amount_cny"`
	FeeAmountCNY      string   `json:"fee_amount_cny"`
	FeeQuota          int      `json:"fee_quota"`
	RemainingQuota    int      `json:"remaining_quota"`
	SufficientBalance bool     `json:"sufficient_balance"`
}

func invoiceSelection(ctx context.Context, userID int, input *InvoicePreviewInput) (model.InvoiceConfig, decimal.Decimal, error) {
	cfg, key, err := invoiceRuntimeConfig(ctx, true)
	if err != nil {
		return cfg, decimal.Zero, err
	}
	input.SourceIDs, err = model.NormalizeInvoiceSourceIDs(input.SourceIDs)
	if err != nil {
		return cfg, decimal.Zero, err
	}
	input.Category = strings.ToLower(strings.TrimSpace(input.Category))
	if input.Category == "" {
		input.Category = "normal"
	}
	input.Seller = strings.ToLower(strings.TrimSpace(input.Seller))
	if input.Seller == "" {
		input.Seller = "default"
	}
	input.TaxRate = strings.TrimSpace(input.TaxRate)
	if input.TaxRate == "" && input.Category == "normal" {
		input.TaxRate = "EXEMPT"
	}
	if input.Category != "normal" && input.Category != "special" || input.Seller != "default" && input.Seller != "tech" {
		return cfg, decimal.Zero, model.ErrInvoiceInput
	}
	options, err := invoiceOptions(ctx, cfg, key)
	if err != nil {
		return cfg, decimal.Zero, err
	}
	allowed := false
	for _, candidate := range options.TaxRates[input.Seller+"_"+input.Category] {
		if strings.EqualFold(candidate, input.TaxRate) {
			input.TaxRate = candidate
			allowed = true
			break
		}
	}
	rate, ok := options.Rates[input.TaxRate]
	if !allowed || !ok || rate.Exponent() < -8 || rate.Exponent() > 4 || rate.Coefficient().BitLen() > 64 || rate.IsNegative() || rate.GreaterThan(decimal.NewFromInt(100)) {
		return cfg, decimal.Zero, model.ErrInvoiceInput
	}
	surcharge, err := decimal.NewFromString(cfg.SurchargePercent)
	if err != nil {
		return cfg, decimal.Zero, err
	}
	return cfg, rate.Add(surcharge), nil
}

func PreviewInvoice(ctx context.Context, userID int, input InvoicePreviewInput) (InvoicePreview, error) {
	var out InvoicePreview
	cfg, rate, err := invoiceSelection(ctx, userID, &input)
	if err != nil {
		return out, err
	}
	sources, err := model.ReadInvoiceSources(ctx, userID, cfg, input.SourceIDs)
	if err != nil {
		return out, err
	}
	amount := decimal.Zero
	for _, source := range sources {
		if !source.Eligible {
			return out, model.ErrInvoiceConflict
		}
		value, err := decimal.NewFromString(source.AmountCNY)
		if err != nil {
			return out, err
		}
		amount = amount.Add(value)
	}
	minimum, err := decimal.NewFromString(cfg.MinAmountCNY)
	if err != nil || amount.LessThan(minimum) || amount.GreaterThan(decimal.RequireFromString(model.InvoiceMaximumAmountCNY)) {
		return out, model.ErrInvoiceInput
	}
	fee := amount.Mul(rate).Div(decimal.NewFromInt(100)).Round(2)
	balanceRate, _ := decimal.NewFromString(cfg.CNYToBalanceRate)
	quota, err := common.WalletQuotaFromDecimalStrict(fee.Mul(balanceRate).Mul(decimal.NewFromFloat(common.QuotaPerUnit)).Ceil())
	if err != nil {
		return out, err
	}
	var user model.User
	if err := model.DB.WithContext(ctx).Select("id", "quota").First(&user, userID).Error; err != nil {
		return out, err
	}
	return InvoicePreview{SourceIDs: input.SourceIDs, InvoiceAmountCNY: amount.StringFixed(2), FeeAmountCNY: fee.StringFixed(2), FeeQuota: quota, RemainingQuota: user.Quota - quota, SufficientBalance: user.Quota >= quota}, nil
}

func SubmitInvoice(ctx context.Context, userID int, input InvoiceSubmitInput) (model.InvoiceRequest, bool, error) {
	var empty model.InvoiceRequest
	cfg, rate, err := invoiceSelection(ctx, userID, &input.InvoicePreviewInput)
	if err != nil {
		return empty, false, err
	}
	for _, field := range []struct {
		value string
		limit int
	}{{input.BuyerName, 200}, {input.BuyerTaxID, 64}, {input.ItemName, 200}, {input.Specification, 200}, {input.Unit, 32}} {
		if !validInvoiceText(field.value, field.limit) {
			return empty, false, model.ErrInvoiceInput
		}
	}
	if !validInvoiceMultilineText(input.Remark, 500) {
		return empty, false, model.ErrInvoiceInput
	}
	input.BuyerName = strings.TrimSpace(input.BuyerName)
	input.BuyerTaxID = strings.TrimSpace(input.BuyerTaxID)
	input.ItemName = strings.TrimSpace(input.ItemName)
	if input.ItemName == "" {
		input.ItemName = cfg.DefaultItem
	}
	if input.BuyerName == "" || input.Category == "special" && input.BuyerTaxID == "" || len(input.IdempotencyKey) < 16 || len(input.IdempotencyKey) > 64 {
		return empty, false, model.ErrInvoiceInput
	}
	for _, r := range input.IdempotencyKey {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return empty, false, model.ErrInvoiceInput
		}
	}
	raw, err := common.Marshal(input)
	if err != nil {
		return empty, false, err
	}
	hash := sha256.Sum256(raw)
	no, err := model.NewInvoiceNo()
	if err != nil {
		return empty, false, err
	}
	row := model.InvoiceRequest{InvoiceNo: no, UserID: userID, IdempotencyKey: input.IdempotencyKey, PayloadHash: hex.EncodeToString(hash[:]), BuyerName: input.BuyerName, BuyerTaxID: input.BuyerTaxID, Category: input.Category, Seller: input.Seller, TaxRate: input.TaxRate, ItemName: input.ItemName, Specification: input.Specification, Unit: input.Unit, Remark: input.Remark}
	row, replay, err := model.CreateInvoiceRequest(ctx, model.InvoiceCreateInput{Request: row, SourceIDs: input.SourceIDs, ConfigVersion: cfg.Version, UserFeeRate: rate})
	if err == nil {
		row, err = model.GetInvoice(ctx, row.ID, userID)
	}
	return row, replay, err
}

func invoiceUpstreamRequest(row model.InvoiceRequest) invoiceapi.CreateInvoiceRequest {
	return invoiceapi.CreateInvoiceRequest{OrderID: row.InvoiceNo, Buyer: invoiceapi.Buyer{Name: row.BuyerName, TaxID: row.BuyerTaxID}, Amount: row.InvoiceAmountCNY, Item: row.ItemName, Category: row.Category, Seller: row.Seller, TaxRate: row.TaxRate, Specification: row.Specification, Unit: row.Unit, Remark: row.Remark}
}

func applyInvoiceSnapshot(ctx context.Context, row model.InvoiceRequest, snapshot *invoiceapi.InvoiceSnapshot, eventID string, sequence int64) (model.InvoiceRequest, error) {
	if snapshot == nil || snapshot.Request.OrderID != row.InvoiceNo || snapshot.Request.Buyer != invoiceUpstreamRequest(row).Buyer {
		return row, model.ErrInvoiceConflict
	}
	amount, err := decimal.NewFromString(snapshot.Request.Amount)
	want, _ := decimal.NewFromString(row.InvoiceAmountCNY)
	if err != nil || len(snapshot.Request.Amount) > 80 || amount.Exponent() < -8 || amount.Exponent() > 12 || amount.Coefficient().BitLen() > 128 || !amount.Equal(want) {
		return row, model.ErrInvoiceConflict
	}
	expected := invoiceUpstreamRequest(row)
	expected.Amount = snapshot.Request.Amount // Decimal value was compared above.
	if snapshot.Request != expected {
		return row, model.ErrInvoiceConflict
	}
	return model.ApplyInvoiceSnapshot(ctx, model.InvoiceSnapshotUpdate{InvoiceNo: row.InvoiceNo, UpstreamID: snapshot.ID, Status: snapshot.Status, RedFlushStatus: snapshot.RedFlushStatus, Downloadable: snapshot.Downloadable, Refunded: snapshot.Refunded, EventID: eventID, Sequence: sequence})
}

func ApproveInvoice(ctx context.Context, id int, version int64, operator int) (model.InvoiceRequest, error) {
	cfg, key, err := invoiceRuntimeConfig(ctx, false)
	if err != nil {
		return model.InvoiceRequest{}, err
	}
	sealed, err := sealCryptoPayment([]byte(key), invoiceRequestCredentialPurpose(id, cfg.APIBaseURL))
	if err != nil {
		return model.InvoiceRequest{}, err
	}
	row, err := model.ClaimInvoiceSubmission(ctx, id, version, operator, cfg.APIBaseURL, cfg.Version, sealed)
	if err != nil {
		return row, err
	}
	snapshot, err := invoiceClient.CreateInvoice(ctx, cfg.APIBaseURL, key, invoiceUpstreamRequest(row))
	// Persist the native result even if the caller leaves. An unknown outcome
	// stays UNKNOWN and later performs GET/SYNC on the same invoice_no only.
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err != nil {
		var upstream *invoiceapi.UpstreamError
		definite := errors.As(err, &upstream) && upstream.IsDefiniteRejection()
		if saveErr := model.InvoiceSubmissionFailed(persist, row.ID, row.Version, definite); saveErr != nil {
			return row, saveErr
		}
		return row, errors.New("Invoice submission requires review or synchronization")
	}
	return applyInvoiceSnapshot(persist, row, snapshot, "", 0)
}

func invoiceRequestCredentialPurpose(id int, origin string) string {
	return "invoice-request-api:" + strconv.Itoa(id) + ":" + invoiceapi.BaseURLOrigin(origin)
}

// Issued orders retain their original issuer credential. A later configuration
// change must never redirect their synchronization or downloads to a new account.
func invoiceRequestRuntime(ctx context.Context, row model.InvoiceRequest) (string, error) {
	if SubsiteTenantID(ctx) != 0 || row.UpstreamOrigin == "" || row.UpstreamAPIKeyCiphertext == "" {
		return "", model.ErrInvoiceConflict
	}
	key, err := openCryptoPayment(row.UpstreamAPIKeyCiphertext, invoiceRequestCredentialPurpose(row.ID, row.UpstreamOrigin))
	if err != nil || len(key) == 0 {
		return "", model.ErrInvoiceConflict
	}
	return string(key), nil
}

func SyncInvoice(ctx context.Context, id, userID int) (model.InvoiceRequest, error) {
	row, err := model.GetInvoice(ctx, id, userID)
	if err != nil {
		return row, err
	}
	if row.Status == model.InvoicePendingReview || row.Status == model.InvoiceRejected || row.Status == model.InvoiceCancelled {
		return row, nil
	}
	key, err := invoiceRequestRuntime(ctx, row)
	if err != nil {
		return row, err
	}
	snapshot, err := invoiceClient.SyncInvoice(ctx, row.UpstreamOrigin, key, row.InvoiceNo)
	if err != nil {
		return row, errors.New("Invoice synchronization is temporarily unavailable")
	}
	return applyInvoiceSnapshot(ctx, row, snapshot, "", 0)
}

func CancelInvoice(ctx context.Context, id int, version int64, operator int, reason string) (model.InvoiceRequest, error) {
	row, err := model.GetInvoice(ctx, id, 0)
	if err != nil {
		return row, err
	}
	if row.Version != version {
		return row, model.ErrInvoiceConflict
	}
	if row.Status == model.InvoicePendingReview {
		return model.RejectInvoice(ctx, id, version, operator, reason, true)
	}
	if row.Status != model.InvoiceQueued && row.Status != model.InvoicePending {
		return row, model.ErrInvoiceConflict
	}
	key, err := invoiceRequestRuntime(ctx, row)
	if err != nil {
		return row, err
	}
	snapshot, err := invoiceClient.CancelInvoice(ctx, row.UpstreamOrigin, key, row.InvoiceNo)
	if err != nil {
		return row, errors.New("Cancellation result requires synchronization")
	}
	return applyInvoiceSnapshot(ctx, row, snapshot, "", 0)
}

func DownloadInvoice(ctx context.Context, id, userID int, format string) (*invoiceapi.DownloadResult, model.InvoiceRequest, error) {
	row, err := model.GetInvoice(ctx, id, userID)
	if err != nil {
		return nil, row, err
	}
	if row.Status != model.InvoiceCompleted || !row.Downloadable || row.RedFlushStatus == "COMPLETED" {
		return nil, row, model.ErrInvoiceConflict
	}
	key, err := invoiceRequestRuntime(ctx, row)
	if err != nil {
		return nil, row, err
	}
	result, err := invoiceClient.DownloadInvoice(ctx, row.UpstreamOrigin, key, row.InvoiceNo, format)
	if err != nil {
		return nil, row, errors.New("Invoice download is temporarily unavailable")
	}
	latest, err := model.GetInvoice(ctx, row.ID, userID)
	if err != nil {
		return nil, row, err
	}
	if latest.Version != row.Version || latest.Status != model.InvoiceCompleted || !latest.Downloadable || latest.RedFlushStatus == "COMPLETED" {
		return nil, latest, model.ErrInvoiceConflict
	}
	return result, latest, nil
}

func HandleInvoiceWebhook(ctx context.Context, headers http.Header, body []byte) error {
	cfg, _, err := invoiceRuntimeConfig(ctx, false)
	if err != nil {
		return err
	}
	secret, err := openCryptoPayment(cfg.WebhookSecretCiphertext, "invoice-webhook:"+invoiceapi.BaseURLOrigin(cfg.APIBaseURL))
	if err != nil {
		return err
	}
	event, err := invoiceapi.VerifyWebhook(headers, body, string(secret), time.Now())
	if err != nil {
		return err
	}
	if event.Type == invoiceapi.EventWebhookTest {
		return nil
	}
	if event.Type != invoiceapi.EventInvoiceAccepted && event.Type != invoiceapi.EventInvoiceUpdated {
		return nil
	}
	var snapshot invoiceapi.InvoiceSnapshot
	if common.Unmarshal(event.Data, &snapshot) != nil {
		return model.ErrInvoiceInput
	}
	var row model.InvoiceRequest
	if err := model.DB.WithContext(ctx).Where("invoice_no = ?", snapshot.Request.OrderID).First(&row).Error; err != nil {
		if model.InvoiceIsNotFound(err) {
			return nil
		}
		return err
	}
	if row.UpstreamOrigin != cfg.APIBaseURL {
		return model.ErrInvoiceConflict
	}
	_, err = applyInvoiceSnapshot(ctx, row, &snapshot, event.ID, event.Sequence)
	return err
}
