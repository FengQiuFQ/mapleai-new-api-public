package service

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cryptopay"
	"github.com/QuantumNous/new-api/pkg/cryptopay/rpc"
	"github.com/QuantumNous/new-api/pkg/cryptopay/scanner"
)

type cryptoSharedTarget struct {
	Address string
	Asset   cryptopay.Asset
}

func cryptoSharedTargets(config cryptopay.Config, chain cryptopay.Chain) ([]cryptoSharedTarget, error) {
	var targets []cryptoSharedTarget
	if entry, ok := config.SharedChain(chain.Name); ok {
		for _, token := range entry.Tokens {
			asset, ok := chain.Asset(token)
			if ok {
				targets = append(targets, cryptoSharedTarget{Address: strings.ToLower(entry.ReceiveAddress), Asset: asset})
			}
		}
	}
	orders, err := model.ListCryptoSharedDrainOrders(chain.Name)
	if err != nil {
		return nil, err
	}
	for _, order := range orders {
		targets = append(targets, cryptoSharedTarget{Address: order.ReceiveAddress, Asset: cryptopay.Asset{Token: order.TokenContract, Symbol: order.TokenSymbol, Decimals: order.Decimals}})
	}
	return targets, nil
}

func cryptoSharedOwnedSender(address string, config cryptopay.Config, addresses []model.CryptoChainAddress, hot string) bool {
	if strings.EqualFold(address, hot) && hot != "" {
		return true
	}
	for _, owned := range addresses {
		if strings.EqualFold(address, owned.Address) {
			return true
		}
	}
	for _, chain := range config.Chains {
		if strings.EqualFold(address, chain.SweepTo) {
			return true
		}
	}
	if config.SharedAddress != nil {
		for _, entry := range config.SharedAddress.Chains {
			if strings.EqualFold(address, entry.ReceiveAddress) {
				return true
			}
		}
	}
	return false
}

func (s *CryptoChainService) sharedPool(ctx context.Context, config cryptopay.Config, name string) (cryptopay.Chain, *rpc.Pool, error) {
	chain, err := configuredCryptoChain(config, name)
	if err != nil {
		return chain, nil, err
	}
	pool, err := scanner.VerifiedPool(ctx, s.pool(chain), name)
	if err != nil {
		return chain, nil, errors.New("crypto RPC chain verification failed")
	}
	return chain, pool.WithChainID(chain.ChainID), nil
}

func sharedObservation(transfer scanner.Transfer, decimals int) model.CryptoSharedObservation {
	return model.CryptoSharedObservation{Chain: transfer.Chain, TxHash: transfer.TxHash, LogIndex: transfer.LogIndex, From: transfer.From, To: transfer.To, Token: transfer.Token, Raw: transfer.Amount.String(), Decimals: decimals, BlockNumber: transfer.BlockNumber, BlockHash: transfer.BlockHash}
}

// A successful HTTP response or a transaction hash is never payment evidence.
// Every observation proves the exact ERC-20 log, canonical time and finality.
func (s *CryptoChainService) processSharedTransfer(ctx context.Context, pool *rpc.Pool, chain cryptopay.Chain, lease model.CryptoChainLease, transfer scanner.Transfer, decimals int, manualOrder *model.CryptoSharedOrder, note string) (model.CryptoSharedOrder, error) {
	var empty model.CryptoSharedOrder
	if transfer.Native || transfer.Token == scanner.NativeToken || transfer.Amount == nil || transfer.Amount.Sign() <= 0 {
		return empty, cryptopay.Rule("TX_TRANSFER_MISMATCH", "A shared order requires the exact ERC-20 transfer")
	}
	config, err := ReadCryptoChainConfiguration()
	if err != nil {
		return empty, err
	}
	if config.Revision != lease.ConfigRevision {
		return empty, cryptopay.ErrConflict
	}
	addresses, err := model.ListCryptoChainAddresses()
	if err != nil {
		return empty, err
	}
	vault, err := model.ReadCryptoChainVault()
	if err != nil {
		return empty, err
	}
	if cryptoSharedOwnedSender(transfer.From, config, addresses, vault.HotAddress) {
		return empty, cryptopay.Rule("TX_OWN_SENDER", "Managed wallet transfers cannot settle a shared order")
	}
	historical, err := model.ListCryptoSharedReceivingAddresses()
	if err != nil {
		return empty, err
	}
	for _, address := range historical {
		if strings.EqualFold(transfer.From, address) {
			return empty, cryptopay.Rule("TX_OWN_SENDER", "Managed wallet transfers cannot settle a shared order")
		}
	}
	if err := scanner.VerifyObservedTransfer(ctx, pool, transfer); err != nil {
		return empty, err
	}
	receipt, err := scanner.VerifyTransaction(ctx, pool, transfer.TxHash)
	if err != nil {
		return empty, err
	}
	stamp, err := scanner.VerifyCanonicalBlockTimestamp(ctx, pool, receipt)
	if err != nil {
		return empty, err
	}
	observation := sharedObservation(transfer, decimals)
	observation.BlockTimestamp = stamp.Unix()
	observation.Required = cryptopay.SharedConfirmationFloor(chain.Name, chain.Confirmations)
	observation.ReorgWindow = chain.ReorgWindow
	if manualOrder != nil {
		observation.ManualOrderID, observation.ExpectedVersion, observation.Note = manualOrder.ID, manualOrder.Version, note
		observation.Required = max(observation.Required, manualOrder.RequiredConfirmations)
	} else {
		required, err := model.CryptoSharedRequiredConfirmations(observation)
		if err != nil {
			return empty, err
		}
		observation.Required = max(observation.Required, required)
	}
	observation.Final, err = scanner.TransactionIsFinalForChain(ctx, pool, chain.Name, transfer.BlockNumber, observation.Required)
	if err != nil {
		return empty, err
	}
	head, err := pool.BlockNumber(ctx)
	if err != nil {
		return empty, err
	}
	if head > transfer.BlockNumber {
		observation.Confirmations = head - transfer.BlockNumber
	}
	if observation.Final {
		observation.Confirmations = max(observation.Confirmations, observation.Required)
	}
	if manualOrder != nil && !observation.Final {
		return empty, cryptopay.Rule("TX_NOT_FINAL", "Wait for the transaction's final confirmation depth")
	}
	order, _, err := model.ObserveCryptoSharedTransfer(lease, observation)
	return order, err
}

func (s *CryptoChainService) recheckSharedTransfers(ctx context.Context, pool *rpc.Pool, chain cryptopay.Chain, lease model.CryptoChainLease, minimum uint64) error {
	for after := 0; ; {
		rows, err := model.ListCryptoSharedRechecks(chain.Name, minimum, after)
		if err != nil {
			return err
		}
		for _, row := range rows {
			raw, ok := new(big.Int).SetString(row.Raw, 10)
			if !ok {
				return errors.New("stored shared transfer amount is invalid")
			}
			transfer := scanner.Transfer{Chain: row.Chain, TxHash: row.TxHash, LogIndex: row.LogIndex, From: row.FromAddress, To: row.ReceiveAddress, Token: row.TokenContract, Amount: raw, BlockNumber: row.BlockNumber, BlockHash: row.BlockHash}
			receipt, receiptErr := scanner.VerifyTransaction(ctx, pool, row.TxHash)
			if receiptErr == nil {
				// A short reorg may move the same transaction to another log index.
				logs, err := scanner.ExtractReceiptTransfers(chain.Name, receipt)
				if err != nil {
					return err
				}
				matches := []scanner.Transfer{}
				for _, current := range logs {
					if current.Amount.Cmp(raw) == 0 && strings.EqualFold(current.To, transfer.To) && strings.EqualFold(current.Token, transfer.Token) {
						matches = append(matches, current)
					}
				}
				if len(matches) == 1 {
					transfer = matches[0]
				}
			}
			_, verifyErr := s.processSharedTransfer(ctx, pool, chain, lease, transfer, row.Decimals, nil, "")
			if errors.Is(verifyErr, scanner.ErrReceiptNotFound) || errors.Is(verifyErr, scanner.ErrNonCanonicalBlock) || errors.Is(verifyErr, scanner.ErrTransactionReverted) || errors.Is(verifyErr, scanner.ErrTransferMismatch) {
				reason := "reorg_noncanonical"
				if errors.Is(verifyErr, scanner.ErrReceiptNotFound) {
					reason = "reorg_receipt_missing"
				}
				if err := model.RevertCryptoSharedReceipt(lease, row.Identity, reason); err != nil {
					return err
				}
				continue
			}
			if verifyErr != nil {
				return verifyErr
			}
		}
		if len(rows) < 500 {
			return nil
		}
		after = rows[len(rows)-1].ID
	}
}

func CreateCryptoSharedOrder(userID int, chain, token, amount string) (model.CryptoSharedOrder, error) {
	return model.CreateCryptoSharedOrder(userID, chain, token, amount, decodeCryptoChainConfiguration)
}

func (s *CryptoChainService) ConfirmSharedOrder(ctx context.Context, id int, version int64, hash string, logIndex *int, note string) (model.CryptoSharedOrder, error) {
	order, err := model.GetCryptoSharedOrder(id, 0)
	if err != nil {
		return order, err
	}
	if order.Version != version || order.Status == "paid" {
		return order, cryptopay.ErrConflict
	}
	config, err := ReadCryptoChainConfiguration()
	if err != nil {
		return order, err
	}
	chain, pool, err := s.sharedPool(ctx, config, order.Chain)
	if err != nil {
		return order, err
	}
	lease, err := model.AcquireCryptoChainLease("shared-confirm:"+order.OrderNo, cryptoChainOwner(), 2*time.Minute, config.Revision)
	if err != nil {
		return order, err
	}
	defer model.ReleaseCryptoChainLease(lease)
	receipt, err := scanner.VerifyTransaction(ctx, pool, hash)
	if err != nil {
		return order, err
	}
	transfers, err := scanner.ExtractReceiptTransfers(order.Chain, receipt)
	if err != nil {
		return order, err
	}
	var candidates []scanner.Transfer
	addresses, err := model.ListCryptoChainAddresses()
	if err != nil {
		return order, err
	}
	vault, err := model.ReadCryptoChainVault()
	if err != nil {
		return order, err
	}
	for _, transfer := range transfers {
		if logIndex != nil && transfer.LogIndex != *logIndex {
			continue
		}
		if transfer.Amount.String() == order.Raw && strings.EqualFold(transfer.To, order.ReceiveAddress) && strings.EqualFold(transfer.Token, order.TokenContract) {
			if cryptoSharedOwnedSender(transfer.From, config, addresses, vault.HotAddress) {
				return order, cryptopay.Rule("TX_OWN_SENDER", "Managed wallet transfers cannot settle a shared order")
			}
			candidates = append(candidates, transfer)
		}
	}
	if len(candidates) == 0 {
		return order, cryptopay.Rule("TX_TRANSFER_MISMATCH", "No exact token, recipient and amount match was found in the receipt")
	}
	if len(candidates) > 1 {
		return order, cryptopay.Rule("TX_AMBIGUOUS_LOG", "Specify the matching log index from this transaction")
	}
	return s.processSharedTransfer(ctx, pool, chain, lease, candidates[0], order.Decimals, &order, note)
}
