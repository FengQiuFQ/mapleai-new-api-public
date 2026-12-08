package payment_setting

import (
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/shopspring/decimal"
)

const CryptoPaymentOption = "crypto_payment.configuration"

var cryptoAmountPattern = regexp.MustCompile(`^[0-9]{1,7}(\.[0-9]{1,2})?$`)
var cryptoRatePattern = regexp.MustCompile(`^[0-9]{1,4}(\.[0-9]{1,8})?$`)
var cryptoIdentifierPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)

// CryptoPaymentConfig configures the EPUSDT merchant integration. Chain
// deposits are a separate ledger and never accept merchant webhooks.
type CryptoPaymentConfig struct {
	Enabled          bool   `json:"enabled"`
	MerchantID       string `json:"merchant_id"`
	APIBase          string `json:"api_base"`
	NotifyURL        string `json:"notify_url"`
	ReturnURL        string `json:"return_url"`
	Token            string `json:"token"`
	Network          string `json:"network"`
	Currency         string `json:"currency"`
	Minimum          string `json:"minimum"`
	Maximum          string `json:"maximum"`
	CreditUSDPerUnit string `json:"credit_usd_per_unit"`
	OrderTTLMinutes  int    `json:"order_ttl_minutes"`
	SecretCiphertext string `json:"secret_ciphertext,omitempty"`
}

type cryptoPaymentSetting struct {
	Configuration string `json:"configuration"`
}

func init() { config.GlobalConfig.Register("crypto_payment", &cryptoPaymentSetting{}) }

func DefaultCryptoPaymentConfig() CryptoPaymentConfig {
	return CryptoPaymentConfig{Token: "USDT", Network: "trc20", Currency: "USD", Minimum: "1", Maximum: "10000", CreditUSDPerUnit: "1", OrderTTLMinutes: 15}
}

func GetCryptoPaymentConfig() (CryptoPaymentConfig, error) {
	common.OptionMapRWMutex.RLock()
	raw := common.OptionMap[CryptoPaymentOption]
	common.OptionMapRWMutex.RUnlock()
	cfg := DefaultCryptoPaymentConfig()
	if raw != "" {
		if err := common.UnmarshalJsonStr(raw, &cfg); err != nil {
			return cfg, errors.New("Invalid crypto payment configuration")
		}
	}
	return cfg, cfg.Validate()
}

func (cfg CryptoPaymentConfig) Validate() error {
	if !cryptoAmountPattern.MatchString(cfg.Minimum) || !cryptoAmountPattern.MatchString(cfg.Maximum) || !cryptoRatePattern.MatchString(cfg.CreditUSDPerUnit) {
		return errors.New("Crypto payment amount or conversion precision is invalid")
	}
	minimum, err := decimal.NewFromString(cfg.Minimum)
	if err != nil || !minimum.IsPositive() {
		return errors.New("Crypto minimum amount must be positive")
	}
	maximum, err := decimal.NewFromString(cfg.Maximum)
	if err != nil || maximum.LessThan(minimum) || maximum.GreaterThan(decimal.NewFromInt(1000000)) {
		return errors.New("Crypto maximum amount is invalid")
	}
	rate, err := decimal.NewFromString(cfg.CreditUSDPerUnit)
	if err != nil || !rate.IsPositive() || rate.GreaterThan(decimal.NewFromInt(1000)) {
		return errors.New("Crypto credit conversion rate is invalid")
	}
	if cfg.OrderTTLMinutes < 5 || cfg.OrderTTLMinutes > 120 {
		return errors.New("Crypto order expiration must be between 5 and 120 minutes")
	}
	if !cfg.Enabled {
		return nil
	}
	if strings.TrimSpace(cfg.MerchantID) == "" || len(cfg.MerchantID) > 64 || cfg.SecretCiphertext == "" || !cryptoIdentifierPattern.MatchString(cfg.Token) || !cryptoIdentifierPattern.MatchString(cfg.Network) {
		return errors.New("Crypto payment merchant, secret, token and network are required")
	}
	for _, raw := range []string{cfg.APIBase, cfg.NotifyURL, cfg.ReturnURL} {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || strings.Contains(raw, "#") || parsed.Opaque != "" {
			return errors.New("Crypto payment URLs must use HTTPS without credentials, query or fragment")
		}
	}
	switch cfg.Currency {
	case "USD", "CNY", "EUR", "HKD", "JPY", "TWD", "GBP":
	default:
		return errors.New("Crypto payment currency is not supported")
	}
	return nil
}
