// Package cryptopay hosts portable chain payment contracts. RPC, receipt
// verification, HD derivation and Shamir algorithms derive from sub2api's
// LGPL-3.0 cryptopay at reference 77003c18; see LICENSE.LGPL-3.0 and SOURCE.json.
package cryptopay

import (
	"errors"
	"math/big"
	"net/url"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/shopspring/decimal"
)

var ErrConflict = errors.New("crypto chain state changed concurrently")
var ErrDisabled = errors.New("crypto chain payments are disabled")
var ErrLocked = errors.New("crypto chain signer is locked")

type RuleError struct {
	Code    string
	Message string
}

func (e *RuleError) Error() string    { return e.Message }
func Rule(code, message string) error { return &RuleError{Code: code, Message: message} }

type Asset struct {
	Token      string `json:"token"`
	Symbol     string `json:"symbol"`
	Decimals   int    `json:"decimals"`
	USDPerUnit string `json:"usd_per_unit"`
	Minimum    string `json:"minimum"`
	Maximum    string `json:"maximum"`
}

type Chain struct {
	Name                string   `json:"name"`
	ChainID             uint64   `json:"chain_id"`
	RPC                 []string `json:"rpc"`
	Confirmations       uint64   `json:"confirmations"`
	ReorgWindow         uint64   `json:"reorg_window"`
	StartBlock          uint64   `json:"start_block"`
	MaxRange            uint64   `json:"max_range"`
	Assets              []Asset  `json:"assets"`
	SweepTo             string   `json:"sweep_to"`
	MaxGasPriceWei      string   `json:"max_gas_price_wei"`
	MaxGasUnits         uint64   `json:"max_gas_units"`
	AutoSweep           bool     `json:"auto_sweep"`
	MaxDailyGasWei      string   `json:"max_daily_gas_wei"`
	InstantCredit       bool     `json:"instant_credit"`
	InstantCreditUSDMax string   `json:"instant_credit_usd_max"`
}

type Config struct {
	Enabled       bool          `json:"enabled"`
	Revision      int64         `json:"revision"`
	Chains        []Chain       `json:"chains"`
	SharedAddress *SharedConfig `json:"shared_address,omitempty"`
}

// Shared deposits use an exact amount slot and always wait for finality. They
// never share an HD address or a provisional wallet-credit path.
type SharedChain struct {
	Enabled        bool     `json:"enabled"`
	ReceiveAddress string   `json:"receive_address"`
	Tokens         []string `json:"tokens"`
}

type SharedConfig struct {
	Enabled                  bool                   `json:"enabled"`
	Chains                   map[string]SharedChain `json:"chains"`
	MinAmount                string                 `json:"min_amount"`
	MaxAmount                string                 `json:"max_amount"`
	OrderTTLMinutes          int                    `json:"order_ttl_minutes"`
	AmountStep               string                 `json:"amount_step"`
	MaxActiveOrdersPerUser   int                    `json:"max_active_orders_per_user"`
	UserCooldownSeconds      int                    `json:"user_cooldown_seconds"`
	SlotReuseCooldownMinutes int                    `json:"slot_reuse_cooldown_minutes"`
	BonusPercent             string                 `json:"bonus_percent"`
}

func SharedConfirmationFloor(chain string, configured uint64) uint64 {
	floors := map[string]uint64{"ethereum": 64, "bsc": 3, "polygon": 5, "plasma": 5, "arbitrum": 5, "base": 5, "xlayer": 5}
	return max(configured, floors[chain])
}

func (c Config) SharedEnabled() bool {
	return c.SharedAddress != nil && c.SharedAddress.Enabled
}

func (c Config) SharedChain(name string) (SharedChain, bool) {
	if !c.SharedEnabled() {
		return SharedChain{}, false
	}
	entry, ok := c.SharedAddress.Chains[name]
	return entry, ok && entry.Enabled
}

func (s SharedConfig) Validate(chains []Chain) error {
	minimum, e1 := boundedDecimal(s.MinAmount)
	maximum, e2 := boundedDecimal(s.MaxAmount)
	bonus, e3 := boundedDecimal(s.BonusPercent)
	if e1 != nil || e2 != nil || e3 != nil || minimum.LessThan(decimal.RequireFromString("0.1")) || minimum.GreaterThan(decimal.NewFromInt(100000)) || maximum.LessThan(minimum) || maximum.GreaterThan(decimal.NewFromInt(1000000)) || minimum.Exponent() < -2 || maximum.Exponent() < -2 || bonus.IsNegative() || bonus.GreaterThan(decimal.NewFromInt(100)) || bonus.Exponent() < -4 {
		return errors.New("invalid shared deposit amount or bonus bounds")
	}
	if (s.AmountStep != "0.01" && s.AmountStep != "0.001" && s.AmountStep != "0.0001") || s.OrderTTLMinutes < 5 || s.OrderTTLMinutes > 120 || s.MaxActiveOrdersPerUser < 1 || s.MaxActiveOrdersPerUser > 5 || s.UserCooldownSeconds < 0 || s.UserCooldownSeconds > 3600 || s.SlotReuseCooldownMinutes < 5 || s.SlotReuseCooldownMinutes > 120 || len(s.Chains) > 16 {
		return errors.New("invalid shared deposit order limits")
	}
	active := 0
	for name, entry := range s.Chains {
		var chain *Chain
		for i := range chains {
			if chains[i].Name == name {
				chain = &chains[i]
				break
			}
		}
		if chain == nil || !common.IsHexAddress(entry.ReceiveAddress) || common.HexToAddress(entry.ReceiveAddress) == (common.Address{}) || len(entry.Tokens) == 0 || len(entry.Tokens) > 32 {
			return errors.New("invalid shared deposit network or receiving address")
		}
		for _, network := range chains {
			if strings.EqualFold(entry.ReceiveAddress, network.SweepTo) {
				return errors.New("shared receiving address overlaps a sweep destination")
			}
		}
		seen := map[string]bool{}
		for _, token := range entry.Tokens {
			asset, ok := chain.Asset(token)
			if !ok || asset.Token == "native" || seen[strings.ToLower(token)] || asset.Decimals < -int(decimal.RequireFromString(s.AmountStep).Exponent()) {
				return errors.New("shared deposits require distinct configured ERC-20 assets with sufficient precision")
			}
			seen[strings.ToLower(token)] = true
		}
		if entry.Enabled {
			active++
		}
	}
	if s.Enabled && active == 0 {
		return errors.New("shared deposits require an enabled network")
	}
	return nil
}

func (c Config) Validate() error {
	if len(c.Chains) > 16 || c.Revision < 0 {
		return errors.New("invalid crypto chain configuration")
	}
	seen := map[string]bool{}
	ids := map[string]uint64{"ethereum": 1, "bsc": 56, "polygon": 137, "plasma": 9745, "arbitrum": 42161, "base": 8453, "xlayer": 196}
	for _, chain := range c.Chains {
		if seen[chain.Name] || ids[chain.Name] == 0 || ids[chain.Name] != chain.ChainID {
			return errors.New("unsupported or duplicate crypto chain")
		}
		seen[chain.Name] = true
		if chain.InstantCredit {
			n, err := boundedDecimal(chain.InstantCreditUSDMax)
			if err != nil || !n.IsPositive() || n.GreaterThan(decimal.NewFromInt(1000000000)) {
				return errors.New("invalid instant credit limit")
			}
		}
		if len(chain.RPC) < 1 || len(chain.RPC) > 16 || chain.Confirmations < 1 || chain.Confirmations > 10000 || chain.ReorgWindow < chain.Confirmations || chain.ReorgWindow > 10000 || chain.MaxRange < 1 || chain.MaxRange > 2000 || len(chain.Assets) < 1 || len(chain.Assets) > 32 {
			return errors.New("invalid crypto chain scan limits")
		}
		for _, endpoint := range chain.RPC {
			u, err := url.Parse(endpoint)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
				return errors.New("RPC endpoint requires HTTPS")
			}
		}
		if !common.IsHexAddress(chain.SweepTo) || strings.EqualFold(chain.SweepTo, "0x0000000000000000000000000000000000000000") || chain.MaxGasUnits < 21000 || chain.MaxGasUnits > 1000000 {
			return errors.New("invalid sweep destination or gas limit")
		}
		gas, ok := new(big.Int).SetString(chain.MaxGasPriceWei, 10)
		if !ok || gas.Sign() <= 0 || gas.BitLen() > 128 {
			return errors.New("invalid sweep gas price ceiling")
		}
		budget, ok := new(big.Int).SetString(chain.MaxDailyGasWei, 10)
		if !ok || budget.Sign() <= 0 || budget.BitLen() > 128 {
			return errors.New("invalid daily hot gas budget")
		}
		tokens := map[string]bool{}
		for _, asset := range chain.Assets {
			token := strings.ToLower(asset.Token)
			if tokens[token] || (token != "native" && (!common.IsHexAddress(token) || common.HexToAddress(token) == (common.Address{}))) || asset.Decimals < 0 || asset.Decimals > 36 || token == "native" && asset.Decimals != 18 || len(asset.Symbol) == 0 || len(asset.Symbol) > 20 {
				return errors.New("invalid or duplicate crypto asset")
			}
			tokens[token] = true
			rate, e1 := boundedDecimal(asset.USDPerUnit)
			min, e2 := boundedDecimal(asset.Minimum)
			max, e3 := boundedDecimal(asset.Maximum)
			if e1 != nil || e2 != nil || e3 != nil || !rate.IsPositive() || !min.IsPositive() || rate.GreaterThan(decimal.NewFromInt(1000000000)) || max.LessThan(min) || max.GreaterThan(decimal.NewFromInt(1000000000)) {
				return errors.New("invalid crypto asset price or bounds")
			}
		}
	}
	if c.Enabled && len(c.Chains) == 0 {
		return errors.New("enabled crypto payment requires a chain")
	}
	if c.SharedAddress != nil {
		if err := c.SharedAddress.Validate(c.Chains); err != nil {
			return err
		}
	}
	return nil
}

func boundedDecimal(raw string) (decimal.Decimal, error) {
	if len(raw) == 0 || len(raw) > 64 {
		return decimal.Zero, errors.New("invalid decimal length")
	}
	n, err := decimal.NewFromString(raw)
	if err != nil || n.Exponent() < -36 || n.Exponent() > 18 || n.Coefficient().BitLen() > 256 {
		return decimal.Zero, errors.New("decimal scale exceeds limits")
	}
	return n, nil
}

func (c Chain) Asset(token string) (Asset, bool) {
	for _, asset := range c.Assets {
		if strings.EqualFold(asset.Token, token) {
			return asset, true
		}
	}
	return Asset{}, false
}

// CreditUSD is exact; a token's raw integer never passes through float64.
func CreditUSD(raw string, asset Asset) (decimal.Decimal, error) {
	amount, ok := new(big.Int).SetString(raw, 10)
	if !ok || amount.Sign() <= 0 || amount.BitLen() > 256 || amount.String() != raw || asset.Decimals < 0 || asset.Decimals > 36 {
		return decimal.Zero, errors.New("invalid crypto raw amount")
	}
	value := decimal.NewFromBigInt(amount, -int32(asset.Decimals))
	minimum, e1 := boundedDecimal(asset.Minimum)
	maximum, e2 := boundedDecimal(asset.Maximum)
	rate, e3 := boundedDecimal(asset.USDPerUnit)
	if e1 != nil || e2 != nil || e3 != nil || !rate.IsPositive() || value.LessThan(minimum) || value.GreaterThan(maximum) {
		return decimal.Zero, errors.New("crypto amount is outside configured limits")
	}
	return value.Mul(rate), nil
}
