package service

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math/big"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cryptopay"
	"github.com/QuantumNous/new-api/pkg/cryptopay/rpc"
	"github.com/QuantumNous/new-api/pkg/cryptopay/scanner"
	"github.com/QuantumNous/new-api/pkg/cryptopay/wallet"

	"github.com/shopspring/decimal"
)

type CryptoChainService struct {
	Vault wallet.Vault
	mu    sync.Mutex
	pool  func(cryptopay.Chain) *rpc.Pool
}

var ChainPayments = &CryptoChainService{pool: func(chain cryptopay.Chain) *rpc.Pool { return rpc.NewPool(strings.Join(chain.RPC, ",")) }}

func cryptoChainCipher() (cipher.AEAD, error) {
	key, err := hex.DecodeString(os.Getenv("CRYPTO_CHAIN_CONFIG_KEY"))
	if err != nil || len(key) != 32 {
		clear(key)
		return nil, errors.New("crypto chain configuration key is not provisioned")
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
func ReadCryptoChainConfiguration() (cryptopay.Config, error) {
	row, err := model.ReadCryptoChainConfig()
	if err != nil {
		return cryptopay.Config{}, err
	}
	return decodeCryptoChainConfiguration(row)
}

func decodeCryptoChainConfiguration(row model.CryptoChainConfig) (cryptopay.Config, error) {
	if row.Payload == "" {
		return cryptopay.Config{Revision: row.Revision}, nil
	}
	aead, err := cryptoChainCipher()
	if err != nil {
		return cryptopay.Config{}, err
	}
	raw, err := hex.DecodeString(row.Payload)
	if err != nil {
		return cryptopay.Config{}, errors.New("invalid encrypted crypto configuration")
	}
	plain, err := aead.Open(nil, nil, raw, []byte("chain-config/v1"))
	if err != nil {
		return cryptopay.Config{}, errors.New("crypto configuration authentication failed")
	}
	defer clear(plain)
	var config cryptopay.Config
	if err := common.Unmarshal(plain, &config); err != nil {
		return config, errors.New("invalid crypto configuration")
	}
	config.Revision = row.Revision
	return config, config.Validate()
}
func (s *CryptoChainService) Configure(config cryptopay.Config, actor int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, err := ReadCryptoChainConfiguration()
	if err != nil {
		return err
	}
	for i := range config.Chains {
		for _, prior := range old.Chains {
			if prior.Name == config.Chains[i].Name && (len(config.Chains[i].RPC) == 0 || len(config.Chains[i].RPC) == 1 && config.Chains[i].RPC[0] == "configured") {
				config.Chains[i].RPC = prior.RPC
			}
		}
	}
	if err := config.Validate(); err != nil {
		return cryptopay.Rule("CRYPTO_CHAIN_CONFIG_INVALID", err.Error())
	}
	aead, err := cryptoChainCipher()
	if err != nil {
		return err
	}
	plain, err := common.Marshal(config)
	if err != nil {
		return err
	}
	defer clear(plain)
	payload := hex.EncodeToString(aead.Seal(nil, nil, plain, []byte("chain-config/v1")))
	if err := model.SaveCryptoChainConfigWithShared(config.Revision, payload, actor, cryptoChainRPCOnlyChange(old, config), config); err != nil {
		return err
	}
	s.Vault.Lock()
	return nil
}
func cryptoChainRPCOnlyChange(old, next cryptopay.Config) bool {
	clone := func(c cryptopay.Config) []byte {
		c.Revision = 0
		c.Chains = append([]cryptopay.Chain(nil), c.Chains...)
		for i := range c.Chains {
			c.Chains[i].RPC = nil
		}
		raw, _ := common.Marshal(c)
		return raw
	}
	return bytes.Equal(clone(old), clone(next))
}
func (s *CryptoChainService) ImportVault(seeds wallet.Seeds, revision int64, actor int, rotation bool) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	config, err := ReadCryptoChainConfiguration()
	if err != nil {
		return nil, err
	}
	sealed, shares, err := wallet.Seal(seeds)
	if err != nil {
		return nil, cryptopay.Rule("CRYPTO_CHAIN_WALLET_INPUT", "Two distinct valid BIP39 mnemonics are required")
	}
	var candidate wallet.Vault
	defer candidate.Lock()
	if err := candidate.Unlock(sealed, shares[0], revision+1, time.Minute); err != nil {
		return nil, err
	}
	if config.SharedAddress != nil {
		for _, entry := range config.SharedAddress.Chains {
			if strings.EqualFold(entry.ReceiveAddress, sealed.HotAddress) {
				return nil, cryptopay.Rule("CRYPTO_SHARED_ADDRESS_COLLISION", "Shared receiving address overlaps the gas wallet")
			}
		}
	}
	historical, err := model.ListCryptoSharedReceivingAddresses()
	if err != nil {
		return nil, err
	}
	for _, address := range historical {
		if strings.EqualFold(address, sealed.HotAddress) {
			return nil, cryptopay.Rule("CRYPTO_SHARED_ADDRESS_COLLISION", "Shared receiving address overlaps the gas wallet")
		}
	}
	err = model.SaveCryptoChainVault(revision, sealed, actor, rotation, func(addresses []model.CryptoChainAddress) error {
		for _, address := range addresses {
			derived, err := candidate.Address(address.DerivationIndex, false, revision+1)
			if err != nil || !strings.EqualFold(derived, address.Address) {
				return errors.New("replacement deposit seed does not preserve existing addresses")
			}
		}
		return nil
	}, config.Revision)
	if err != nil {
		return nil, err
	}
	s.Vault.Lock()
	return shares, nil
}
func (s *CryptoChainService) Unlock(share string, revision int64, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, err := model.ReadCryptoChainVault()
	if err != nil {
		return err
	}
	if row.Revision != revision {
		return cryptopay.ErrConflict
	}
	if err := s.Vault.Unlock(row.Sealed(), share, revision, ttl); err != nil {
		return err
	}
	addresses, err := model.ListCryptoChainAddresses()
	if err != nil {
		s.Vault.Lock()
		return err
	}
	for _, address := range addresses {
		derived, err := s.Vault.Address(address.DerivationIndex, false, revision)
		if err != nil || !strings.EqualFold(derived, address.Address) {
			s.Vault.Lock()
			return errors.New("vault does not match deposit identities")
		}
	}
	return nil
}
func (s *CryptoChainService) Lock(revision int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, err := model.ReadCryptoChainVault()
	if err != nil {
		return err
	}
	if row.Revision != revision {
		return cryptopay.ErrConflict
	}
	s.Vault.Lock()
	return nil
}
func (s *CryptoChainService) Address(userID int) (model.CryptoChainAddress, error) {
	config, err := ReadCryptoChainConfiguration()
	if err != nil {
		return model.CryptoChainAddress{}, err
	}
	if !config.Enabled {
		return model.CryptoChainAddress{}, cryptopay.ErrDisabled
	}
	vault, err := model.ReadCryptoChainVault()
	if err != nil {
		return model.CryptoChainAddress{}, err
	}
	historical, err := model.ListCryptoSharedReceivingAddresses()
	if err != nil {
		return model.CryptoChainAddress{}, err
	}
	return model.AllocateCryptoChainAddress(userID, func(index uint32) (string, error) {
		address, err := s.Vault.Address(index, false, vault.Revision)
		if err != nil {
			return "", err
		}
		if config.SharedAddress != nil {
			for _, entry := range config.SharedAddress.Chains {
				if strings.EqualFold(entry.ReceiveAddress, address) {
					return "", cryptopay.Rule("CRYPTO_SHARED_ADDRESS_COLLISION", "Shared receiving address overlaps a deposit wallet")
				}
			}
		}
		for _, receiver := range historical {
			if strings.EqualFold(receiver, address) {
				return "", cryptopay.Rule("CRYPTO_SHARED_ADDRESS_COLLISION", "Shared receiving address overlaps a deposit wallet")
			}
		}
		return address, nil
	}, config.Revision, vault.Revision)
}

// StartCryptoChain has no network side effects while configuration is absent.
// Slaves and review instances do not run a scanner. Each pass is bounded and
// fenced so restart, cancellation and another node cannot advance stale work.
var cryptoChainWorker workerLifecycle

func StartCryptoChain(ctx context.Context) {
	if !common.IsMasterNode {
		return
	}
	cryptoChainWorker.start(ctx, func(ctx context.Context) {
		defer ChainPayments.Vault.Lock()
		common.RunMaintenanceWorker(ctx, 15*time.Second, false, func(operation context.Context) {
			config, err := ReadCryptoChainConfiguration()
			if err != nil {
				return
			}
			for _, chain := range config.Chains {
				pass, cancel := context.WithTimeout(operation, 90*time.Second)
				_ = ChainPayments.Scan(pass, chain.Name)
				cancel()
			}
			if config.Enabled {
				pass, cancel := context.WithTimeout(operation, 90*time.Second)
				ChainPayments.recoverAndSweep(pass, config)
				cancel()
			}
		})
	})
}

func StopCryptoChain(ctx context.Context) error { return cryptoChainWorker.stop(ctx) }

func cryptoChainOwner() string {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return ""
	}
	return hex.EncodeToString(value)
}
func cryptoChainFor(config cryptopay.Config, name string) (cryptopay.Chain, error) {
	if !config.Enabled {
		return cryptopay.Chain{}, cryptopay.ErrDisabled
	}
	return configuredCryptoChain(config, name)
}

func configuredCryptoChain(config cryptopay.Config, name string) (cryptopay.Chain, error) {
	for _, chain := range config.Chains {
		if chain.Name == name {
			return chain, nil
		}
	}
	return cryptopay.Chain{}, errors.New("crypto chain is not configured")
}
func (s *CryptoChainService) Scan(ctx context.Context, name string, expected ...int64) error {
	config, err := ReadCryptoChainConfiguration()
	if err != nil {
		return err
	}
	if len(expected) > 0 && expected[0] != config.Revision {
		return cryptopay.ErrConflict
	}
	if !config.Enabled && len(config.Chains) == 0 {
		return cryptopay.ErrDisabled
	}
	chain, err := configuredCryptoChain(config, name)
	if err != nil {
		return err
	}
	hdChain := chain
	sharedTargets, err := cryptoSharedTargets(config, chain)
	if err != nil {
		return err
	}
	if !config.Enabled && len(sharedTargets) == 0 {
		return cryptopay.ErrDisabled
	}
	shared := make(map[string]map[string]cryptopay.Asset)
	for _, target := range sharedTargets {
		address, token := strings.ToLower(target.Address), strings.ToLower(target.Asset.Token)
		if shared[address] == nil {
			shared[address] = make(map[string]cryptopay.Asset)
		}
		if previous, ok := shared[address][token]; ok && previous.Decimals != target.Asset.Decimals {
			return errors.New("shared deposit asset precision changed while orders are draining")
		}
		shared[address][token] = target.Asset
	}
	// Include frozen contracts after a setting change so old orders still drain.
	assets := map[string]cryptopay.Asset{}
	if config.Enabled {
		for _, asset := range chain.Assets {
			assets[strings.ToLower(asset.Token)] = asset
		}
	}
	for _, target := range sharedTargets {
		key := strings.ToLower(target.Asset.Token)
		if asset, ok := assets[key]; ok {
			if asset.Decimals != target.Asset.Decimals {
				return errors.New("shared deposit asset precision differs")
			}
		} else {
			assets[key] = target.Asset
		}
	}
	chain.Assets = nil
	for _, asset := range assets {
		chain.Assets = append(chain.Assets, asset)
	}
	owner := cryptoChainOwner()
	if owner == "" {
		return errors.New("crypto lease identity failed")
	}
	lease, err := model.AcquireCryptoChainLease("scan:"+name, owner, 2*time.Minute, config.Revision)
	if err != nil {
		return err
	}
	defer model.ReleaseCryptoChainLease(lease)
	pool, err := scanner.VerifiedPool(ctx, s.pool(chain), name)
	if err != nil {
		return errors.New("crypto RPC chain verification failed")
	}
	pool = pool.WithChainID(chain.ChainID)
	if err := verifyCryptoChainAssets(ctx, pool, chain); err != nil {
		return err
	}
	head, err := pool.BlockNumber(ctx)
	if err != nil {
		return errors.New("crypto RPC head is unavailable")
	}
	target := head
	addresses, err := model.ListCryptoChainAddresses()
	if err != nil {
		return err
	}
	recipients := make([]string, 0, len(addresses))
	owned := map[string]model.CryptoChainAddress{}
	for _, address := range addresses {
		if config.Enabled {
			recipients = append(recipients, address.Address)
		}
		owned[strings.ToLower(address.Address)] = address
	}
	for address := range shared {
		recipients = append(recipients, address)
	}
	vault, err := model.ReadCryptoChainVault()
	if err != nil {
		return err
	}
	hot := vault.HotAddress
	historicalReceivers, err := model.ListCryptoSharedReceivingAddresses()
	if err != nil {
		return err
	}
	historicalOwned := make(map[string]bool, len(historicalReceivers))
	for _, address := range historicalReceivers {
		historicalOwned[strings.ToLower(address)] = true
	}
	minimum := uint64(0)
	if head > chain.ReorgWindow {
		minimum = head - chain.ReorgWindow
	}
	if err := s.recheckSharedTransfers(ctx, pool, chain, lease, minimum); err != nil {
		return err
	}
	for after := 0; config.Enabled; {
		rechecks, err := model.ListCryptoChainRecheck(name, minimum, after)
		if err != nil {
			return err
		}
		for _, row := range rechecks {
			raw, ok := new(big.Int).SetString(row.Raw, 10)
			if !ok {
				return errors.New("stored deposit amount is invalid")
			}
			transfer := scanner.Transfer{Chain: name, TxHash: row.TxHash, LogIndex: row.LogIndex, From: row.From, To: row.To, Token: row.Token, Native: row.Token == scanner.NativeToken, Amount: raw, BlockNumber: row.BlockNumber, BlockHash: row.BlockHash}
			verifyErr := scanner.VerifyObservedTransfer(ctx, pool, transfer)
			if errors.Is(verifyErr, scanner.ErrReceiptNotFound) {
				canonical, err := cryptoChainBlockHash(ctx, pool, row.BlockNumber)
				if err != nil {
					return err
				}
				if !strings.EqualFold(canonical, row.BlockHash) {
					verifyErr = scanner.ErrNonCanonicalBlock
				}
			}
			if errors.Is(verifyErr, scanner.ErrNonCanonicalBlock) || errors.Is(verifyErr, scanner.ErrTransactionReverted) || errors.Is(verifyErr, scanner.ErrTransferMismatch) {
				if _, err := model.RevokeCryptoChainDeposit(lease, row.ID, "canonical transfer changed"); err != nil {
					return err
				}
				continue
			}
			if verifyErr != nil {
				return errors.New("crypto recheck evidence is unavailable")
			}
			if row.State == "pending" || row.State == "held" || row.State == "credited" && row.Provisional {
				if err := s.creditTransfer(ctx, pool, hdChain, lease, row); err != nil {
					return err
				}
			}
		}
		if len(rechecks) < 500 {
			break
		}
		after = rechecks[len(rechecks)-1].ID
	}
	cursor, err := model.ReadCryptoChainCursor(name)
	if err != nil {
		return err
	}
	from := chain.StartBlock
	rewound, replay := false, false
	if cursor.Version > 0 {
		if cursor.BlockNumber == ^uint64(0) {
			return errors.New("invalid crypto cursor")
		}
		from = cursor.BlockNumber + 1
		canonical, err := cryptoChainBlockHash(ctx, pool, cursor.BlockNumber)
		if err != nil {
			return err
		}
		if !strings.EqualFold(canonical, cursor.BlockHash) {
			from = max(minimum, chain.StartBlock)
			rewound = true
			cursor.ReplayBlock = from
			cursor.ReplayTurn = false
		}
	}
	// Alternate caught-up forward work with a durable replay cursor. Each pass
	// is bounded, but the whole configured reorg window is eventually revisited.
	if !rewound && cursor.Version > 0 && (from > target || cursor.ReplayTurn && target-from < chain.MaxRange) {
		replay = true
		from = max(cursor.ReplayBlock, minimum, chain.StartBlock)
		if from > target {
			from = max(minimum, chain.StartBlock)
		}
	}
	if from > target || len(recipients) == 0 {
		return nil
	}
	to := target
	if target-from >= chain.MaxRange {
		to = from + chain.MaxRange - 1
	}
	var tokens []string
	native := false
	for _, asset := range chain.Assets {
		if asset.Token == scanner.NativeToken {
			native = true
		} else {
			tokens = append(tokens, asset.Token)
		}
	}
	scan := scanner.NewEVMScanner(pool)
	var transfers []scanner.Transfer
	if len(tokens) > 0 {
		transfers, err = scan.ScanRange(ctx, name, from, to, tokens, recipients)
		if err != nil {
			return errors.New("crypto token scan failed")
		}
	}
	if native {
		values, err := scan.ScanNativeRange(ctx, name, from, to, recipients)
		if err != nil {
			return errors.New("crypto native scan failed")
		}
		transfers = append(transfers, values...)
	}
	for _, transfer := range transfers {
		if accepted, isShared := shared[strings.ToLower(transfer.To)]; isShared {
			asset, allowed := accepted[strings.ToLower(transfer.Token)]
			if !allowed {
				continue
			}
			if cryptoSharedOwnedSender(transfer.From, config, addresses, hot) || historicalOwned[strings.ToLower(transfer.From)] {
				continue
			}
			if _, err := s.processSharedTransfer(ctx, pool, chain, lease, transfer, asset.Decimals, nil, ""); err != nil {
				return err
			}
			continue
		}
		if !config.Enabled {
			continue
		}
		address, ours := owned[strings.ToLower(transfer.To)]
		if !ours {
			continue
		}
		if _, own := owned[strings.ToLower(transfer.From)]; own || strings.EqualFold(transfer.From, hot) || strings.EqualFold(transfer.From, chain.SweepTo) {
			continue
		}
		asset, allowed := hdChain.Asset(transfer.Token)
		if !allowed {
			continue
		}
		if err := scanner.VerifyObservedTransfer(ctx, pool, transfer); err != nil {
			return errors.New("crypto transfer proof failed")
		}
		userID := 0
		if address.Active {
			userID = address.UserID
		}
		row, err := model.RecordCryptoChainDeposit(lease, model.CryptoChainDeposit{Chain: name, TxHash: strings.ToLower(transfer.TxHash), LogIndex: transfer.LogIndex, From: strings.ToLower(transfer.From), To: strings.ToLower(transfer.To), Token: strings.ToLower(transfer.Token), Raw: transfer.Amount.String(), Decimals: asset.Decimals, BlockNumber: transfer.BlockNumber, BlockHash: strings.ToLower(transfer.BlockHash), UserID: userID})
		if err != nil {
			return err
		}
		if userID > 0 {
			if err := s.creditTransfer(ctx, pool, hdChain, lease, row); err != nil {
				return err
			}
		}
	}
	hash, err := cryptoChainBlockHash(ctx, pool, to)
	if err != nil {
		return err
	}
	if replay {
		next := to + 1
		if to == target {
			next = max(minimum, chain.StartBlock)
		}
		return model.SaveCryptoChainReplay(lease, cursor, next)
	}
	cursor.ReplayTurn = to == target
	return model.SaveCryptoChainCursor(lease, cursor, to, hash)
}
func cryptoChainBlockHash(ctx context.Context, pool *rpc.Pool, height uint64) (string, error) {
	var block struct {
		Number string `json:"number"`
		Hash   string `json:"hash"`
	}
	response, err := pool.Call(ctx, "eth_getBlockByNumber", []any{"0x" + new(big.Int).SetUint64(height).Text(16), false})
	if err != nil || common.Unmarshal(response, &block) != nil || len(block.Hash) != 66 || !strings.HasPrefix(block.Hash, "0x") {
		return "", errors.New("crypto cursor block proof unavailable")
	}
	number, ok := new(big.Int).SetString(strings.TrimPrefix(block.Number, "0x"), 16)
	decoded, err := hex.DecodeString(block.Hash[2:])
	if !ok || !strings.HasPrefix(block.Number, "0x") || !number.IsUint64() || number.Uint64() != height || err != nil || new(big.Int).SetBytes(decoded).Sign() == 0 {
		return "", errors.New("crypto cursor block identity differs")
	}
	return block.Hash, nil
}
func (s *CryptoChainService) creditTransfer(ctx context.Context, pool *rpc.Pool, chain cryptopay.Chain, lease model.CryptoChainLease, row model.CryptoChainDeposit) error {
	final, err := scanner.TransactionIsFinalForChain(ctx, pool, chain.Name, row.BlockNumber, chain.Confirmations)
	if err != nil {
		return errors.New("crypto finality proof is unavailable")
	}
	if final && row.State == "credited" && row.Provisional {
		return model.FinalizeCryptoChainDeposit(lease, row.ID)
	}
	if !final && !chain.InstantCredit {
		return nil
	}
	asset, ok := chain.Asset(row.Token)
	if !ok {
		return nil
	}
	usd, err := cryptopay.CreditUSD(row.Raw, asset)
	if err != nil {
		return nil
	}
	if !final {
		cap, err := decimal.NewFromString(chain.InstantCreditUSDMax)
		if err != nil || usd.GreaterThan(cap) {
			return nil
		}
	}
	quota, err := common.WalletQuotaFromDecimalStrict(usd.Mul(decimal.NewFromInt(int64(common.QuotaPerUnit))))
	if err != nil {
		return err
	}
	_, err = model.CreditCryptoChainDeposit(lease, row.ID, quota, usd.String(), !final)
	return err
}
