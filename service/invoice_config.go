package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	invoiceapi "github.com/QuantumNous/new-api/pkg/invoice"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const VerificationScopeInvoiceManage = "invoice.manage"

type InvoiceManageContext struct {
	Action    string `json:"action"`
	InvoiceID int    `json:"invoice_id"`
	Version   int64  `json:"version"`
	Digest    string `json:"digest"`
}

func bindInvoiceOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	var bound InvoiceManageContext
	if !verificationFieldsMatch(fields, "action", "invoice_id", "version", "digest") || common.Unmarshal(operation.Context, &bound) != nil || bound.Version < 1 || bound.InvoiceID < 0 || len(bound.Digest) != 64 {
		return nil, ErrVerificationContextInvalid
	}
	if _, err := hex.DecodeString(bound.Digest); err != nil || strings.ToLower(bound.Digest) != bound.Digest {
		return nil, ErrVerificationContextInvalid
	}
	if bound.Action == "configure" || bound.Action == "webhook_save" || bound.Action == "webhook_test" {
		if bound.InvoiceID != 0 {
			return nil, ErrVerificationContextInvalid
		}
	} else if bound.InvoiceID <= 0 || bound.Action != "approve" && bound.Action != "reject" && bound.Action != "cancel" && bound.Action != "sync" {
		return nil, ErrVerificationContextInvalid
	}
	return bound, nil
}

func InvoiceOperation(action string, id int, version int64, body []byte) (VerificationOperation, error) {
	sum := sha256.Sum256(body)
	raw, _ := common.Marshal(InvoiceManageContext{Action: action, InvoiceID: id, Version: version, Digest: hex.EncodeToString(sum[:])})
	op := VerificationOperation{Scope: VerificationScopeInvoiceManage, Context: raw}
	var fields map[string]json.RawMessage
	_ = common.Unmarshal(raw, &fields)
	_, err := bindInvoiceOperation(op, fields)
	return op, err
}

type InvoiceConfigUpdate struct {
	Configuration      model.InvoiceConfig `json:"configuration"`
	APIKey             string              `json:"api_key"`
	WebhookSecret      string              `json:"webhook_secret"`
	ClearAPIKey        bool                `json:"clear_api_key"`
	ClearWebhookSecret bool                `json:"clear_webhook_secret"`
}

func validInvoiceText(s string, limit int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit && !strings.ContainsFunc(s, unicode.IsControl)
}

func validInvoiceMultilineText(s string, limit int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
	})
}

func InvoiceAdminReasonValid(reason string) bool { return validInvoiceMultilineText(reason, 120) }

func SaveInvoiceConfig(ctx context.Context, input InvoiceConfigUpdate) (model.InvoiceConfig, error) {
	cfg := input.Configuration
	if cfg.Version < 1 || !validInvoiceText(cfg.DefaultItem, 200) || strings.TrimSpace(cfg.DefaultItem) == "" {
		return cfg, model.ErrInvoiceInput
	}
	for _, value := range []struct {
		raw       string
		min, max  decimal.Decimal
		precision int32
	}{{cfg.SurchargePercent, decimal.Zero, decimal.NewFromInt(100), 2}, {cfg.CNYToBalanceRate, decimal.NewFromFloat(.00000001), decimal.NewFromInt(1000000000), 8}, {cfg.MinAmountCNY, decimal.NewFromFloat(.01), decimal.NewFromInt(1000000000), 2}} {
		v, err := decimal.NewFromString(value.raw)
		if err != nil || len(value.raw) > 40 || v.Exponent() < -8 || v.Exponent() > 12 || v.Coefficient().BitLen() > 128 || v.LessThan(value.min) || v.GreaterThan(value.max) || !v.Equal(v.Round(value.precision)) {
			return cfg, model.ErrInvoiceInput
		}
	}
	if cfg.APIBaseURL != "" {
		normalized, err := invoiceapi.NormalizeBaseURL(cfg.APIBaseURL, false)
		if err != nil {
			return cfg, model.ErrInvoiceInput
		}
		cfg.APIBaseURL = normalized
	}
	if len(input.APIKey) > 2048 || len(input.WebhookSecret) > 2048 || !validInvoiceText(input.APIKey, 2048) || !validInvoiceText(input.WebhookSecret, 2048) || strings.TrimSpace(input.APIKey) != input.APIKey || strings.TrimSpace(input.WebhookSecret) != input.WebhookSecret {
		return cfg, model.ErrInvoiceInput
	}
	if cfg.Enabled || input.APIKey != "" || input.WebhookSecret != "" {
		if common.CryptoSecret == "" || (os.Getenv("CRYPTO_SECRET") == "" && os.Getenv("SESSION_SECRET") == "") {
			return cfg, errors.New("A persistent encryption key is required for invoice configuration")
		}
	}
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		old, err := model.LockInvoiceConfig(tx)
		if err != nil {
			return err
		}
		if old.Version != cfg.Version {
			return model.ErrInvoiceConflict
		}
		if old.WebhookLeaseOwner != "" && old.WebhookLeaseUntil > time.Now().Unix() {
			return model.ErrInvoiceConflict
		}
		originChanged := invoiceapi.BaseURLOrigin(old.APIBaseURL) != invoiceapi.BaseURLOrigin(cfg.APIBaseURL)
		var active int64
		query := tx.Model(&model.InvoiceRequest{}).Where("status IN ?", []string{model.InvoiceSubmitting, model.InvoiceUnknown})
		if originChanged || input.ClearAPIKey || input.ClearWebhookSecret || input.APIKey != "" {
			query = tx.Model(&model.InvoiceRequest{}).Where("status IN ?", []string{model.InvoiceSubmitting, model.InvoiceUnknown, model.InvoiceQueued, model.InvoicePending})
		}
		if originChanged || input.ClearAPIKey || input.ClearWebhookSecret || input.APIKey != "" {
			if err := query.Count(&active).Error; err != nil {
				return err
			}
			if active > 0 {
				return model.ErrInvoiceConflict
			}
		}
		cfg.APIKeyCiphertext, cfg.WebhookSecretCiphertext = old.APIKeyCiphertext, old.WebhookSecretCiphertext
		cfg.WebhookURL = old.WebhookURL
		if originChanged || input.ClearAPIKey {
			cfg.APIKeyCiphertext = ""
		}
		if originChanged || input.ClearWebhookSecret {
			cfg.WebhookSecretCiphertext = ""
			cfg.WebhookURL = ""
		}
		if input.APIKey != "" {
			cfg.APIKeyCiphertext, err = sealCryptoPayment([]byte(input.APIKey), "invoice-api:"+invoiceapi.BaseURLOrigin(cfg.APIBaseURL))
			if err != nil {
				return err
			}
		}
		if input.WebhookSecret != "" {
			cfg.WebhookSecretCiphertext, err = sealCryptoPayment([]byte(input.WebhookSecret), "invoice-webhook:"+invoiceapi.BaseURLOrigin(cfg.APIBaseURL))
			if err != nil {
				return err
			}
		}
		if cfg.Enabled && (cfg.APIBaseURL == "" || cfg.APIKeyCiphertext == "") {
			return model.ErrInvoiceInput
		}
		cfg.ID, cfg.Version = 1, old.Version+1
		result := tx.Model(&model.InvoiceConfig{}).Where("id = 1 AND version = ?", old.Version).Select("version", "enabled", "api_base_url", "api_key_ciphertext", "webhook_secret_ciphertext", "surcharge_percent", "cny_to_balance_rate", "default_item", "min_amount_cny", "webhook_url").Updates(&cfg)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return model.ErrInvoiceConflict
		}
		return nil
	})
	return cfg, err
}

func invoiceRuntimeConfig(ctx context.Context, enabled bool) (model.InvoiceConfig, string, error) {
	if SubsiteTenantID(ctx) != 0 {
		return model.InvoiceConfig{}, "", model.ErrInvoiceDisabled
	}
	cfg, err := model.ReadInvoiceConfig(ctx)
	if err != nil {
		return cfg, "", err
	}
	if enabled && !cfg.Enabled {
		return cfg, "", model.ErrInvoiceDisabled
	}
	raw, err := openCryptoPayment(cfg.APIKeyCiphertext, "invoice-api:"+invoiceapi.BaseURLOrigin(cfg.APIBaseURL))
	if err != nil {
		return cfg, "", model.ErrInvoiceDisabled
	}
	return cfg, string(raw), nil
}
