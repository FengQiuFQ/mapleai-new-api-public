package service

import (
	"errors"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

const BillingSourceBonus = "bonus"

// WalletFunding owns both wallet and relay-token financial effects. Its caller
// must not separately mutate token quota around this durable adapter.
type WalletFunding struct {
	userId             int
	tokenId            int
	requestId          string
	snapshot           *model.SubsiteBillingSnapshot
	playground         bool
	consumed           int
	initialized        bool
	consumeLog         *model.Log
	consumeLogPrepared bool
	mu                 sync.Mutex
}

var _ FundingSource = (*WalletFunding)(nil)

func (w *WalletFunding) PrepareConsumeLog(log *model.Log) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.consumeLogPrepared = true
	w.consumeLog = nil
	if log != nil {
		copy := *log
		w.consumeLog = &copy
	}
	return nil
}

func NewWalletFunding(userID, tokenID int, requestID string, snapshot *model.SubsiteBillingSnapshot, playground bool) *WalletFunding {
	if requestID == "" {
		requestID = common.GetUUID()
	}
	if playground {
		tokenID = 0
	}
	w := &WalletFunding{userId: userID, tokenId: tokenID, requestId: requestID, playground: playground}
	if snapshot != nil {
		copied := *snapshot
		w.snapshot = &copied
	}
	return w
}

func (w *WalletFunding) identity() model.WalletRequestIdentity {
	return model.WalletRequestIdentity{UserID: w.userId, TokenID: w.tokenId, RequestID: w.requestId, Snapshot: w.snapshot}
}

func (w *WalletFunding) Source() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.snapshot != nil && w.snapshot.FundingSource == "bonus" {
		return BillingSourceBonus
	}
	return BillingSourceWallet
}

func (w *WalletFunding) RequestID() string  { w.mu.Lock(); defer w.mu.Unlock(); return w.requestId }
func (w *WalletFunding) ReservedQuota() int { w.mu.Lock(); defer w.mu.Unlock(); return w.consumed }

func (w *WalletFunding) PreConsume(amount int) error {
	return w.ReserveIncrement(amount, true)
}

func (w *WalletFunding) ReserveIncrement(amount int, requireAvailable bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if amount < 0 || amount > common.MaxWalletQuota-w.consumed || !w.playground && w.tokenId <= 0 {
		return model.ErrWalletRequestInput
	}
	if w.requestId == "" {
		w.requestId = common.GetUUID()
	}
	receipt, err := model.ReserveWalletRequest(w.identity(), w.consumed+amount, !requireAvailable)
	if errors.Is(err, model.ErrWalletInsufficient) {
		return ErrInsufficientWalletQuota
	}
	if err == nil {
		w.consumed, w.initialized = receipt.Reserved, true
	}
	return err
}

func (w *WalletFunding) RollbackReserve(amount int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if amount < 0 || amount > w.consumed {
		return model.ErrWalletRequestInput
	}
	if err := model.ReleaseWalletRequestReservation(w.identity(), w.consumed, amount); err != nil {
		return err
	}
	w.consumed -= amount
	return nil
}

func (w *WalletFunding) SetPricingSnapshot(snapshot *model.SubsiteBillingSnapshot) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	old, _ := common.Marshal(w.snapshot)
	next, err := common.Marshal(snapshot)
	if err != nil {
		return err
	}
	if string(old) == string(next) {
		return nil
	}
	if w.initialized {
		if err := model.UpdateWalletRequestPricing(w.identity(), snapshot); err != nil {
			return err
		}
	}
	w.snapshot = nil
	if snapshot != nil {
		copied := *snapshot
		w.snapshot = &copied
	}
	return nil
}

func (w *WalletFunding) Settle(delta int) error {
	_, err := w.settleWithReceipt(delta)
	return err
}

func (w *WalletFunding) settleWithReceipt(delta int) (billingSettlementReceipt, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if delta < -w.consumed || delta > common.MaxWalletQuota-w.consumed {
		return billingSettlementReceipt{}, model.ErrWalletRequestInput
	}
	var logs []*model.Log
	if w.consumeLogPrepared {
		logs = []*model.Log{w.consumeLog}
	}
	row, replay, err := model.FinalizeWalletRequest(w.identity(), w.consumed+delta, false, logs...)
	if err != nil {
		return billingSettlementReceipt{}, err
	}
	return billingSettlementReceipt{committed: true, replay: replay, charged: row.Charged}, nil
}

func (w *WalletFunding) Refund() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, _, err := model.FinalizeWalletRequest(w.identity(), 0, true)
	if errors.Is(err, gorm.ErrRecordNotFound) && !w.initialized {
		return nil
	}
	return err
}

func (w *WalletFunding) HandoffTask(taskID int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return model.HandoffWalletRequestTask(w.identity(), taskID)
}
