package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cryptopay"
	"github.com/QuantumNous/new-api/pkg/cryptopay/rpc"
	"github.com/QuantumNous/new-api/pkg/cryptopay/scanner"
	"github.com/QuantumNous/new-api/pkg/cryptopay/wallet"
	geth "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type chainFixtureTransport func(*http.Request) (*http.Response, error)

func (f chainFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type chainRPCFixture struct {
	mu                                                             sync.Mutex
	head, finalized, depositBlock, failBlock                       uint64
	chainID                                                        uint64
	reorg, depositEnabled, receiptError, failSend, mined, reverted bool
	staleDepositReceipt                                            bool
	token                                                          string
	source, hot                                                    string
	sends                                                          []string
	txs                                                            map[string]*types.Transaction
	credited                                                       map[string]bool
	balances                                                       map[string]*big.Int
	fullBlocks                                                     []uint64
	gasCalls                                                       int
	gasFailure                                                     bool
}

func (f *chainRPCFixture) blockHash(n uint64) string {
	if f.reorg {
		return fmt.Sprintf("0x%064x", n+10000)
	}
	return fmt.Sprintf("0x%064x", n+1000)
}
func (f *chainRPCFixture) transport(r *http.Request) (*http.Response, error) {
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
	arg := func(i int) string {
		var value string
		if i < len(request.Params) {
			_ = common.Unmarshal(request.Params[i], &value)
		}
		return value
	}
	var result any
	var failure any
	depositHash := fmt.Sprintf("0x%064x", 1)
	switch request.Method {
	case "eth_chainId":
		result = hexutil.EncodeUint64(f.chainID)
	case "eth_blockNumber":
		result = hexutil.EncodeUint64(f.head)
	case "eth_getBlockByNumber":
		n := f.head
		if arg(0) == "finalized" || arg(0) == "safe" {
			n = f.finalized
		} else {
			value, err := hexutil.DecodeUint64(arg(0))
			if err != nil {
				return nil, err
			}
			n = value
		}
		if n == f.failBlock && n != 0 {
			failure = map[string]any{"code": -32000, "message": "fixture missing block"}
			break
		}
		var full bool
		if len(request.Params) > 1 {
			_ = common.Unmarshal(request.Params[1], &full)
		}
		transactions := []any{}
		if full {
			f.fullBlocks = append(f.fullBlocks, n)
			if f.depositEnabled && n == f.depositBlock && !f.staleDepositReceipt {
				transactions = append(transactions, map[string]any{"hash": depositHash, "from": "0x2222222222222222222222222222222222222222", "to": f.source, "value": "0xde0b6b3a7640000"})
			}
		}
		result = map[string]any{"number": hexutil.EncodeUint64(n), "hash": f.blockHash(n), "parentHash": f.blockHash(n - 1), "timestamp": "0x6553f100", "transactions": transactions}
	case "eth_getTransactionReceipt":
		if f.receiptError {
			failure = map[string]any{"code": -32000, "message": "fixture receipt service unavailable"}
			break
		}
		hash := arg(0)
		if hash == depositHash && f.depositEnabled {
			hashProof := f.blockHash(f.depositBlock)
			if f.staleDepositReceipt {
				hashProof = fmt.Sprintf("0x%064x", f.depositBlock+1000)
			}
			result = map[string]any{"status": "0x1", "blockNumber": hexutil.EncodeUint64(f.depositBlock), "blockHash": hashProof, "transactionHash": hash, "logs": []any{}}
			break
		}
		if tx, ok := f.txs[strings.ToLower(hash)]; ok && f.mined {
			status := "0x1"
			if f.reverted {
				status = "0x0"
			}
			logs := []any{}
			if f.token != "" && strings.EqualFold(tx.To().Hex(), f.token) && !f.reverted {
				sender, _ := types.Sender(types.LatestSignerForChainID(tx.ChainId()), tx)
				logs = append(logs, map[string]any{"address": f.token, "topics": []string{"0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef", "0x" + hex.EncodeToString(geth.LeftPadBytes(sender.Bytes(), 32)), "0x" + hex.EncodeToString(tx.Data()[4:36])}, "data": "0x" + hex.EncodeToString(tx.Data()[36:68]), "logIndex": "0x0", "blockNumber": "0xcd", "blockHash": f.blockHash(205), "transactionHash": hash, "removed": false})
			}
			result = map[string]any{"status": status, "blockNumber": "0xcd", "blockHash": f.blockHash(205), "transactionHash": hash, "logs": logs, "gasUsed": "0x5208", "effectiveGasPrice": hexutil.EncodeBig(tx.GasPrice())}
			if !f.credited[hash] && !f.reverted {
				destination := strings.ToLower(tx.To().Hex())
				if f.balances[destination] == nil {
					f.balances[destination] = new(big.Int)
				}
				f.balances[destination].Add(f.balances[destination], tx.Value())
				f.credited[hash] = true
			}
		}
	case "eth_getTransactionByHash":
		hash := arg(0)
		if hash == depositHash {
			result = map[string]any{"hash": hash, "from": "0x2222222222222222222222222222222222222222", "to": f.source, "value": "0xde0b6b3a7640000"}
			break
		}
		if tx, ok := f.txs[strings.ToLower(hash)]; ok {
			sender, _ := types.Sender(types.LatestSignerForChainID(tx.ChainId()), tx)
			result = map[string]any{"hash": hash, "from": sender.Hex(), "to": tx.To().Hex(), "value": hexutil.EncodeBig(tx.Value())}
		}
	case "eth_getBalance":
		value := f.balances[strings.ToLower(arg(0))]
		if value == nil {
			value = new(big.Int)
		}
		result = hexutil.EncodeBig(value)
	case "eth_gasPrice":
		f.gasCalls++
		if f.gasFailure {
			failure = map[string]any{"code": -32601, "message": "fixture gas quote unavailable"}
		} else {
			result = "0x3b9aca00"
		}
	case "eth_estimateGas":
		result = "0x5208"
	case "eth_getTransactionCount":
		next := uint64(0)
		for _, tx := range f.txs {
			sender, _ := types.Sender(types.LatestSignerForChainID(tx.ChainId()), tx)
			if strings.EqualFold(sender.Hex(), arg(0)) && (arg(1) == "pending" || f.mined) {
				next = max(next, tx.Nonce()+1)
			}
		}
		result = hexutil.EncodeUint64(next)
	case "eth_call":
		var call map[string]string
		_ = common.Unmarshal(request.Params[0], &call)
		switch {
		case call["data"] == "0x313ce567":
			result = "0x" + strings.Repeat("0", 62) + "06"
		case strings.HasPrefix(call["data"], "0x70a08231"):
			result = "0x" + fmt.Sprintf("%064x", 1000000)
		default:
			failure = map[string]any{"code": -32601, "message": "unknown fixture eth_call"}
		}
	case "eth_sendRawTransaction":
		raw := arg(0)
		f.sends = append(f.sends, raw)
		data, err := hexutil.Decode(raw)
		if err != nil {
			return nil, err
		}
		var tx types.Transaction
		if err := tx.UnmarshalBinary(data); err != nil {
			return nil, err
		}
		hash := strings.ToLower(tx.Hash().Hex())
		f.txs[hash] = &tx
		if f.failSend {
			failure = map[string]any{"code": -32603, "message": "fixture broadcast timeout"}
		} else {
			result = tx.Hash().Hex()
		}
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

func newCryptoChainFixture(t *testing.T) (*CryptoChainService, *chainRPCFixture, cryptopay.Config, model.User, model.CryptoChainAddress) {
	t.Helper()
	t.Setenv("CRYPTO_CHAIN_CONFIG_KEY", strings.Repeat("ab", 32))
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previousDB, previousLog := model.DB, model.LOG_DB
	previousMain, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis, previousBatch := common.RedisEnabled, common.BatchUpdateEnabled
	model.DB, model.LOG_DB = db, nil
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled, common.BatchUpdateEnabled = false, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLog
		common.SetDatabaseTypes(previousMain, previousLogType)
		common.RedisEnabled, common.BatchUpdateEnabled = previousRedis, previousBatch
		_ = sqlDB.Close()
	})
	require.NoError(t, model.MigrateCryptoChain(db))
	require.NoError(t, db.AutoMigrate(&model.User{}))
	user := model.User{Username: "chain-fixture", AffCode: "chainfix", Status: common.UserStatusEnabled, Quota: 10}
	require.NoError(t, db.Create(&user).Error)
	digest := sha256.Sum256([]byte(t.Name()))
	endpoint := "https://fixture-" + hex.EncodeToString(digest[:8]) + ".example"
	f := &chainRPCFixture{head: 102, finalized: 102, depositBlock: 100, chainID: 56, depositEnabled: true, txs: map[string]*types.Transaction{}, credited: map[string]bool{}, balances: map[string]*big.Int{}}
	client := &http.Client{Transport: chainFixtureTransport(f.transport), Timeout: time.Second}
	s := &CryptoChainService{pool: func(cryptopay.Chain) *rpc.Pool { return rpc.NewPoolWithHTTPClient(endpoint, client) }}
	config := cryptopay.Config{Enabled: true, Chains: []cryptopay.Chain{{Name: "bsc", ChainID: 56, RPC: []string{endpoint}, Confirmations: 1, ReorgWindow: 10, StartBlock: 100, MaxRange: 3, SweepTo: "0x3333333333333333333333333333333333333333", MaxGasUnits: 100000, MaxGasPriceWei: "10000000000", MaxDailyGasWei: "100000000000000000", Assets: []cryptopay.Asset{{Token: "native", Symbol: "BNB", Decimals: 18, USDPerUnit: "1", Minimum: "0.000001", Maximum: "100"}}}}}
	require.NoError(t, s.Configure(config, user.Id))
	config.Revision = 1
	shares, err := s.ImportVault(wallet.Seeds{Deposit: "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", Hot: "legal winner thank year wave sausage worth useful legal winner thank yellow"}, 0, user.Id, false)
	require.NoError(t, err)
	require.NoError(t, s.Unlock(shares[0], 1, time.Minute))
	address, err := s.Address(user.Id)
	require.NoError(t, err)
	f.source = address.Address
	vault, err := model.ReadCryptoChainVault()
	require.NoError(t, err)
	f.hot = vault.HotAddress
	f.balances[f.source] = new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
	f.balances[f.hot] = new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
	t.Cleanup(s.Vault.Lock)
	return s, f, config, user, address
}

func TestCryptoChainScanReceiptAndIdempotentCredit(t *testing.T) {
	s, f, _, user, _ := newCryptoChainFixture(t)
	require.NoError(t, s.Scan(context.Background(), "bsc"))
	require.NoError(t, s.Scan(context.Background(), "bsc"))
	rows, err := model.ListCryptoChainDeposits(user.Id, 100)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "credited", rows[0].State)
	assert.False(t, rows[0].Provisional)
	var stored model.User
	require.NoError(t, model.DB.First(&stored, user.Id).Error)
	assert.Equal(t, 10+int(common.QuotaPerUnit), stored.Quota)
	f.mu.Lock()
	f.receiptError = true
	f.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	assert.Error(t, s.Scan(ctx, "bsc"))
	require.NoError(t, model.DB.First(&stored, user.Id).Error)
	assert.Equal(t, 10+int(common.QuotaPerUnit), stored.Quota)
	row, err := model.ReadCryptoChainDeposit(rows[0].ID)
	require.NoError(t, err)
	assert.Equal(t, "credited", row.State)
}

func TestCryptoChainScanDoesNotAdvanceIncompleteWindow(t *testing.T) {
	s, f, _, _, _ := newCryptoChainFixture(t)
	f.failBlock = 101
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	assert.Error(t, s.Scan(ctx, "bsc"))
	cursor, err := model.ReadCryptoChainCursor("bsc")
	require.NoError(t, err)
	assert.Zero(t, cursor.Version)
	f.mu.Lock()
	f.failBlock = 0
	f.mu.Unlock()
	require.NoError(t, s.Scan(context.Background(), "bsc"))
	cursor, err = model.ReadCryptoChainCursor("bsc")
	require.NoError(t, err)
	assert.EqualValues(t, 102, cursor.BlockNumber)
}

func TestCryptoChainLockedVaultStillScansAndCredits(t *testing.T) {
	s, _, config, user, address := newCryptoChainFixture(t)
	s.Vault.Lock()
	require.False(t, s.Vault.Ready(1))
	for range 2 {
		require.NoError(t, s.Scan(t.Context(), "bsc", config.Revision))
	}
	rows, err := model.ListCryptoChainDeposits(user.Id, 100)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "credited", rows[0].State)
	var stored model.User
	require.NoError(t, model.DB.First(&stored, user.Id).Error)
	assert.Equal(t, 10+int(common.QuotaPerUnit), stored.Quota)
	cursor, err := model.ReadCryptoChainCursor("bsc")
	require.NoError(t, err)
	assert.EqualValues(t, 102, cursor.BlockNumber)
	_, err = s.Sweep(t.Context(), "bsc", address.ID, "native", false, config.Revision)
	require.Error(t, err, "new signed work still requires the vault share")
	var jobs int64
	require.NoError(t, model.DB.Model(&model.CryptoChainSweep{}).Count(&jobs).Error)
	assert.Zero(t, jobs)
	assert.False(t, s.Vault.Ready(1))
}

func TestCryptoChainScanCreditsEmptyUsernameExactlyOnce(t *testing.T) {
	s, _, _, user, _ := newCryptoChainFixture(t)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("username", "").Error)
	for range 2 {
		require.NoError(t, s.Scan(t.Context(), "bsc"))
	}
	var stored model.User
	require.NoError(t, model.DB.First(&stored, user.Id).Error)
	assert.Empty(t, stored.Username, "credit must preserve the actual account name")
	assert.Equal(t, 10+int(common.QuotaPerUnit), stored.Quota)
	var effects int64
	require.NoError(t, model.DB.Model(&model.CryptoChainEffect{}).Where("user_id = ? AND operation = ?", user.Id, "credit").Count(&effects).Error)
	assert.EqualValues(t, 1, effects)
}

func TestCryptoChainAutoSweepQuotesOncePerChainPass(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(fmt.Sprintf("failed_quote_%t", failed), func(t *testing.T) {
			s, f, config, _, first := newCryptoChainFixture(t)
			other := model.User{Username: "second-sweep-owner", AffCode: "second-sweep", Status: common.UserStatusEnabled}
			require.NoError(t, model.DB.Create(&other).Error)
			second, err := s.Address(other.Id)
			require.NoError(t, err)
			for i, address := range []model.CryptoChainAddress{first, second} {
				// Seed independently finalized ledger evidence; this test isolates
				// the worker's quote budget, not deposit receipt verification.
				require.NoError(t, model.DB.Create(&model.CryptoChainDeposit{
					Identity: fmt.Sprintf("sweep-quote-%d", i), Chain: "bsc", To: address.Address,
					Token: "native", Raw: "1000000000000000000", State: "credited", UserID: address.UserID,
				}).Error)
				f.balances[address.Address] = new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
			}
			config.Chains[0].AutoSweep = true
			f.gasFailure = failed
			s.recoverAndSweep(t.Context(), config)
			f.mu.Lock()
			calls := f.gasCalls
			f.gasFailure = false
			f.mu.Unlock()
			require.Equal(t, 1, calls, "both success and error belong to the whole pass")
			var jobs []model.CryptoChainSweep
			require.NoError(t, model.DB.Order("id").Find(&jobs).Error)
			if failed {
				require.Empty(t, jobs, "an unavailable quote must not invent a signed plan")
				s.recoverAndSweep(t.Context(), config)
				f.mu.Lock()
				calls = f.gasCalls
				f.mu.Unlock()
				require.Equal(t, 2, calls, "a new pass owns a new quote after an earlier failure")
				require.NoError(t, model.DB.Order("id").Find(&jobs).Error)
			}
			require.Len(t, jobs, 2)
			for _, job := range jobs {
				assert.Equal(t, "broadcast", job.State)
				assert.Equal(t, "1000000000", job.GasPrice)
				assert.NotEmpty(t, job.SignedRaw)
			}
		})
	}
}

func TestCryptoChainSweepPersistsThenResendsExactBytes(t *testing.T) {
	s, f, config, user, address := newCryptoChainFixture(t)
	require.NoError(t, s.Scan(context.Background(), "bsc"))
	f.failSend = true
	row, err := s.Sweep(context.Background(), "bsc", address.ID, "native", false, config.Revision)
	require.Error(t, err)
	assert.Equal(t, "signed", row.State)
	assert.NotEmpty(t, row.SignedRaw)
	stored, err := model.ReadCryptoChainSweep(row.ID)
	require.NoError(t, err)
	assert.Equal(t, row.SignedRaw, stored.SignedRaw)
	s.Vault.Lock()
	f.mu.Lock()
	f.failSend = false
	f.mu.Unlock()
	row, err = s.ResumeSweep(context.Background(), row.ID, row.Version)
	require.NoError(t, err)
	assert.Equal(t, "broadcast", row.State)
	f.mu.Lock()
	for _, raw := range f.sends {
		assert.Equal(t, "0x"+stored.SignedRaw, raw)
	}
	f.mined = true
	f.head = 210
	f.finalized = 210
	f.mu.Unlock()
	row, err = s.ResumeSweep(context.Background(), row.ID, row.Version)
	require.NoError(t, err)
	assert.Equal(t, "swept", row.State)
	assert.Equal(t, "21000000000000", row.GasSpent)
	var count int64
	require.NoError(t, model.DB.Model(&model.CryptoChainSweep{}).Count(&count).Error)
	assert.EqualValues(t, 1, count)
	deposits, err := model.ListCryptoChainDeposits(user.Id, 100)
	require.NoError(t, err)
	assert.Len(t, deposits, 1)
}

func TestCryptoChainSignedPlanRejectsEveryChangedField(t *testing.T) {
	s, _, config, _, address := newCryptoChainFixture(t)
	require.NoError(t, s.Scan(context.Background(), "bsc"))
	row, err := s.Sweep(context.Background(), "bsc", address.ID, "native", false, config.Revision)
	require.NoError(t, err)
	_, err = verifyCryptoChainSigned(row)
	require.NoError(t, err)
	for _, mutate := range []func(*model.CryptoChainSweep){func(r *model.CryptoChainSweep) { r.Nonce++ }, func(r *model.CryptoChainSweep) { r.Raw = "1" }, func(r *model.CryptoChainSweep) { r.ChainID = 1 }, func(r *model.CryptoChainSweep) {
		r.Source = geth.HexToAddress("0x4444444444444444444444444444444444444444").Hex()
	}, func(r *model.CryptoChainSweep) { r.Destination = "0x4444444444444444444444444444444444444444" }, func(r *model.CryptoChainSweep) { r.GasLimit++ }, func(r *model.CryptoChainSweep) { r.GasPrice = "2" }, func(r *model.CryptoChainSweep) { r.TxHash = fmt.Sprintf("0x%064x", 99) }} {
		changed := row
		mutate(&changed)
		_, err := verifyCryptoChainSigned(changed)
		assert.Error(t, err)
	}
}

func TestCryptoChainFinalizedRevertReleasesReservationAndRecordsGas(t *testing.T) {
	s, f, config, _, address := newCryptoChainFixture(t)
	require.NoError(t, s.Scan(context.Background(), "bsc"))
	row, err := s.Sweep(context.Background(), "bsc", address.ID, scanner.NativeToken, false, config.Revision)
	require.NoError(t, err)
	f.mu.Lock()
	f.mined = true
	f.reverted = true
	f.head = 210
	f.finalized = 210
	f.mu.Unlock()
	row, err = s.ResumeSweep(context.Background(), row.ID, row.Version)
	require.NoError(t, err)
	assert.Equal(t, "failed", row.State)
	assert.Equal(t, "21000000000000", row.GasSpent)
	stored, err := model.ReadCryptoChainSweep(row.ID)
	require.NoError(t, err)
	assert.Nil(t, stored.Reservation)
	config.Enabled = false
	require.NoError(t, s.Configure(config, 1))
}

func TestCryptoChainProvisionalOutsideWindowStillFinalizes(t *testing.T) {
	s, f, config, user, _ := newCryptoChainFixture(t)
	config.Chains[0].InstantCredit = true
	config.Chains[0].InstantCreditUSDMax = "10"
	config.Chains[0].ReorgWindow = 1
	require.NoError(t, s.Configure(config, user.Id))
	f.head = 100
	f.finalized = 99
	require.NoError(t, s.Scan(context.Background(), "bsc"))
	rows, err := model.ListCryptoChainDeposits(user.Id, 100)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.True(t, rows[0].Provisional)
	f.mu.Lock()
	f.head = 120
	f.finalized = 99
	f.mu.Unlock()
	require.NoError(t, s.Scan(context.Background(), "bsc"))
	row, err := model.ReadCryptoChainDeposit(rows[0].ID)
	require.NoError(t, err)
	assert.True(t, row.Provisional)
	f.mu.Lock()
	f.finalized = 120
	f.mu.Unlock()
	require.NoError(t, s.Scan(context.Background(), "bsc"))
	row, err = model.ReadCryptoChainDeposit(rows[0].ID)
	require.NoError(t, err)
	assert.False(t, row.Provisional)
}

func TestCryptoChainProvisionalReorgCreatesDebtWithoutRPCFalsePositive(t *testing.T) {
	s, f, config, user, _ := newCryptoChainFixture(t)
	config.Chains[0].InstantCredit = true
	config.Chains[0].InstantCreditUSDMax = "10"
	require.NoError(t, s.Configure(config, user.Id))
	f.head = 100
	f.finalized = 99
	require.NoError(t, s.Scan(context.Background(), "bsc"))
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 0).Error)
	f.mu.Lock()
	f.reorg = true
	f.staleDepositReceipt = true
	f.head = 102
	f.finalized = 102
	f.mu.Unlock()
	require.NoError(t, s.Scan(context.Background(), "bsc"))
	rows, err := model.ListCryptoChainDeposits(user.Id, 100)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "manual_review", rows[0].State)
	assert.Equal(t, int(common.QuotaPerUnit), rows[0].DebtQuota)
	require.NoError(t, model.DB.First(&user, user.Id).Error)
	assert.Zero(t, user.Quota)
	assert.Equal(t, common.UserStatusDisabled, user.Status)
}

func TestCryptoChainReplayTraversesWholeWindowAndRewindsCanonicalCursor(t *testing.T) {
	s, f, config, user, _ := newCryptoChainFixture(t)
	config.Chains[0].MaxRange = 2
	require.NoError(t, s.Configure(config, user.Id))
	f.depositEnabled = false
	f.head = 120
	f.finalized = 120
	for range 11 {
		require.NoError(t, s.Scan(context.Background(), "bsc"))
	}
	cursor, err := model.ReadCryptoChainCursor("bsc")
	require.NoError(t, err)
	assert.EqualValues(t, 120, cursor.BlockNumber)
	// A provider indexes an already-confirmed payment late, earlier than the
	// final MaxRange blocks. Durable replay must eventually discover it.
	f.mu.Lock()
	f.depositEnabled = true
	f.depositBlock = 111
	f.mu.Unlock()
	for range 6 {
		require.NoError(t, s.Scan(context.Background(), "bsc"))
	}
	rows, err := model.ListCryptoChainDeposits(user.Id, 100)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.EqualValues(t, 111, rows[0].BlockNumber)
	// Preserve the prior credited transfer's original proof for recheck, then
	// prove a changed saved cursor. The cursor must rewind by the full window.
	f.mu.Lock()
	f.reorg = true
	f.staleDepositReceipt = true
	f.mu.Unlock()
	require.NoError(t, s.Scan(context.Background(), "bsc"))
	cursor, err = model.ReadCryptoChainCursor("bsc")
	require.NoError(t, err)
	assert.EqualValues(t, 111, cursor.BlockNumber)
}

func TestCryptoChainWrongChainAndAbsentConfigHaveNoMoneyEffect(t *testing.T) {
	s, f, _, user, _ := newCryptoChainFixture(t)
	f.chainID = 1
	assert.Error(t, s.Scan(context.Background(), "bsc"))
	rows, err := model.ListCryptoChainDeposits(user.Id, 100)
	require.NoError(t, err)
	assert.Empty(t, rows)
	require.NoError(t, model.DB.Where("id = ?", 1).Delete(&model.CryptoChainConfig{}).Error)
	t.Setenv("CRYPTO_CHAIN_CONFIG_KEY", "")
	s.pool = func(cryptopay.Chain) *rpc.Pool { panic("unconfigured service attempted RPC") }
	configuration, err := ReadCryptoChainConfiguration()
	require.NoError(t, err)
	assert.False(t, configuration.Enabled)
	assert.ErrorIs(t, s.Scan(context.Background(), "bsc"), cryptopay.ErrDisabled)
}
