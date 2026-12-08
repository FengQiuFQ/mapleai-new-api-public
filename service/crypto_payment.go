package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/payment_setting"
	"github.com/shopspring/decimal"
)

var cryptoPaymentConfigMutex sync.Mutex
var cryptoPaymentAmountPattern = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,2})?$`)
var cryptoPaymentRequestPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,64}$`)
var cryptoPaymentIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

type CryptoPaymentOptions struct {
	Enabled          bool   `json:"enabled"`
	Currency         string `json:"currency"`
	Token            string `json:"token"`
	Network          string `json:"network"`
	Minimum          string `json:"minimum"`
	Maximum          string `json:"maximum"`
	CreditUSDPerUnit string `json:"credit_usd_per_unit"`
	OrderTTLMinutes  int    `json:"order_ttl_minutes"`
}

func GetCryptoPaymentOptions() CryptoPaymentOptions {
	cfg, err := payment_setting.GetCryptoPaymentConfig()
	enabled := err == nil && cfg.Enabled && operation_setting.IsPaymentComplianceConfirmed()
	if enabled {
		secret, secretErr := openCryptoPayment(cfg.SecretCiphertext, "merchant-secret")
		enabled = secretErr == nil && len(secret) > 0
	}
	return CryptoPaymentOptions{Enabled: enabled, Currency: cfg.Currency,
		Token: cfg.Token, Network: cfg.Network, Minimum: cfg.Minimum, Maximum: cfg.Maximum, CreditUSDPerUnit: cfg.CreditUSDPerUnit, OrderTTLMinutes: cfg.OrderTTLMinutes}
}

// Configuration is sealed before persistence. Blank secret inputs preserve the
// existing credential; an explicit clear operation is required to remove it.
func SaveCryptoPaymentConfig(cfg payment_setting.CryptoPaymentConfig, secret string, clearSecret bool) error {
	cryptoPaymentConfigMutex.Lock()
	defer cryptoPaymentConfigMutex.Unlock()
	existing, _ := payment_setting.GetCryptoPaymentConfig()
	cfg.SecretCiphertext = existing.SecretCiphertext
	if clearSecret {
		cfg.SecretCiphertext = ""
	}
	if secret != "" {
		if os.Getenv("CRYPTO_SECRET") == "" && os.Getenv("SESSION_SECRET") == "" {
			return errors.New("A persistent CRYPTO_SECRET or SESSION_SECRET is required for crypto payments")
		}
		if len(secret) > 2048 {
			return errors.New("Crypto merchant secret is too long")
		}
		sealed, err := sealCryptoPayment([]byte(secret), "merchant-secret")
		if err != nil {
			return err
		}
		cfg.SecretCiphertext = sealed
	}
	cfg.MerchantID = strings.TrimSpace(cfg.MerchantID)
	cfg.Token = strings.ToUpper(strings.TrimSpace(cfg.Token))
	cfg.Network = strings.ToLower(strings.TrimSpace(cfg.Network))
	cfg.Currency = strings.ToUpper(strings.TrimSpace(cfg.Currency))
	cfg.APIBase = strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/")
	cfg.NotifyURL = strings.TrimRight(strings.TrimSpace(cfg.NotifyURL), "/")
	cfg.ReturnURL = strings.TrimRight(strings.TrimSpace(cfg.ReturnURL), "/")
	if cfg.Enabled {
		if !operation_setting.IsPaymentComplianceConfirmed() {
			return errors.New("Payment compliance confirmation is required")
		}
		if os.Getenv("CRYPTO_SECRET") == "" && os.Getenv("SESSION_SECRET") == "" {
			return errors.New("A persistent CRYPTO_SECRET or SESSION_SECRET is required for crypto payments")
		}
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	if cfg.Enabled {
		if _, err := openCryptoPayment(cfg.SecretCiphertext, "merchant-secret"); err != nil {
			return err
		}
	}
	encoded, err := common.Marshal(cfg)
	if err != nil {
		return errors.New("Invalid crypto payment configuration")
	}
	if err := model.UpdateOptionsBulk(map[string]string{payment_setting.CryptoPaymentOption: string(encoded)}); err != nil {
		return errors.New("Failed to save crypto payment configuration")
	}
	return nil
}

func sealCryptoPayment(plaintext []byte, purpose string) (string, error) {
	if common.CryptoSecret == "" {
		return "", errors.New("Crypto payment encryption key is not configured")
	}
	key := sha256.Sum256([]byte("mapleai:crypto-payment:v1\x00" + common.CryptoSecret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", errors.New("Crypto payment encryption failed")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", errors.New("Crypto payment encryption failed")
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", errors.New("Crypto payment encryption failed")
	}
	sealed := gcm.Seal(nonce, nonce, plaintext, []byte(purpose))
	return "v1:" + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func openCryptoPayment(encoded, purpose string) ([]byte, error) {
	if common.CryptoSecret == "" || !strings.HasPrefix(encoded, "v1:") {
		return nil, errors.New("Crypto payment credential is unavailable")
	}
	sealed, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(encoded, "v1:"))
	if err != nil {
		return nil, errors.New("Crypto payment credential is unavailable")
	}
	key := sha256.Sum256([]byte("mapleai:crypto-payment:v1\x00" + common.CryptoSecret))
	block, _ := aes.NewCipher(key[:])
	gcm, _ := cipher.NewGCM(block)
	if len(sealed) < gcm.NonceSize()+gcm.Overhead() {
		return nil, errors.New("Crypto payment credential is unavailable")
	}
	plaintext, err := gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], []byte(purpose))
	if err != nil {
		return nil, errors.New("Crypto payment credential is unavailable")
	}
	return plaintext, nil
}

func cryptoProviderForOrder(order *model.CryptoPaymentOrder) (*EPUSDTPaymentProvider, error) {
	if order.Provider != "epusdt" {
		return nil, errors.New("Chain deposits do not accept merchant callbacks")
	}
	encoded, err := openCryptoPayment(order.ProviderSnapshot, "order:"+order.ID)
	if err != nil {
		return nil, err
	}
	var cfg payment_setting.CryptoPaymentConfig
	if common.Unmarshal(encoded, &cfg) != nil {
		return nil, errors.New("Crypto payment credential is unavailable")
	}
	secret, err := openCryptoPayment(cfg.SecretCiphertext, "merchant-secret")
	if err != nil {
		return nil, err
	}
	return NewEPUSDTPaymentProvider(cfg, string(secret))
}

func CreateCryptoPayment(ctx context.Context, userID int, amount, requestID string) (*model.CryptoPaymentOrder, error) {
	if userID <= 0 || !cryptoPaymentAmountPattern.MatchString(amount) || !cryptoPaymentRequestPattern.MatchString(requestID) {
		return nil, errors.New("Invalid crypto payment parameters")
	}
	cfg, err := payment_setting.GetCryptoPaymentConfig()
	if err != nil || !cfg.Enabled || !operation_setting.IsPaymentComplianceConfirmed() {
		return nil, errors.New("Crypto payments are not configured")
	}
	value, _ := decimal.NewFromString(amount)
	minimum, _ := decimal.NewFromString(cfg.Minimum)
	maximum, _ := decimal.NewFromString(cfg.Maximum)
	if value.LessThan(minimum) || value.GreaterThan(maximum) || !value.IsPositive() || cfg.Currency == "JPY" && !value.Equal(value.Truncate(0)) {
		return nil, errors.New("Crypto payment amount is outside the configured range")
	}
	rate, _ := decimal.NewFromString(cfg.CreditUSDPerUnit)
	creditUSD := value.Mul(rate)
	if common.QuotaPerUnit <= 0 || math.IsNaN(common.QuotaPerUnit) || math.IsInf(common.QuotaPerUnit, 0) {
		return nil, errors.New("Crypto payment credit amount is invalid")
	}
	creditQuota, err := common.WalletQuotaFromDecimalStrict(creditUSD.Mul(decimal.NewFromFloat(common.QuotaPerUnit)))
	if err != nil || creditQuota <= 0 {
		return nil, errors.New("Crypto payment credit amount is invalid")
	}
	secret, err := openCryptoPayment(cfg.SecretCiphertext, "merchant-secret")
	if err != nil {
		return nil, err
	}
	provider, err := NewEPUSDTPaymentProvider(cfg, string(secret))
	if err != nil {
		return nil, err
	}
	idBytes := make([]byte, 16)
	if _, err = rand.Read(idBytes); err != nil {
		return nil, errors.New("Failed to create crypto payment order")
	}
	id := hex.EncodeToString(idBytes)
	encoded, err := common.Marshal(cfg)
	if err != nil {
		return nil, errors.New("Failed to create crypto payment order")
	}
	snapshot, err := sealCryptoPayment(encoded, "order:"+id)
	if err != nil {
		return nil, err
	}
	requestKey := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s", userID, requestID)))
	now := time.Now().Unix()
	order := &model.CryptoPaymentOrder{ID: id, UserID: userID, RequestKey: hex.EncodeToString(requestKey[:]), Provider: "epusdt", ProviderSnapshot: snapshot,
		Amount: value.String(), Currency: cfg.Currency, Token: cfg.Token, Network: cfg.Network, CreditQuota: creditQuota, CreditUSD: creditUSD.String(),
		Status: model.CryptoPaymentCreating, CreatedAt: now, UpdatedAt: now, ExpiresAt: now + int64(cfg.OrderTTLMinutes)*60}
	order, created, err := model.CreateCryptoPaymentOrder(order)
	if err != nil {
		return nil, errors.New("Failed to create crypto payment order; check pending orders and request key")
	}
	if !created {
		return order, nil
	}
	checkout, err := provider.Create(ctx, order.ID, order.Amount)
	if err != nil {
		// The provider may have accepted the request before its response was lost.
		// Persist the uncertainty and never repeat creation for this request key.
		if markErr := model.MarkCryptoPaymentCreateUncertain(order.ID); markErr != nil {
			return nil, errors.New("Crypto payment creation result requires reconciliation")
		}
		return model.GetCryptoPaymentOrder(order.ID, userID)
	}
	if err := model.AttachCryptoPaymentCheckout(order.ID, checkout.TradeID, checkout.PaymentURL); err != nil {
		return nil, errors.New("Crypto payment creation result requires reconciliation")
	}
	return model.GetCryptoPaymentOrder(order.ID, userID)
}

func ProcessCryptoPaymentNotification(ctx context.Context, id string, body []byte) error {
	if !cryptoPaymentIDPattern.MatchString(id) {
		return ErrCryptoPaymentNotification
	}
	order, err := model.GetCryptoPaymentOrder(id, 0)
	if err != nil {
		return ErrCryptoPaymentNotification
	}
	provider, err := cryptoProviderForOrder(order)
	if err != nil {
		return ErrCryptoPaymentNotification
	}
	notification, err := provider.Verify(body)
	expectedAmount, amountErr := decimal.NewFromString(order.Amount)
	if err != nil || amountErr != nil || notification.OrderID != order.ID || !notification.Amount.Equal(expectedAmount) || notification.Token != order.Token ||
		notification.Currency != "" && notification.Currency != order.Currency || notification.Network != "" && notification.Network != order.Network {
		return ErrCryptoPaymentNotification
	}
	if !notification.Paid {
		return nil
	}
	// Stable merchant identity and trade ID prevent one payment funding two
	// orders, including after a credential rotation.
	providerURL, _ := url.Parse(provider.config.APIBase)
	identity := sha256.Sum256([]byte(strings.ToLower(providerURL.Host) + "\x00" + provider.config.MerchantID + "\x00" + notification.TradeID))
	if err := model.MarkCryptoPaymentPaid(order.ID, notification.TradeID, hex.EncodeToString(identity[:])); err != nil {
		return ErrCryptoPaymentNotification
	}
	_, err = model.FulfillCryptoPaymentOrder(order.ID)
	if err != nil {
		_ = model.RecordCryptoPaymentRecoveryFailure(order.ID)
		// The verified receipt is durable. Acknowledge it to the provider;
		// background recovery retries crediting without replaying the payment.
		return nil
	}
	return nil
}

func CancelCryptoPayment(ctx context.Context, id string, userID int) (*model.CryptoPaymentOrder, error) {
	if !cryptoPaymentIDPattern.MatchString(id) || userID <= 0 {
		return nil, errors.New("Crypto payment order was not found")
	}
	order, err := model.GetCryptoPaymentOrder(id, userID)
	if err != nil {
		return nil, errors.New("Crypto payment order was not found")
	}
	if order.Status != model.CryptoPaymentPending {
		return nil, errors.New("Crypto payment order is not pending")
	}
	provider, err := cryptoProviderForOrder(order)
	if err != nil {
		return nil, err
	}
	status, err := provider.Status(ctx, order.ProviderTradeNo)
	if err != nil {
		return nil, err
	}
	if status == 2 {
		return nil, errors.New("Payment is awaiting its signed confirmation")
	}
	if err := model.CloseUnpaidCryptoPaymentOrder(id, userID, model.CryptoPaymentCancelled); err != nil {
		return nil, errors.New("Crypto payment order changed; refresh its status")
	}
	return model.GetCryptoPaymentOrder(id, userID)
}

func RetryCryptoPaymentCredit(id string) error {
	if !cryptoPaymentIDPattern.MatchString(id) {
		return errors.New("Crypto payment order was not found")
	}
	_, err := model.FulfillCryptoPaymentOrder(id)
	if err != nil {
		return errors.New("Verified crypto payment credit could not be completed")
	}
	return nil
}

// RunCryptoPaymentRecoveryPass is invoked by the host's managed background
// scheduler. Each order is leased with a CAS; only a verified merchant receipt
// can be retried, and native chain deposits never enter this queue.
func RunCryptoPaymentRecoveryPass(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now().Unix()
	if err := model.ExpireCryptoPaymentOrders(ctx, now); err != nil {
		return err
	}
	orders, err := model.CryptoPaymentRecoveryBatch(ctx, now)
	if err != nil {
		return err
	}
	for _, order := range orders {
		if err := ctx.Err(); err != nil {
			return err
		}
		claimed, err := model.ClaimCryptoPaymentRecovery(ctx, order.ID, order.RecoveryAttempts, now)
		if err != nil {
			return err
		}
		if !claimed {
			continue
		}
		if _, err := model.FulfillCryptoPaymentOrderContext(ctx, order.ID); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			_ = model.RecordCryptoPaymentRecoveryFailure(order.ID)
		}
	}
	return nil
}
