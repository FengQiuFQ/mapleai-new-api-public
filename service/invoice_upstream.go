package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	invoiceapi "github.com/QuantumNous/new-api/pkg/invoice"
	"gorm.io/gorm"
)

type InvoiceUpstreamStatus struct {
	Configured     bool              `json:"configured"`
	Connected      bool              `json:"connected"`
	Balance        string            `json:"balance,omitempty"`
	Currency       string            `json:"currency,omitempty"`
	ProcessingDays string            `json:"processing_days,omitempty"`
	Rates          map[string]string `json:"rates,omitempty"`
	WebhookURL     string            `json:"webhook_url,omitempty"`
	WebhookEnabled bool              `json:"webhook_enabled"`
	ErrorMessage   string            `json:"error_message,omitempty"`
}

func GetInvoiceUpstreamStatus(ctx context.Context) (InvoiceUpstreamStatus, error) {
	out := InvoiceUpstreamStatus{}
	cfg, key, err := invoiceRuntimeConfig(ctx, false)
	if errors.Is(err, model.ErrInvoiceDisabled) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Configured = true
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	balance, err := invoiceClient.GetBalance(ctx, cfg.APIBaseURL, key)
	if err != nil {
		out.ErrorMessage = "Invoice provider is temporarily unavailable"
		return out, nil
	}
	options, err := invoiceOptions(ctx, cfg, key)
	if err != nil {
		out.ErrorMessage = "Invoice rates are temporarily unavailable"
		return out, nil
	}
	webhook, err := invoiceClient.GetWebhook(ctx, cfg.APIBaseURL, key)
	if err != nil {
		out.ErrorMessage = "Invoice callback status is temporarily unavailable"
		return out, nil
	}
	out.Connected, out.Balance, out.Currency, out.ProcessingDays = true, balance.Balance, balance.Currency, options.ProcessingDays
	out.WebhookURL, out.WebhookEnabled = webhook.URL, webhook.Enabled
	out.Rates = map[string]string{}
	for rate, value := range options.Rates {
		out.Rates[rate] = value.String()
	}
	return out, nil
}

func SaveInvoiceUpstreamWebhook(ctx context.Context, version int64, callback string, enabled bool) (*invoiceapi.WebhookConfigResponse, error) {
	parsed, err := url.Parse(callback)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "/api/invoice/webhook" || strings.ContainsAny(callback, "\r\n\\") || common.ValidateRedirectURL(callback) != nil {
		return nil, model.ErrInvoiceInput
	}
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		return nil, err
	}
	lease := hex.EncodeToString(token)
	var cfg model.InvoiceConfig
	var key string
	err = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		cfg, err = model.LockInvoiceConfig(tx)
		if err != nil {
			return err
		}
		if cfg.Version != version || cfg.WebhookLeaseOwner != "" && cfg.WebhookLeaseUntil > time.Now().Unix() {
			return model.ErrInvoiceConflict
		}
		plaintext, err := openCryptoPayment(cfg.APIKeyCiphertext, "invoice-api:"+invoiceapi.BaseURLOrigin(cfg.APIBaseURL))
		if err != nil {
			return model.ErrInvoiceDisabled
		}
		key = string(plaintext)
		result := tx.Model(&model.InvoiceConfig{}).Where("id = 1 AND version = ?", version).Updates(map[string]any{"webhook_lease_owner": lease, "webhook_lease_until": time.Now().Add(time.Minute).Unix()})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return model.ErrInvoiceConflict
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	httpCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	response, err := invoiceClient.SaveWebhook(httpCtx, cfg.APIBaseURL, key, invoiceapi.SaveWebhookRequest{URL: callback, Enabled: enabled})
	cancel()
	persist, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	releaseLease := func() {
		_ = model.DB.WithContext(persist).Model(&model.InvoiceConfig{}).Where("id = 1 AND webhook_lease_owner = ?", lease).Updates(map[string]any{"webhook_lease_owner": "", "webhook_lease_until": 0}).Error
	}
	if err != nil {
		releaseLease()
		return nil, errors.New("Invoice callback configuration requires reconciliation")
	}
	if response.URL != callback || response.Enabled != enabled || len(response.Secret) > 2048 || !validInvoiceText(response.Secret, 2048) || enabled && strings.TrimSpace(response.Secret) == "" {
		releaseLease()
		return nil, model.ErrInvoiceConflict
	}
	updates := map[string]any{"webhook_url": response.URL, "webhook_lease_owner": "", "webhook_lease_until": 0, "version": cfg.Version + 1}
	if response.Secret != "" {
		sealed, err := sealCryptoPayment([]byte(response.Secret), "invoice-webhook:"+invoiceapi.BaseURLOrigin(cfg.APIBaseURL))
		if err != nil {
			releaseLease()
			return nil, err
		}
		updates["webhook_secret_ciphertext"] = sealed
	}
	var saveErr error
	for attempt := 0; attempt < 3; attempt++ {
		result := model.DB.WithContext(persist).Model(&model.InvoiceConfig{}).Where("id = 1 AND version = ? AND api_base_url = ? AND webhook_lease_owner = ?", cfg.Version, cfg.APIBaseURL, lease).Updates(updates)
		saveErr = result.Error
		if saveErr == nil {
			if result.RowsAffected != 1 {
				return nil, model.ErrInvoiceConflict
			}
			break
		}
		if persist.Err() != nil {
			break
		}
		if attempt < 2 {
			timer := time.NewTimer(50 * time.Millisecond)
			select {
			case <-persist.Done():
				timer.Stop()
			case <-timer.C:
			}
		}
	}
	if saveErr != nil {
		releaseLease()
		return nil, errors.New("Invoice callback secret persistence requires reconciliation")
	}
	response.Secret = ""
	return response, nil
}

func TestInvoiceUpstreamWebhook(ctx context.Context, version int64) (*invoiceapi.WebhookTestResponse, error) {
	cfg, key, err := invoiceRuntimeConfig(ctx, false)
	if err != nil {
		return nil, err
	}
	if cfg.Version != version {
		return nil, model.ErrInvoiceConflict
	}
	result, err := invoiceClient.TestWebhook(ctx, cfg.APIBaseURL, key)
	if err != nil {
		return nil, errors.New("Invoice callback test is temporarily unavailable")
	}
	return result, nil
}
