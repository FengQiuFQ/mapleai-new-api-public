package cryptopay

import (
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func fixtureConfig() Config {
	return Config{Enabled: true, Chains: []Chain{{Name: "bsc", ChainID: 56, RPC: []string{"https://rpc.example"}, Confirmations: 15, ReorgWindow: 100, MaxRange: 100, SweepTo: "0x1111111111111111111111111111111111111111", MaxGasUnits: 100000, MaxGasPriceWei: "10000000000", MaxDailyGasWei: "100000000000000000", Assets: []Asset{{Token: "native", Symbol: "BNB", Decimals: 18, USDPerUnit: "300", Minimum: "0.000001", Maximum: "100"}}}}}
}
func TestCryptoChainConfigRejectsUnsafeScalesAndIdentities(t *testing.T) {
	require.NoError(t, fixtureConfig().Validate())
	for _, mutate := range []func(*Config){
		func(c *Config) { c.Chains[0].ChainID = 1 }, func(c *Config) { c.Chains[0].RPC = []string{"http://rpc.example"} }, func(c *Config) { c.Chains[0].RPC = []string{"https://user:secret@rpc.example"} },
		func(c *Config) { c.Chains[0].Assets[0].Decimals = 6 }, func(c *Config) { c.Chains[0].Assets[0].USDPerUnit = "1e2147483647" }, func(c *Config) { c.Chains[0].Assets[0].Minimum = "1e-2147483647" }, func(c *Config) { c.Chains[0].Assets[0].Maximum = strings.Repeat("9", 100) },
		func(c *Config) { c.Chains[0].MaxDailyGasWei = "0" }, func(c *Config) { c.Chains[0].InstantCredit = true }, func(c *Config) { c.Chains[0].ReorgWindow = 1 }, func(c *Config) { c.Chains = append(c.Chains, c.Chains[0]) },
	} {
		config := fixtureConfig()
		mutate(&config)
		assert.Error(t, config.Validate())
	}
}
func TestCryptoChainAmountRemainsExact(t *testing.T) {
	asset := Asset{Decimals: 6, Minimum: "0.000001", Maximum: "1000000000", USDPerUnit: "1.000001"}
	usd, err := CreditUSD("123456789012345", asset)
	require.NoError(t, err)
	assert.Equal(t, "123456912.469134012345", usd.String())
	for _, raw := range []string{"0", "-1", "+1", "01", strings.Repeat("9", 90)} {
		_, err := CreditUSD(raw, asset)
		assert.Error(t, err)
	}
	asset.Decimals = -1
	_, err = CreditUSD("1", asset)
	assert.Error(t, err)
}

func TestCryptoSharedConfigurationRules(t *testing.T) {
	fixture := func() Config {
		cfg := fixtureConfig()
		cfg.Enabled = false
		token := "0x6666666666666666666666666666666666666666"
		cfg.Chains[0].Assets = []Asset{{Token: token, Symbol: "USDT", Decimals: 6, USDPerUnit: "1", Minimum: "1", Maximum: "1000"}}
		cfg.SharedAddress = &SharedConfig{Enabled: true, Chains: map[string]SharedChain{"bsc": {Enabled: true, ReceiveAddress: "0x5555555555555555555555555555555555555555", Tokens: []string{token}}}, MinAmount: "1", MaxAmount: "1000", OrderTTLMinutes: 15, AmountStep: "0.0001", MaxActiveOrdersPerUser: 1, SlotReuseCooldownMinutes: 15, BonusPercent: "0"}
		return cfg
	}
	require.NoError(t, fixture().Validate())
	for _, mutate := range []func(*Config){
		func(c *Config) { c.SharedAddress.AmountStep = "0.00001" },
		func(c *Config) { c.SharedAddress.MinAmount = "1.001" },
		func(c *Config) { c.SharedAddress.MaxAmount = "0.1" },
		func(c *Config) { c.SharedAddress.BonusPercent = "101" },
		func(c *Config) { c.SharedAddress.OrderTTLMinutes = 121 },
		func(c *Config) { c.SharedAddress.MaxActiveOrdersPerUser = 0 },
		func(c *Config) { c.Chains[0].Assets[0].Decimals = 2 },
		func(c *Config) {
			entry := c.SharedAddress.Chains["bsc"]
			entry.Tokens = []string{"native"}
			c.SharedAddress.Chains["bsc"] = entry
		},
		func(c *Config) {
			entry := c.SharedAddress.Chains["bsc"]
			entry.ReceiveAddress = c.Chains[0].SweepTo
			c.SharedAddress.Chains["bsc"] = entry
		},
		func(c *Config) { c.SharedAddress.Chains = map[string]SharedChain{} },
	} {
		cfg := fixture()
		mutate(&cfg)
		assert.Error(t, cfg.Validate())
	}
	assert.EqualValues(t, 64, SharedConfirmationFloor("ethereum", 1))
	assert.EqualValues(t, 3, SharedConfirmationFloor("bsc", 1))
	assert.EqualValues(t, 5, SharedConfirmationFloor("base", 1))
	assert.EqualValues(t, 80, SharedConfirmationFloor("ethereum", 80))
}
