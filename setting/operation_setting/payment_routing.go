package operation_setting

import (
	"crypto/sha256"
	"encoding/binary"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
)

const EpayRoutingOptionKey = "payment_setting.epay_routing"

// Routing applies only when creating an order. Existing orders retain their
// gateway, including when the operator switches back to a single gateway.
type EpayRouting struct {
	Mode                 string                     `json:"mode"`
	SecondaryWeight      int                        `json:"secondary_weight"`
	SecondaryMethods     []string                   `json:"secondary_methods"`
	CustomAmountEnabled  bool                       `json:"custom_amount_enabled"`
	CustomAmountMin      int64                      `json:"custom_amount_min"`
	CustomAmountMax      int64                      `json:"custom_amount_max"`
	CustomRouteThreshold int64                      `json:"custom_route_threshold"`
	CustomRouteGateway   string                     `json:"custom_route_gateway"`
	MethodRoutes         map[string]EpayMethodRoute `json:"method_routes,omitempty"`
}

type EpayMethodRoute struct {
	Mode                 string `json:"mode"`
	LargeAmountThreshold int64  `json:"large_amount_threshold"`
	LargeAmountGateway   string `json:"large_amount_gateway"`
}

// Replace method overrides when a saved option is reloaded, including an empty
// map. Decode into an independent value so failed validation cannot change it.
func (r *EpayRouting) UnmarshalJSON(data []byte) error {
	type routingJSON EpayRouting
	next := routingJSON(*r)
	next.MethodRoutes = nil
	next.SecondaryMethods = slices.Clone(r.SecondaryMethods)
	if err := common.Unmarshal(data, &next); err != nil {
		return err
	}
	*r = EpayRouting(next)
	return nil
}

func DefaultEpayRouting() EpayRouting {
	return EpayRouting{Mode: "primary", SecondaryWeight: 50, SecondaryMethods: []string{"alipay", "wxpay"},
		CustomAmountEnabled: true, CustomAmountMin: 1, CustomAmountMax: CustomTopUpAmountMax,
		CustomRouteThreshold: 10, CustomRouteGateway: "secondary"}
}

func GetEpayRouting() EpayRouting {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	routing := paymentSetting.EpayRouting
	routing.SecondaryMethods = slices.Clone(routing.SecondaryMethods)
	routing.MethodRoutes = maps.Clone(routing.MethodRoutes)
	return routing
}

func IsCustomTopUp(amount int64, explicitlyCustom bool) bool {
	if explicitlyCustom {
		return true
	}
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	for _, preset := range paymentSetting.AmountOptions {
		if preset > 0 && int64(preset) == amount {
			return false
		}
	}
	return true
}

// Gateway uses the server-generated order ID for a stable weighted assignment
// across replicas. Unsupported methods are never sent to another merchant.
func (r EpayRouting) Gateway(orderID, method string, amount int64, custom bool, money string) (string, bool) {
	secondarySupports := slices.Contains(r.SecondaryMethods, method)
	rule := r.MethodRoutes[method]
	if rule.LargeAmountGateway != "" {
		paidAmount, err := decimal.NewFromString(money)
		if err != nil || !paidAmount.IsPositive() {
			return "", false
		}
		if paidAmount.GreaterThan(decimal.NewFromInt(rule.LargeAmountThreshold)) {
			return rule.LargeAmountGateway, rule.LargeAmountGateway == "primary" || secondarySupports
		}
	}
	mode := r.Mode
	if rule.Mode != "" {
		mode = rule.Mode
		custom = false
	}
	switch mode {
	case "primary":
		return "primary", true
	case "secondary":
		return "secondary", secondarySupports
	case "split":
		if custom && amount > r.CustomRouteThreshold && r.CustomRouteGateway != "" {
			return r.CustomRouteGateway, r.CustomRouteGateway == "primary" || secondarySupports
		}
		if !secondarySupports {
			return "primary", true
		}
		hash := sha256.Sum256([]byte(orderID))
		if binary.BigEndian.Uint64(hash[:8])%100 < uint64(r.SecondaryWeight) {
			return "secondary", true
		}
		return "primary", true
	default:
		return "", false
	}
}

// The gateway selector is private order metadata, never a client parameter.
func NewEpayGatewayClient(gateway string) *epay.Client {
	common.OptionMapRWMutex.RLock()
	address := PayAddress
	cfg := epay.Config{PartnerID: EpayId, Key: EpayKey, SignType: paymentSetting.EpaySignType,
		MerchantPrivateKey: paymentSetting.EpayMerchantPrivateKey, PlatformPublicKey: paymentSetting.EpayPlatformPublicKey}
	switch gateway {
	case "", "primary":
	case "secondary":
		address = paymentSetting.EpaySecondaryAddress
		cfg = epay.Config{PartnerID: paymentSetting.EpaySecondaryID, SignType: epay.SignTypeRSA,
			MerchantPrivateKey: paymentSetting.EpaySecondaryPrivateKey, PlatformPublicKey: paymentSetting.EpaySecondaryPublicKey}
	default:
		common.OptionMapRWMutex.RUnlock()
		return nil
	}
	common.OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(address) == "" || strings.TrimSpace(cfg.PartnerID) == "" ||
		(!strings.EqualFold(cfg.SignType, epay.SignTypeRSA) && cfg.Key == "") {
		return nil
	}
	client, err := epay.NewClient(&cfg, address)
	if err != nil {
		return nil
	}
	return client
}

// An explicitly configured callback secret accepts the cashier's legacy MD5
// notifications without changing RSA creation, queries, or merchant binding.
func NewEpayCallbackClient(gateway, signType string) *epay.Client {
	client := NewEpayGatewayClient(gateway)
	if client == nil || !strings.EqualFold(client.Config.SignType, epay.SignTypeRSA) || !strings.EqualFold(signType, epay.SignTypeMD5) {
		return client
	}
	common.OptionMapRWMutex.RLock()
	secret := paymentSetting.EpayCallbackMD5Secret
	if gateway == "secondary" {
		secret = paymentSetting.EpaySecondaryCallbackMD5Secret
	}
	common.OptionMapRWMutex.RUnlock()
	if secret == "" {
		return client
	}
	cfg := *client.Config
	cfg.SignType, cfg.Key = epay.SignTypeMD5, secret
	callback, err := epay.NewClient(&cfg, client.BaseUrl.String())
	if err != nil {
		return nil
	}
	return callback
}

func ValidateEpayRoutingOption(key, value string) error {
	if key == EpayCallbackMD5SecretOptionKey || key == EpaySecondaryCallbackMD5SecretOptionKey {
		return ValidateEpaySignOption(key, value)
	}
	const prefix = "payment_setting.epay_secondary_"
	if key != EpayRoutingOptionKey && !strings.HasPrefix(key, prefix) {
		return nil
	}
	invalid := common.NewMessage("Invalid payment routing settings")
	common.OptionMapRWMutex.RLock()
	routing := paymentSetting.EpayRouting
	address, id := paymentSetting.EpaySecondaryAddress, paymentSetting.EpaySecondaryID
	privateKey, publicKey := paymentSetting.EpaySecondaryPrivateKey, paymentSetting.EpaySecondaryPublicKey
	primaryAddress, primaryID := PayAddress, EpayId
	common.OptionMapRWMutex.RUnlock()
	switch key {
	case EpayRoutingOptionKey:
		if common.UnmarshalJsonStr(value, &routing) != nil {
			return invalid
		}
	case prefix + "address":
		address = value
	case prefix + "id":
		id = value
	case prefix + "private_key":
		privateKey = value
	case prefix + "public_key":
		publicKey = value
	default:
		return invalid
	}
	if !slices.Contains([]string{"primary", "secondary", "split"}, routing.Mode) || routing.SecondaryWeight < 0 || routing.SecondaryWeight > 100 ||
		routing.CustomAmountMin < 1 || routing.CustomAmountMax < routing.CustomAmountMin || routing.CustomAmountMax > common.MaxWalletQuota ||
		routing.CustomRouteThreshold < 0 || !slices.Contains([]string{"", "primary", "secondary"}, routing.CustomRouteGateway) {
		return invalid
	}
	if len(routing.SecondaryMethods) > 3 {
		return invalid
	}
	for _, method := range routing.SecondaryMethods {
		if !slices.Contains([]string{"alipay", "wxpay", "usdt"}, method) {
			return invalid
		}
	}
	needsSecondary := routing.Mode == "split" || routing.Mode == "secondary"
	needsPrimary := routing.Mode == "split"
	if len(routing.MethodRoutes) > 3 {
		return invalid
	}
	for method, rule := range routing.MethodRoutes {
		if !slices.Contains([]string{"alipay", "wxpay", "usdt"}, method) ||
			!slices.Contains([]string{"", "primary", "secondary", "split"}, rule.Mode) ||
			!slices.Contains([]string{"", "primary", "secondary"}, rule.LargeAmountGateway) ||
			rule.LargeAmountThreshold < 0 || rule.LargeAmountThreshold > common.MaxWalletQuota {
			return invalid
		}
		needsPrimary = needsPrimary || rule.Mode == "split"
		if rule.Mode == "secondary" || rule.Mode == "split" || rule.LargeAmountGateway == "secondary" {
			if !slices.Contains(routing.SecondaryMethods, method) {
				return invalid
			}
			needsSecondary = true
		}
	}
	if address != "" {
		u, err := url.Parse(address)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return invalid
		}
	}
	if privateKey != "" {
		if _, err := epay.ParseRSAPrivateKey(privateKey); err != nil {
			return common.NewMessage("The Epay merchant private key is missing or invalid")
		}
	}
	if publicKey != "" {
		if _, err := epay.ParseRSAPublicKey(publicKey); err != nil {
			return common.NewMessage("The Epay platform public key is missing or invalid")
		}
	}
	if needsSecondary {
		if address == "" || id == "" || privateKey == "" || publicKey == "" || len(routing.SecondaryMethods) == 0 {
			return invalid
		}
	}
	if needsPrimary && (primaryAddress == "" || primaryID == "") {
		return invalid
	}
	return nil
}
