package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cryptopay"
	"github.com/QuantumNous/new-api/pkg/cryptopay/rpc"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sharedRPCFixture struct {
	mu                                 sync.Mutex
	head, block                        uint64
	stamp                              int64
	hash, token, receiver, sender, raw string
	indices                            []int
	missing, outage                    bool
}

func (f *sharedRPCFixture) blockHash(number uint64) string {
	return fmt.Sprintf("0x%064x", number+1000)
}
func (f *sharedRPCFixture) logs() []any {
	logs := []any{}
	if f.missing {
		return logs
	}
	for _, index := range f.indices {
		amount, _ := hexutil.DecodeBig("0x1")
		amount.SetString(f.raw, 10)
		logs = append(logs, map[string]any{"address": f.token, "topics": []string{"0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef", "0x" + strings.Repeat("0", 24) + strings.TrimPrefix(f.sender, "0x"), "0x" + strings.Repeat("0", 24) + strings.TrimPrefix(f.receiver, "0x")}, "data": fmt.Sprintf("0x%064x", amount), "logIndex": hexutil.EncodeUint64(uint64(index)), "blockNumber": hexutil.EncodeUint64(f.block), "blockHash": f.blockHash(f.block), "transactionHash": f.hash, "removed": false})
	}
	return logs
}
func (f *sharedRPCFixture) transport(r *http.Request) (*http.Response, error) {
	var request struct {
		ID     common.RawMessage   `json:"id"`
		Method string              `json:"method"`
		Params []common.RawMessage `json:"params"`
	}
	if err := common.DecodeJson(r.Body, &request); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	arg := func(index int) string {
		var value string
		if index < len(request.Params) {
			_ = common.Unmarshal(request.Params[index], &value)
		}
		return value
	}
	var result any
	var failure any
	switch request.Method {
	case "eth_chainId":
		result = "0x38"
	case "eth_blockNumber":
		result = hexutil.EncodeUint64(f.head)
	case "eth_getBlockByNumber":
		n := f.head
		if arg(0) != "finalized" && arg(0) != "safe" {
			var err error
			n, err = hexutil.DecodeUint64(arg(0))
			if err != nil {
				return nil, err
			}
		}
		result = map[string]any{"number": hexutil.EncodeUint64(n), "hash": f.blockHash(n), "parentHash": f.blockHash(n - 1), "timestamp": hexutil.EncodeUint64(uint64(f.stamp)), "transactions": []any{}}
	case "eth_getTransactionReceipt":
		if f.outage {
			failure = map[string]any{"code": -32603, "message": "fixture inconclusive RPC outage"}
			break
		}
		if !f.missing && strings.EqualFold(arg(0), f.hash) {
			result = map[string]any{"status": "0x1", "blockNumber": hexutil.EncodeUint64(f.block), "blockHash": f.blockHash(f.block), "transactionHash": f.hash, "logs": f.logs()}
		}
	case "eth_getLogs":
		var filter struct {
			FromBlock string `json:"fromBlock"`
			ToBlock   string `json:"toBlock"`
		}
		_ = common.Unmarshal(request.Params[0], &filter)
		from, _ := hexutil.DecodeUint64(filter.FromBlock)
		to, _ := hexutil.DecodeUint64(filter.ToBlock)
		result = []any{}
		if f.block >= from && f.block <= to {
			result = f.logs()
		}
	case "eth_call":
		result = "0x" + strings.Repeat("0", 63) + "6"
	default:
		failure = map[string]any{"code": -32601, "message": "unexpected fixture method: " + request.Method}
	}
	response := map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result}
	if failure != nil {
		delete(response, "result")
		response["error"] = failure
	}
	raw, err := common.Marshal(response)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(raw)), Request: r}, nil
}

func newSharedServiceFixture(t *testing.T) (*CryptoChainService, *sharedRPCFixture, cryptopay.Config, model.User, model.CryptoSharedOrder, string) {
	t.Helper()
	s, _, cfg, user, owned := newCryptoChainFixture(t)
	token := "0x6666666666666666666666666666666666666666"
	cfg.Enabled = false
	cfg.Chains[0].Assets = []cryptopay.Asset{{Token: token, Symbol: "USDT", Decimals: 6, USDPerUnit: "1", Minimum: "1", Maximum: "1000"}}
	cfg.SharedAddress = &cryptopay.SharedConfig{Enabled: true, Chains: map[string]cryptopay.SharedChain{"bsc": {Enabled: true, ReceiveAddress: "0x5555555555555555555555555555555555555555", Tokens: []string{token}}}, MinAmount: "1", MaxAmount: "1000", OrderTTLMinutes: 15, AmountStep: "0.0001", MaxActiveOrdersPerUser: 5, SlotReuseCooldownMinutes: 15, BonusPercent: "0"}
	require.NoError(t, s.Configure(cfg, user.Id))
	cfg.Revision++
	order, err := CreateCryptoSharedOrder(user.Id, "bsc", token, "10")
	require.NoError(t, err)
	f := &sharedRPCFixture{head: 102, block: 100, stamp: order.CreatedAt, hash: fmt.Sprintf("0x%064x", 9), token: token, receiver: order.ReceiveAddress, sender: "0x7777777777777777777777777777777777777777", raw: order.Raw, indices: []int{0}}
	client := &http.Client{Transport: chainFixtureTransport(f.transport), Timeout: time.Second}
	s.pool = func(chain cryptopay.Chain) *rpc.Pool {
		return rpc.NewPoolWithHTTPClient(strings.Join(chain.RPC, ","), client)
	}
	return s, f, cfg, user, order, owned.Address
}

func TestCryptoSharedOrderServiceFinalityDrainsAfterDisable(t *testing.T) {
	s, f, cfg, user, order, _ := newSharedServiceFixture(t)
	require.NoError(t, s.Scan(context.Background(), "bsc", cfg.Revision))
	stored, err := model.GetCryptoSharedOrder(order.ID, user.Id)
	require.NoError(t, err)
	assert.Equal(t, "confirming", stored.Status)
	require.NoError(t, model.DB.First(&user, user.Id).Error)
	assert.Equal(t, 10, user.Quota)
	cfg.SharedAddress.Enabled = false
	require.NoError(t, s.Configure(cfg, user.Id))
	cfg.Revision++
	f.mu.Lock()
	f.head = 104
	f.mu.Unlock()
	require.NoError(t, s.Scan(context.Background(), "bsc", cfg.Revision))
	stored, err = model.GetCryptoSharedOrder(order.ID, user.Id)
	require.NoError(t, err)
	assert.Equal(t, "paid", stored.Status)
	require.NoError(t, model.DB.First(&user, user.Id).Error)
	assert.Equal(t, 10+order.ExpectedQuota, user.Quota)
	var effects int64
	require.NoError(t, model.DB.Model(&model.CryptoSharedEffect{}).Count(&effects).Error)
	assert.EqualValues(t, 1, effects)
	_, err = CreateCryptoSharedOrder(user.Id, "bsc", order.TokenContract, "11")
	assert.Error(t, err)
}

func TestCryptoSharedOrderManualAmbiguousLogsAndOwnedSender(t *testing.T) {
	s, f, _, user, order, owned := newSharedServiceFixture(t)
	f.mu.Lock()
	f.head = 104
	f.indices = []int{0, 1}
	f.mu.Unlock()
	_, err := s.ConfirmSharedOrder(context.Background(), order.ID, order.Version, f.hash, nil, "fixture")
	require.Error(t, err)
	var rule *cryptopay.RuleError
	require.ErrorAs(t, err, &rule)
	assert.Equal(t, "TX_AMBIGUOUS_LOG", rule.Code)
	index := 1
	f.mu.Lock()
	f.sender = owned
	f.mu.Unlock()
	_, err = s.ConfirmSharedOrder(context.Background(), order.ID, order.Version, f.hash, &index, "fixture")
	require.ErrorAs(t, err, &rule)
	assert.Equal(t, "TX_OWN_SENDER", rule.Code)
	f.mu.Lock()
	f.sender = "0x7777777777777777777777777777777777777777"
	f.mu.Unlock()
	paid, err := s.ConfirmSharedOrder(context.Background(), order.ID, order.Version, f.hash, &index, "fixture exact log")
	require.NoError(t, err)
	assert.Equal(t, "paid", paid.Status)
	assert.Equal(t, 1, paid.LogIndex)
	require.NoError(t, model.DB.First(&user, user.Id).Error)
	assert.Equal(t, 10+order.ExpectedQuota, user.Quota)
}

func TestCryptoSharedOrderRPCOutageDoesNotBecomeReorg(t *testing.T) {
	s, f, cfg, user, order, _ := newSharedServiceFixture(t)
	require.NoError(t, s.Scan(context.Background(), "bsc", cfg.Revision))
	f.mu.Lock()
	f.outage = true
	f.mu.Unlock()
	err := s.Scan(context.Background(), "bsc", cfg.Revision)
	assert.Error(t, err)
	stored, err := model.GetCryptoSharedOrder(order.ID, user.Id)
	require.NoError(t, err)
	assert.Equal(t, "confirming", stored.Status)
	assert.NotEmpty(t, stored.TxHash)
	require.NoError(t, model.DB.First(&user, user.Id).Error)
	assert.Equal(t, 10, user.Quota)
}

func TestCryptoChainERC20SweepAcceptsPaddedABIValues(t *testing.T) {
	s, f, cfg, user, address := newCryptoChainFixture(t)
	token := "0x6666666666666666666666666666666666666666"
	cfg.Chains[0].Assets = []cryptopay.Asset{{Token: token, Symbol: "USDT", Decimals: 6, USDPerUnit: "1", Minimum: "1", Maximum: "1000"}}
	require.NoError(t, s.Configure(cfg, user.Id))
	cfg.Revision++
	lease, err := model.AcquireCryptoChainLease("fixture-ledger", "fixture", time.Minute, cfg.Revision)
	require.NoError(t, err)
	row, err := model.RecordCryptoChainDeposit(lease, model.CryptoChainDeposit{Chain: "bsc", TxHash: fmt.Sprintf("0x%064x", 11), LogIndex: 0, From: "0x7777777777777777777777777777777777777777", To: address.Address, Token: token, Raw: "1000000", Decimals: 6, UserID: user.Id, BlockNumber: 100, BlockHash: fmt.Sprintf("0x%064x", 1100)})
	require.NoError(t, err)
	_, err = model.CreditCryptoChainDeposit(lease, row.ID, 100, "1", false)
	require.NoError(t, err)
	require.NoError(t, model.ReleaseCryptoChainLease(lease))
	f.mu.Lock()
	f.token = token
	f.mu.Unlock()
	preview, err := s.Sweep(context.Background(), "bsc", address.ID, token, true, cfg.Revision)
	require.NoError(t, err)
	assert.Equal(t, "1000000", preview.Raw)
	assert.Equal(t, "dry_run", preview.State)
	assert.Empty(t, f.sends)
	var jobs int64
	require.NoError(t, model.DB.Model(&model.CryptoChainSweep{}).Count(&jobs).Error)
	assert.Zero(t, jobs)
}
