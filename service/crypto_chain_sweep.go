package service

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cryptopay"
	"github.com/QuantumNous/new-api/pkg/cryptopay/rpc"
	"github.com/QuantumNous/new-api/pkg/cryptopay/scanner"
	geth "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
)

func cryptoChainUint(raw string) (*big.Int, error) {
	n, ok := new(big.Int).SetString(raw, 10)
	if !ok || n.Sign() < 0 || n.BitLen() > 256 {
		return nil, errors.New("invalid stored chain amount")
	}
	return n, nil
}

func (s *CryptoChainService) CancelPreparedSweep(ctx context.Context, id int, version int64) error {
	row, err := model.ReadCryptoChainSweep(id)
	if err != nil {
		return err
	}
	lease, err := model.AcquireCryptoChainLease("sweep", cryptoChainOwner(), time.Minute, row.ConfigRevision, row.VaultRevision)
	if err != nil {
		return err
	}
	defer model.ReleaseCryptoChainLease(lease)
	return model.CancelPreparedCryptoChainSweep(lease, id, version)
}

// Unfinished parents own recovery of their gas child. Work is bounded by the
// calling lifecycle; an expired vault keeps durable prepared plans for unlock.
func (s *CryptoChainService) recoverAndSweep(ctx context.Context, config cryptopay.Config) {
	for after := 0; ctx.Err() == nil; {
		rows, err := model.ListUnfinishedCryptoChainSweeps(after)
		if err != nil {
			return
		}
		for _, row := range rows {
			if ctx.Err() != nil {
				return
			}
			if row.Kind == "deposit" {
				_, _ = s.ResumeSweep(ctx, row.ID)
			}
		}
		if len(rows) < 100 {
			break
		}
		after = rows[len(rows)-1].ID
	}
	vault, err := model.ReadCryptoChainVault()
	if err != nil || !s.Vault.Ready(vault.Revision) {
		return
	}
	addresses, err := model.ListCryptoChainAddresses()
	if err != nil {
		return
	}
	for _, chain := range config.Chains {
		if !chain.AutoSweep {
			continue
		}
		// One quote, including one failed quote, belongs to this chain/pass.
		// Sweep still verifies each live source and persists its exact gas plan;
		// a fresh pool per address must not sample the providers again.
		var price *big.Int
		var quoteErr error
		quoted := false
		quote := func(pool *rpc.Pool) (*big.Int, error) {
			if !quoted {
				price, quoteErr = pool.GasPrice(ctx)
				quoted = true
			}
			if quoteErr != nil {
				return nil, quoteErr
			}
			return new(big.Int).Set(price), nil
		}
		for _, address := range addresses {
			if ctx.Err() != nil {
				return
			}
			for _, asset := range chain.Assets {
				// No RPC work for an address/asset without finalized ledger funds.
				if _, err := cryptoChainAvailable(chain.Name, address.Address, strings.ToLower(asset.Token)); err != nil {
					continue
				}
				_, _ = s.sweep(ctx, chain.Name, address.ID, asset.Token, false, config.Revision, quote)
				if ctx.Err() != nil {
					return
				}
			}
		}
	}
}

// The configured price scale must agree with the contract actually scanned.
func verifyCryptoChainAssets(ctx context.Context, pool *rpc.Pool, chain cryptopay.Chain) error {
	for _, asset := range chain.Assets {
		if asset.Token == scanner.NativeToken {
			if asset.Decimals != 18 {
				return errors.New("native asset scale differs")
			}
			continue
		}
		raw, err := pool.Call(ctx, "eth_call", []any{map[string]string{"to": asset.Token, "data": "0x313ce567"}, "latest"})
		var result string
		if err != nil || common.Unmarshal(raw, &result) != nil || len(result) != 66 {
			return errors.New("asset decimals proof unavailable")
		}
		encoded, err := hexutil.Decode(result)
		n := new(big.Int).SetBytes(encoded)
		if err != nil || !n.IsUint64() || n.Uint64() != uint64(asset.Decimals) {
			return errors.New("configured asset decimals differ from chain")
		}
	}
	return nil
}

func cryptoChainAvailable(chain, address, token string) (*big.Int, error) {
	review, err := model.CryptoChainFundsUnderReview(chain, address)
	if err != nil {
		return nil, err
	}
	if review {
		return nil, errors.New("deposit funds require reconciliation")
	}
	credited, err := model.CryptoChainCreditedRaw(chain, address, token)
	if err != nil {
		return nil, err
	}
	amount := new(big.Int)
	for _, raw := range credited {
		n, err := cryptoChainUint(raw)
		if err != nil {
			return nil, err
		}
		amount.Add(amount, n)
	}
	swept, err := model.CryptoChainSweptRaw(chain, address, token)
	if err != nil {
		return nil, err
	}
	if token == scanner.NativeToken {
		spent, err := model.CryptoChainGasSpent(chain, address)
		if err != nil {
			return nil, err
		}
		swept = append(swept, spent...)
	}
	for _, raw := range swept {
		n, err := cryptoChainUint(raw)
		if err != nil {
			return nil, err
		}
		amount.Sub(amount, n)
	}
	if amount.Sign() <= 0 {
		return nil, errors.New("no credited funds available to sweep")
	}
	return amount, nil
}

func cryptoChainTransaction(row model.CryptoChainSweep) (*types.Transaction, error) {
	amount, err := cryptoChainUint(row.Raw)
	if err != nil || amount.Sign() <= 0 {
		return nil, errors.New("invalid sweep plan amount")
	}
	gasPrice, err := cryptoChainUint(row.GasPrice)
	if err != nil || gasPrice.Sign() <= 0 || row.GasLimit < 21000 {
		return nil, errors.New("invalid sweep plan gas")
	}
	if !geth.IsHexAddress(row.Source) || !geth.IsHexAddress(row.Destination) || row.ChainID == 0 {
		return nil, errors.New("invalid sweep plan identity")
	}
	to := geth.HexToAddress(row.Destination)
	value := new(big.Int)
	var data []byte
	if row.Token == scanner.NativeToken {
		value.Set(amount)
	} else {
		if !geth.IsHexAddress(row.Token) {
			return nil, errors.New("invalid sweep asset")
		}
		data = append([]byte{0xa9, 0x05, 0x9c, 0xbb}, geth.LeftPadBytes(to.Bytes(), 32)...)
		data = append(data, geth.LeftPadBytes(amount.Bytes(), 32)...)
		to = geth.HexToAddress(row.Token)
	}
	return types.NewTx(&types.LegacyTx{Nonce: row.Nonce, To: &to, Value: value, Gas: row.GasLimit, GasPrice: gasPrice, Data: data}), nil
}

// Stored signed bytes are untrusted persisted input. Reconstruct every signed
// field before a send, including after a restart, and recover the sender.
func verifyCryptoChainSigned(row model.CryptoChainSweep) (*types.Transaction, error) {
	plan, err := cryptoChainTransaction(row)
	if err != nil {
		return nil, err
	}
	raw, err := hex.DecodeString(row.SignedRaw)
	if err != nil {
		return nil, errors.New("invalid signed sweep bytes")
	}
	var signed types.Transaction
	if signed.UnmarshalBinary(raw) != nil || signed.Type() != types.LegacyTxType || !signed.Protected() || signed.ChainId().Cmp(new(big.Int).SetUint64(row.ChainID)) != 0 || !strings.EqualFold(signed.Hash().Hex(), row.TxHash) {
		return nil, errors.New("signed sweep identity differs")
	}
	sender, err := types.Sender(types.LatestSignerForChainID(signed.ChainId()), &signed)
	if err != nil || sender != geth.HexToAddress(row.Source) || signed.Nonce() != plan.Nonce() || signed.To() == nil || *signed.To() != *plan.To() || signed.Value().Cmp(plan.Value()) != 0 || signed.Gas() != plan.Gas() || signed.GasPrice().Cmp(plan.GasPrice()) != 0 || !bytes.Equal(signed.Data(), plan.Data()) {
		return nil, errors.New("signed sweep fields differ from reserved plan")
	}
	return &signed, nil
}

// Sweep reserves one source nonce, then signs and persists before broadcast.
// A dry run reads live evidence but allocates neither a job nor signed bytes.
func (s *CryptoChainService) Sweep(ctx context.Context, chainName string, addressID int, token string, dry bool, expected int64) (model.CryptoChainSweep, error) {
	return s.sweep(ctx, chainName, addressID, token, dry, expected, func(pool *rpc.Pool) (*big.Int, error) {
		return pool.GasPrice(ctx)
	})
}

func (s *CryptoChainService) sweep(ctx context.Context, chainName string, addressID int, token string, dry bool, expected int64, quote func(*rpc.Pool) (*big.Int, error)) (model.CryptoChainSweep, error) {
	var row model.CryptoChainSweep
	config, err := ReadCryptoChainConfiguration()
	if err != nil {
		return row, err
	}
	if config.Revision != expected {
		return row, cryptopay.ErrConflict
	}
	chain, err := cryptoChainFor(config, chainName)
	if err != nil {
		return row, err
	}
	asset, ok := chain.Asset(token)
	if !ok {
		return row, errors.New("choose a configured asset")
	}
	lease, err := model.AcquireCryptoChainLease("sweep", cryptoChainOwner(), 2*time.Minute, config.Revision)
	if err != nil {
		return row, err
	}
	defer model.ReleaseCryptoChainLease(lease)
	addresses, err := model.ListCryptoChainAddresses()
	if err != nil {
		return row, err
	}
	var source model.CryptoChainAddress
	for _, candidate := range addresses {
		if candidate.ID == addressID {
			source = candidate
			break
		}
	}
	if source.ID == 0 {
		return row, errors.New("deposit address is not assigned")
	}
	amount, err := cryptoChainAvailable(chain.Name, source.Address, strings.ToLower(asset.Token))
	if err != nil {
		return row, err
	}
	pool, err := scanner.VerifiedPool(ctx, s.pool(chain), chain.Name)
	if err != nil {
		return row, errors.New("crypto RPC chain verification failed")
	}
	pool = pool.WithChainID(chain.ChainID)
	if err := verifyCryptoChainAssets(ctx, pool, chain); err != nil {
		return row, err
	}
	price, err := quote(pool)
	if err != nil {
		return row, errors.New("gas price unavailable")
	}
	ceiling, _ := cryptoChainUint(chain.MaxGasPriceWei)
	if price.Cmp(ceiling) > 0 {
		return row, errors.New("gas price exceeds configured ceiling")
	}
	vault, err := model.ReadCryptoChainVault()
	if err != nil {
		return row, err
	}
	if !geth.IsHexAddress(vault.HotAddress) || vault.HotAddress == source.Address || strings.EqualFold(chain.SweepTo, source.Address) {
		return row, errors.New("wallet identities conflict")
	}
	nonce, err := pool.Nonce(ctx, source.Address)
	if err != nil {
		return row, errors.New("sweep nonce unavailable")
	}
	row = model.CryptoChainSweep{Kind: "deposit", Chain: chain.Name, ChainID: chain.ChainID, Source: source.Address, Destination: strings.ToLower(chain.SweepTo), Token: strings.ToLower(asset.Token), Raw: amount.String(), DerivationIndex: source.DerivationIndex, Nonce: nonce, GasPrice: price.String(), ConfigRevision: config.Revision, VaultRevision: vault.Revision, State: "dry_run"}
	// Native EOA transfer is fixed at 21000. For contracts, estimating a full
	// balance can fail before the fee has been deducted, so estimate a zero value.
	row.GasLimit = 21000
	plan, err := cryptoChainTransaction(row)
	if err != nil {
		return row, err
	}
	value := plan.Value()
	if row.Token == scanner.NativeToken {
		value = new(big.Int)
	}
	gas, err := pool.EstimateGas(ctx, row.Source, plan.To().Hex(), plan.Data(), value)
	if err != nil {
		return row, errors.New("sweep gas estimate failed")
	}
	if gas > 1000000 {
		return row, errors.New("sweep gas estimate outside bounds")
	}
	gas += gas / 5
	if gas < 21000 || gas > chain.MaxGasUnits {
		return row, errors.New("sweep gas exceeds configured limit")
	}
	row.GasLimit = gas
	fee := new(big.Int).Mul(price, new(big.Int).SetUint64(gas))
	balance, err := pool.Balance(ctx, row.Source)
	if err != nil {
		return row, errors.New("source gas balance unavailable")
	}
	needsFunding := false
	if row.Token == scanner.NativeToken {
		available := new(big.Int).Sub(balance, fee)
		if amount.Cmp(available) > 0 {
			amount.Set(available)
		}
		if amount.Sign() <= 0 {
			return row, errors.New("insufficient native funds after gas")
		}
		row.Raw = amount.String()
	} else {
		balanceRaw, err := pool.Call(ctx, "eth_call", []any{map[string]string{"to": row.Token, "data": "0x70a08231" + hex.EncodeToString(geth.LeftPadBytes(geth.HexToAddress(row.Source).Bytes(), 32))}, "latest"})
		var encoded string
		if err != nil || common.Unmarshal(balanceRaw, &encoded) != nil || len(encoded) != 66 {
			return row, errors.New("token balance unavailable")
		}
		data, err := hexutil.Decode(encoded)
		tokenBalance := new(big.Int).SetBytes(data)
		if err != nil || tokenBalance.Cmp(amount) < 0 {
			return row, errors.New("token balance below credited ledger")
		}
		needsFunding = balance.Cmp(fee) < 0
	}
	if dry {
		if needsFunding {
			row.Reason = "gas funding required"
		}
		return row, nil
	}
	if !s.Vault.Ready(vault.Revision) {
		return row, cryptopay.ErrLocked
	}
	if err := model.CreateCryptoChainSweep(lease, &row); err != nil {
		return row, err
	}
	if needsFunding {
		if err := model.SaveCryptoChainSweep(lease, &row, "prepared", "funding", "", "", ""); err != nil {
			return row, err
		}
	}
	err = s.resumeSweep(ctx, chain, pool, lease, &row)
	return row, err
}

func (s *CryptoChainService) ResumeSweep(ctx context.Context, id int, expected ...int64) (model.CryptoChainSweep, error) {
	row, err := model.ReadCryptoChainSweep(id)
	if err != nil {
		return row, err
	}
	if len(expected) > 0 && row.Version != expected[0] {
		return row, cryptopay.ErrConflict
	}
	config, err := ReadCryptoChainConfiguration()
	if err != nil {
		return row, err
	}
	chain, err := cryptoChainFor(config, row.Chain)
	if err != nil {
		return row, err
	}
	if row.ConfigRevision != config.Revision {
		return row, cryptopay.ErrConflict
	}
	lease, err := model.AcquireCryptoChainLease("sweep", cryptoChainOwner(), 2*time.Minute, config.Revision, row.VaultRevision)
	if err != nil {
		return row, err
	}
	defer model.ReleaseCryptoChainLease(lease)
	pool, err := scanner.VerifiedPool(ctx, s.pool(chain), chain.Name)
	if err != nil {
		return row, errors.New("crypto RPC chain verification failed")
	}
	err = s.resumeSweep(ctx, chain, pool.WithChainID(chain.ChainID), lease, &row)
	return row, err
}

func (s *CryptoChainService) signPreparedSweep(ctx context.Context, chain cryptopay.Chain, pool *rpc.Pool, lease model.CryptoChainLease, row *model.CryptoChainSweep) error {
	if row.ConfigRevision != lease.ConfigRevision || row.VaultRevision != lease.VaultRevision || row.ChainID != chain.ChainID {
		return cryptopay.ErrConflict
	}
	if row.Kind == "deposit" {
		available, err := cryptoChainAvailable(row.Chain, row.Source, row.Token)
		if err != nil {
			return err
		}
		amount, err := cryptoChainUint(row.Raw)
		if err != nil || amount.Cmp(available) > 0 {
			return errors.New("prepared sweep exceeds credited funds")
		}
	}
	confirmed, err := pool.ConfirmedNonce(ctx, row.Source)
	if err != nil {
		return errors.New("prepared nonce proof unavailable")
	}
	pending, err := pool.Nonce(ctx, row.Source)
	if err != nil {
		return errors.New("prepared pending nonce unavailable")
	}
	if confirmed > row.Nonce || pending > row.Nonce {
		return model.SaveCryptoChainSweep(lease, row, "prepared", "manual_review", "", "", "prepared nonce was consumed")
	}
	if pending != row.Nonce {
		return errors.New("prepared nonce has not become available")
	}
	plan, err := cryptoChainTransaction(*row)
	if err != nil {
		return err
	}
	fee := new(big.Int).Mul(plan.GasPrice(), new(big.Int).SetUint64(plan.Gas()))
	balance, err := pool.Balance(ctx, row.Source)
	if err != nil {
		return errors.New("prepared balance proof unavailable")
	}
	if balance.Cmp(new(big.Int).Add(fee, plan.Value())) < 0 {
		return errors.New("prepared balance below reserved value and fee")
	}
	signed, hash, err := s.Vault.Sign(row.DerivationIndex, row.Kind == "gas", row.VaultRevision, row.Source, row.ChainID, plan)
	if err != nil {
		return err
	}
	defer clear(signed)
	return model.SaveCryptoChainSweep(lease, row, "prepared", "signed", hex.EncodeToString(signed), hash, "")
}

func (s *CryptoChainService) fundSweep(ctx context.Context, chain cryptopay.Chain, pool *rpc.Pool, lease model.CryptoChainLease, parent *model.CryptoChainSweep) error {
	child, err := model.FindCryptoChainFunding(parent.ID)
	if err != nil {
		return err
	}
	if child == nil {
		vault, err := model.ReadCryptoChainVault()
		if err != nil {
			return err
		}
		price, err := cryptoChainUint(parent.GasPrice)
		if err != nil {
			return err
		}
		fee := new(big.Int).Mul(price, new(big.Int).SetUint64(parent.GasLimit))
		balance, err := pool.Balance(ctx, parent.Source)
		if err != nil {
			return errors.New("funding source balance unavailable")
		}
		// Preserve the exact parent plan; add a bounded margin once. A persistent
		// child identity prevents a timeout or retry from allocating another topup.
		amount := new(big.Int).Sub(new(big.Int).Add(fee, new(big.Int).Div(new(big.Int).Set(fee), big.NewInt(5))), balance)
		if amount.Sign() <= 0 {
			return model.SaveCryptoChainSweep(lease, parent, "funding", "prepared", "", "", "")
		}
		gas, err := pool.EstimateGas(ctx, vault.HotAddress, parent.Source, nil, amount)
		if err != nil || gas < 21000 || gas > chain.MaxGasUnits {
			return errors.New("gas funding estimate unavailable")
		}
		budget, err := cryptoChainUint(chain.MaxDailyGasWei)
		if err != nil {
			return err
		}
		reserved, err := model.CryptoChainDailyGasReserved(chain.Name, time.Now().UTC().Truncate(24*time.Hour).Unix())
		if err != nil {
			return err
		}
		cost := new(big.Int).Add(new(big.Int).Set(amount), new(big.Int).Mul(price, new(big.Int).SetUint64(gas)))
		for _, row := range reserved {
			n, err := cryptoChainUint(row.Raw)
			if err != nil {
				return err
			}
			p, err := cryptoChainUint(row.GasPrice)
			if err != nil {
				return err
			}
			cost.Add(cost, n)
			cost.Add(cost, new(big.Int).Mul(p, new(big.Int).SetUint64(row.GasLimit)))
		}
		if cost.Cmp(budget) > 0 {
			return cryptopay.Rule("CRYPTO_CHAIN_GAS_BUDGET", "Daily hot wallet gas budget exhausted; cancel an unsigned plan before changing this limit")
		}
		nonce, err := pool.Nonce(ctx, vault.HotAddress)
		if err != nil {
			return errors.New("hot wallet nonce unavailable")
		}
		candidate := model.CryptoChainSweep{Kind: "gas", ParentID: parent.ID, Chain: chain.Name, ChainID: chain.ChainID, Source: vault.HotAddress, Destination: parent.Source, Token: scanner.NativeToken, Raw: amount.String(), Nonce: nonce, GasPrice: price.String(), GasLimit: gas, ConfigRevision: parent.ConfigRevision, VaultRevision: parent.VaultRevision}
		if err := model.CreateCryptoChainSweep(lease, &candidate); err != nil {
			return err
		}
		child = &candidate
	}
	if err := s.resumeSweep(ctx, chain, pool, lease, child); err != nil {
		return err
	}
	if child.State != "swept" {
		if child.State == "failed" {
			return model.SaveCryptoChainSweep(lease, parent, "funding", "failed", "", "", "gas funding transaction was finalized reverted")
		}
		if child.State == "manual_review" {
			return model.SaveCryptoChainSweep(lease, parent, "funding", "manual_review", "", "", "gas funding requires review")
		}
		return nil
	}
	return model.SaveCryptoChainSweep(lease, parent, "funding", "prepared", "", "", "")
}

func (s *CryptoChainService) resumeSweep(ctx context.Context, chain cryptopay.Chain, pool *rpc.Pool, lease model.CryptoChainLease, row *model.CryptoChainSweep) error {
	if row.State == "swept" || row.State == "cancelled" || row.State == "failed" {
		return nil
	}
	if row.ConfigRevision != lease.ConfigRevision || row.VaultRevision != lease.VaultRevision || row.ChainID != chain.ChainID {
		return cryptopay.ErrConflict
	}
	if row.State == "funding" {
		if err := s.fundSweep(ctx, chain, pool, lease, row); err != nil {
			return err
		}
		if row.State != "prepared" {
			return nil
		}
	}
	if row.State == "prepared" {
		if err := s.signPreparedSweep(ctx, chain, pool, lease, row); err != nil {
			return err
		}
	}
	if row.State != "signed" && row.State != "broadcast" && !(row.State == "manual_review" && row.SignedRaw != "") {
		return errors.New("sweep requires manual review")
	}
	if _, err := verifyCryptoChainSigned(*row); err != nil {
		return model.SaveCryptoChainSweep(lease, row, row.State, "manual_review", "", "", "signed plan authentication failed")
	}
	receipt, err := scanner.VerifyTransaction(ctx, pool, row.TxHash)
	if err == nil {
		if err := verifyCryptoChainSweepReceipt(ctx, pool, *row, receipt); err != nil {
			return err
		}
		final, err := scanner.TransactionIsFinalForChain(ctx, pool, chain.Name, receipt.BlockNumber, chain.Confirmations)
		if err != nil {
			return errors.New("sweep finality proof unavailable")
		}
		if !final {
			return nil
		}
		if _, err := scanner.VerifyCanonicalBlockTimestamp(ctx, pool, receipt); err != nil {
			return errors.New("sweep canonical proof unavailable")
		}
		spent, err := cryptoChainReceiptGas(ctx, pool, *row, receipt)
		if err != nil {
			return err
		}
		row.GasSpent = spent.String()
		return model.SaveCryptoChainSweep(lease, row, row.State, "swept", "", "", "")
	}
	if errors.Is(err, scanner.ErrTransactionReverted) {
		final, err := scanner.TransactionIsFinalForChain(ctx, pool, chain.Name, receipt.BlockNumber, chain.Confirmations)
		if err != nil {
			return errors.New("reverted sweep finality proof unavailable")
		}
		if !final {
			return nil
		}
		if _, err := scanner.VerifyCanonicalBlockTimestamp(ctx, pool, receipt); err != nil {
			return errors.New("reverted sweep canonical proof unavailable")
		}
		spent, err := cryptoChainReceiptGas(ctx, pool, *row, receipt)
		if err != nil {
			return err
		}
		row.GasSpent = spent.String()
		return model.SaveCryptoChainSweep(lease, row, row.State, "failed", "", "", "transaction finalized reverted")
	}
	if !errors.Is(err, scanner.ErrReceiptNotFound) {
		return errors.New("sweep receipt evidence unavailable")
	}
	if row.State == "manual_review" {
		return errors.New("manual sweep requires exact mined transaction evidence")
	}
	confirmed, err := pool.ConfirmedNonce(ctx, row.Source)
	if err != nil {
		return errors.New("sweep confirmed nonce unavailable")
	}
	if confirmed > row.Nonce {
		return model.SaveCryptoChainSweep(lease, row, row.State, "manual_review", "", "", "reserved nonce was consumed")
	}
	// Revision/lease expiry are rechecked immediately before every network send.
	if err := model.CheckCryptoChainLease(lease); err != nil {
		return err
	}
	hash, err := pool.SendRawTransaction(ctx, "0x"+row.SignedRaw)
	if err != nil {
		return errors.New("sweep broadcast outcome is pending; reconcile this job")
	}
	if !strings.EqualFold(hash, row.TxHash) {
		return model.SaveCryptoChainSweep(lease, row, row.State, "manual_review", "", "", "RPC returned a different transaction hash")
	}
	if row.State == "signed" {
		return model.SaveCryptoChainSweep(lease, row, "signed", "broadcast", "", "", "")
	}
	return nil
}

func verifyCryptoChainSweepReceipt(ctx context.Context, pool *rpc.Pool, row model.CryptoChainSweep, receipt *scanner.ReceiptCheck) error {
	amount, err := cryptoChainUint(row.Raw)
	if err != nil {
		return err
	}
	if row.Token == scanner.NativeToken {
		return scanner.VerifyObservedTransfer(ctx, pool, scanner.Transfer{Chain: row.Chain, TxHash: row.TxHash, LogIndex: 0, From: row.Source, To: row.Destination, Token: scanner.NativeToken, Native: true, Amount: amount, BlockNumber: receipt.BlockNumber, BlockHash: receipt.BlockHash})
	}
	transfers, err := scanner.ExtractReceiptTransfers(row.Chain, receipt)
	if err != nil {
		return err
	}
	for _, transfer := range transfers {
		if strings.EqualFold(transfer.From, row.Source) && strings.EqualFold(transfer.To, row.Destination) && strings.EqualFold(transfer.Token, row.Token) && transfer.Amount.Cmp(amount) == 0 {
			return scanner.VerifyObservedTransfer(ctx, pool, transfer)
		}
	}
	return errors.New("sweep receipt lacks the reserved exact transfer")
}

func cryptoChainReceiptGas(ctx context.Context, pool *rpc.Pool, row model.CryptoChainSweep, receipt *scanner.ReceiptCheck) (*big.Int, error) {
	raw, err := pool.Call(ctx, "eth_getTransactionReceipt", []any{row.TxHash})
	if err != nil {
		return nil, errors.New("sweep gas receipt unavailable")
	}
	var proof struct {
		Hash      string `json:"transactionHash"`
		BlockHash string `json:"blockHash"`
		GasUsed   string `json:"gasUsed"`
		GasPrice  string `json:"effectiveGasPrice"`
	}
	if common.Unmarshal(raw, &proof) != nil || !strings.EqualFold(proof.Hash, row.TxHash) || !strings.EqualFold(proof.BlockHash, receipt.BlockHash) {
		return nil, errors.New("sweep gas receipt identity differs")
	}
	used, err := hexutil.DecodeUint64(proof.GasUsed)
	if err != nil || used > row.GasLimit {
		return nil, errors.New("invalid sweep gas usage")
	}
	price, err := hexutil.DecodeBig(proof.GasPrice)
	if err != nil {
		return nil, errors.New("invalid sweep effective gas price")
	}
	cap, _ := cryptoChainUint(row.GasPrice)
	if price.Sign() < 0 || price.Cmp(cap) > 0 {
		return nil, errors.New("sweep gas price exceeds signed price")
	}
	return new(big.Int).Mul(price, new(big.Int).SetUint64(used)), nil
}
