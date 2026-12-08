package service

import (
	"sync"

	"github.com/QuantumNous/new-api/model"
)

const BillingSourceTeam = "team"

// TeamFunding persists its lifecycle by request ID, so retrying a completion
// after a lost response does not charge or refund the shared wallet twice.
type TeamFunding struct {
	TeamID             int
	UserID             int
	TokenID            int
	RequestID          string
	Usage              model.TeamUsage
	Snapshot           *model.SubsiteBillingSnapshot
	mu                 sync.Mutex
	reserved           int
	consumeLog         *model.Log
	consumeLogPrepared bool
}

var _ FundingSource = (*TeamFunding)(nil)

func (f *TeamFunding) PrepareConsumeLog(log *model.Log) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.consumeLogPrepared = true
	f.consumeLog = nil
	if log != nil {
		copy := *log
		f.consumeLog = &copy
	}
	return nil
}

func NewTeamFunding(teamID, userID, tokenID int, requestID string) *TeamFunding {
	return &TeamFunding{TeamID: teamID, UserID: userID, TokenID: tokenID, RequestID: requestID}
}

func (f *TeamFunding) Source() string { return BillingSourceTeam }

func (f *TeamFunding) SetUsage(usage model.TeamUsage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Usage = usage
}

func (f *TeamFunding) SetPricingSnapshot(snapshot *model.SubsiteBillingSnapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Snapshot = snapshot
}

func (f *TeamFunding) PreConsume(amount int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if amount < 0 || f.reserved > 0 && amount > int(^uint(0)>>1)-f.reserved {
		return model.ErrTeamInput
	}
	record, err := model.ReserveTeamRequestQuota(f.TeamID, f.UserID, f.TokenID, f.RequestID, f.reserved+amount)
	if err == nil {
		f.reserved = record.Reserved
	}
	return err
}

func (f *TeamFunding) Settle(delta int) error {
	_, err := f.settleWithReceipt(delta)
	return err
}

func (f *TeamFunding) settleWithReceipt(delta int) (billingSettlementReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var logs []*model.Log
	if f.consumeLogPrepared {
		logs = []*model.Log{f.consumeLog}
	}
	replay, err := model.FinishTeamRequestQuota(f.TeamID, f.UserID, f.TokenID, f.RequestID, f.reserved+delta, f.Usage, false, f.Snapshot, logs...)
	return billingSettlementReceipt{committed: err == nil, replay: replay, charged: f.reserved + delta}, err
}

func (f *TeamFunding) Refund() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, err := model.FinishTeamRequestQuota(f.TeamID, f.UserID, f.TokenID, f.RequestID, 0, model.TeamUsage{}, true, f.Snapshot)
	return err
}

func (f *TeamFunding) RollbackReserve(amount int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if amount < 0 || amount > f.reserved {
		return model.ErrTeamInput
	}
	err := model.ReleaseTeamRequestReservation(f.TeamID, f.UserID, f.TokenID, f.RequestID, amount)
	if err == nil {
		f.reserved -= amount
	}
	return err
}

func (f *TeamFunding) ReservedQuota() int { f.mu.Lock(); defer f.mu.Unlock(); return f.reserved }
