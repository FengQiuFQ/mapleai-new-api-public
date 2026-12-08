package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
)

// ---------------------------------------------------------------------------
// BillingSession — 统一计费会话
// ---------------------------------------------------------------------------

// BillingSession 封装单次请求的预扣费/结算/退款生命周期。
// 实现 relaycommon.BillingSettler 接口。
type BillingSession struct {
	relayInfo         *relaycommon.RelayInfo
	funding           FundingSource
	preConsumedQuota  int  // 实际预扣额度（信任用户可能为 0）
	tokenConsumed     int  // 令牌额度实际扣减量
	extraReserved     int  // 发送前补充预扣的额度（订阅退款时需要单独回滚）
	trusted           bool // 是否命中信任额度旁路
	fundingSettled    bool // funding.Settle 已成功，资金来源已提交
	fundingReceipt    billingSettlementReceipt
	settlementStarted bool // A completed result retains its hold if settlement fails.
	settled           bool // Settle 全部完成（资金 + 令牌）
	settledQuota      int
	realtimeConsumed  int
	refunded          bool   // Refund 已调用
	lang              string // 请求声明的语言，为空表示未声明
	mu                sync.Mutex
}

// PrepareConsumeLog freezes the complete usage display before any completed
// financial intent. Its outbox entry is committed by the funding transaction.
func (s *BillingSession) PrepareConsumeLog(log *model.Log) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.syncPricingSnapshot(); err != nil {
		return err
	}
	if log != nil && s.relayInfo.IsPlayground {
		copy := *log
		copy.TokenId = 0
		log = &copy
	}
	switch funding := s.funding.(type) {
	case *WalletFunding:
		return funding.PrepareConsumeLog(log)
	case *TeamFunding:
		return funding.PrepareConsumeLog(log)
	case *SubscriptionFunding:
		funding.consumeLogPrepared, funding.consumeLog = true, nil
		if log != nil {
			copy := *log
			funding.consumeLog = &copy
		}
		return nil
	default:
		return nil
	}
}

// Settle 根据实际消耗额度进行结算。
// 资金来源和令牌额度分两步提交：若资金来源已提交但令牌调整失败，
// 会标记 fundingSettled 防止 Refund 对已提交的资金来源执行退款。
func (s *BillingSession) Settle(actualQuota int) error {
	_, err := s.settleWithReceipt(actualQuota)
	return err
}

func (s *BillingSession) settleWithReceipt(actualQuota int) (billingSettlementReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settled {
		if s.funding.Source() == BillingSourceTeam && s.settledQuota != actualQuota {
			return billingSettlementReceipt{}, model.ErrTeamConflict
		}
		if s.funding.Source() == BillingSourceSubscription && s.settledQuota != actualQuota {
			return billingSettlementReceipt{}, model.ErrSubscriptionRequestConflict
		}
		if _, ok := s.funding.(*WalletFunding); ok && s.settledQuota != actualQuota {
			return billingSettlementReceipt{}, model.ErrWalletRequestConflict
		}
		receipt := s.fundingReceipt
		receipt.replay = true
		return receipt, nil
	}
	if actualQuota < 0 || s.refunded {
		return billingSettlementReceipt{}, errors.New("invalid billing settlement state")
	}
	delta := actualQuota - s.preConsumedQuota
	if err := s.syncPricingSnapshot(); err != nil {
		return billingSettlementReceipt{}, err
	}
	s.settlementStarted = true
	// 1) 调整资金来源（仅在尚未提交时执行，防止重复调用）
	if !s.fundingSettled {
		var receipt billingSettlementReceipt
		var err error
		if funding, ok := s.funding.(interface {
			settleWithReceipt(int) (billingSettlementReceipt, error)
		}); ok {
			receipt, err = funding.settleWithReceipt(delta)
		} else {
			err = s.funding.Settle(delta)
		}
		if err != nil {
			return billingSettlementReceipt{}, err
		}
		s.fundingReceipt = receipt
		s.fundingSettled = true
	}
	// 2) 调整令牌额度
	var tokenErr error
	if delta != 0 && !s.relayInfo.IsPlayground && !s.managesTokenQuota() {
		if delta > 0 {
			tokenErr = model.DecreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, delta)
		} else {
			tokenErr = model.IncreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, -delta)
		}
		if tokenErr != nil {
			// 资金来源已提交，令牌调整失败只能记录日志；标记 settled 防止 Refund 误退资金
			common.SysLog(common.LogText("error adjusting token quota after funding settled (userId=%d, tokenId=%d, delta=%d): %s",
				s.relayInfo.UserId, s.relayInfo.TokenId, delta, tokenErr.Error()))
		}
	}
	// 3) 更新 relayInfo 上的订阅 PostDelta（用于日志）
	if s.funding.Source() == BillingSourceSubscription {
		s.relayInfo.SubscriptionPostDelta += int64(delta)
	}
	s.settled = true
	s.settledQuota = actualQuota
	return s.fundingReceipt, tokenErr
}

// HandoffTeamTask transfers the existing durable hold to the persisted task.
// Polling settles its final cost and token delta in the same database transaction.
func (s *BillingSession) HandoffTeamTask() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.funding.(*TeamFunding); !ok || s.refunded || s.settled {
		return errors.New("invalid team task handoff")
	}
	s.fundingSettled, s.settled = true, true
	s.settledQuota = s.preConsumedQuota
	return nil
}

func (s *BillingSession) HandoffWalletTask(taskID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	funding, ok := s.funding.(*WalletFunding)
	if !ok || s.refunded || s.settled {
		return errors.New("invalid wallet task handoff")
	}
	if err := funding.HandoffTask(taskID); err != nil {
		return err
	}
	s.fundingSettled, s.settled = true, true
	s.settledQuota = s.preConsumedQuota
	return nil
}

func (s *BillingSession) HandoffSubscriptionTask(taskID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	funding, ok := s.funding.(*SubscriptionFunding)
	if !ok || taskID <= 0 || s.refunded || s.settled {
		return errors.New("invalid subscription task handoff")
	}
	var receipt model.SubscriptionPreConsumeRecord
	if err := model.DB.Where("request_id = ? AND task_id = ? AND status = ?", funding.requestId, taskID, "consumed").First(&receipt).Error; err != nil {
		return err
	}
	s.fundingSettled, s.settled, s.settledQuota = true, true, s.preConsumedQuota
	return nil
}

func (s *BillingSession) syncPricingSnapshot() error {
	switch funding := s.funding.(type) {
	case *TeamFunding:
		funding.SetPricingSnapshot(s.relayInfo.SubsiteBilling)
	case *WalletFunding:
		return funding.SetPricingSnapshot(s.relayInfo.SubsiteBilling)
	}
	return nil
}

// ReserveRealtime accounts for each completed response against the same hold.
// The final aggregate settlement reconciles it once instead of charging twice.
func (s *BillingSession) ReserveRealtime(quota int) error {
	s.mu.Lock()
	if quota < 0 || s.realtimeConsumed > common.MaxWalletQuota-quota {
		s.mu.Unlock()
		return errors.New("invalid realtime quota")
	}
	s.realtimeConsumed += quota
	target := s.realtimeConsumed
	s.mu.Unlock()
	return s.ReserveBeforeSubmit(target)
}

func (s *BillingSession) SetUsage(usage *dto.Usage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if funding, ok := s.funding.(*TeamFunding); ok {
		usage = effectiveBillingUsage(usage)
		if usage != nil {
			funding.SetUsage(model.TeamUsage{InputTokens: max(usage.PromptTokens, 0), OutputTokens: max(usage.CompletionTokens, 0), CacheTokens: max(usage.PromptTokensDetails.CachedTokens, 0)})
		}
	}
}

// Refund 退还所有预扣费，幂等安全，异步执行。
func (s *BillingSession) Refund(c *gin.Context) {
	s.mu.Lock()
	if s.settled || s.refunded || !s.needsRefundLocked() {
		s.mu.Unlock()
		return
	}
	s.refunded = true
	s.mu.Unlock()

	logger.LogInfo(c, common.LogText("user %d request failed, refunding the pre-consumed quota (token_quota=%s, funding=%s)",
		s.relayInfo.UserId,
		logger.FormatQuota(s.tokenConsumed),
		s.funding.Source(),
	))

	// 复制需要的值到闭包中
	tokenId := s.relayInfo.TokenId
	tokenKey := s.relayInfo.TokenKey
	isPlayground := s.relayInfo.IsPlayground
	tokenConsumed := s.tokenConsumed
	funding := s.funding
	managedToken := s.managesTokenQuota()
	if managedToken {
		// Persist the known failure before returning. Queuing this work only
		// in memory would strand the durable hold on a process exit.
		if err := funding.Refund(); err != nil {
			common.SysLog(common.LogText("error refunding durable billing source: %s", err.Error()))
			s.mu.Lock()
			s.refunded = false
			s.mu.Unlock()
		}
		return
	}

	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	if err := common.GoWithMaintenance(ctx, func() {
		// 1) 退还资金来源
		if err := funding.Refund(); err != nil {
			common.SysLog(common.LogText("error refunding billing source: %s", err.Error()))
		}
		// 2) 退还令牌额度
		if tokenConsumed > 0 && !isPlayground && !managedToken {
			if err := model.IncreaseTokenQuota(tokenId, tokenKey, tokenConsumed); err != nil {
				common.SysLog(common.LogText("error refunding token quota: %s", err.Error()))
			}
		}
	}); err != nil {
		common.SysError(common.LogText("failed to enqueue billing refund: %v", err))
		s.mu.Lock()
		s.refunded = false
		s.mu.Unlock()
	}
}

// NeedsRefund 返回是否存在需要退还的预扣状态。
func (s *BillingSession) NeedsRefund() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.needsRefundLocked()
}

func (s *BillingSession) needsRefundLocked() bool {
	if s.settled || s.refunded || s.fundingSettled || s.settlementStarted {
		// fundingSettled 时资金来源已提交结算，不能再退预扣费
		return false
	}
	if s.tokenConsumed > 0 {
		return true
	}
	// 订阅可能在 tokenConsumed=0 时仍预扣了额度
	if sub, ok := s.funding.(*SubscriptionFunding); ok && sub.preConsumed > 0 {
		return true
	}
	if _, ok := s.funding.(*TeamFunding); ok {
		return true // A zero-amount durable reservation still needs a terminal state.
	}
	if _, ok := s.funding.(*WalletFunding); ok {
		return true
	}
	return false
}

// GetPreConsumedQuota 返回实际预扣的额度。
func (s *BillingSession) GetPreConsumedQuota() int {
	return s.preConsumedQuota
}

func (s *BillingSession) Reserve(targetQuota int) error {
	return s.reserve(targetQuota, false)
}

// ReserveBeforeSubmit 在发起上游请求前补扣，钱包余额必须覆盖差额。
func (s *BillingSession) ReserveBeforeSubmit(targetQuota int) error {
	return s.reserve(targetQuota, true)
}

func (s *BillingSession) managesTokenQuota() bool {
	switch s.funding.(type) {
	case *TeamFunding, *WalletFunding, *SubscriptionFunding:
		return true
	}
	return false
}

func (s *BillingSession) reserve(targetQuota int, requireAvailableQuota bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.relayInfo != nil {
		_, imageRequest := s.relayInfo.Request.(*dto.ImageRequest)
		requireAvailableQuota = requireAvailableQuota || imageRequest || s.relayInfo.ImageRequestCount > 0
	}
	if err := s.syncPricingSnapshot(); err != nil {
		return err
	}
	if s.settled || s.refunded || s.trusted && !requireAvailableQuota || targetQuota <= s.preConsumedQuota {
		return nil
	}

	delta := targetQuota - s.preConsumedQuota
	if delta <= 0 {
		return nil
	}

	if err := s.reserveFunding(delta, requireAvailableQuota); err != nil {
		return err
	}
	if err := s.reserveToken(delta); err != nil {
		s.rollbackFundingReserve(delta)
		return err
	}

	s.preConsumedQuota += delta
	s.tokenConsumed += delta
	s.extraReserved += delta
	if requireAvailableQuota {
		s.trusted = false
	}
	s.syncRelayInfo()
	return nil
}

// ---------------------------------------------------------------------------
// PreConsume — 统一预扣费入口（含信任额度旁路）
// ---------------------------------------------------------------------------

// preConsume 执行预扣费：信任检查 -> 令牌预扣 -> 资金来源预扣。
// 任一步骤失败时原子回滚已完成的步骤。
func (s *BillingSession) preConsume(c *gin.Context, quota int) *types.NewAPIError {
	effectiveQuota := quota

	// ---- 信任额度旁路 ----
	if s.shouldTrust(c) {
		s.trusted = true
		effectiveQuota = 0
		logger.LogInfo(c, common.LogText("user %d has enough quota, trusted without pre-consume (funding=%s)", s.relayInfo.UserId, s.funding.Source()))
	} else if effectiveQuota > 0 {
		logger.LogInfo(c, common.LogText("user %d needs pre-consume %s (funding=%s)", s.relayInfo.UserId, logger.FormatQuota(effectiveQuota), s.funding.Source()))
	}

	// ---- 1) 预扣令牌额度 ----
	if effectiveQuota > 0 && !s.managesTokenQuota() {
		if err := PreConsumeTokenQuota(s.relayInfo, effectiveQuota); err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		s.tokenConsumed = effectiveQuota
	}

	// ---- 2) 预扣资金来源 ----
	if err := s.funding.PreConsume(effectiveQuota); err != nil {
		// 预扣费失败，回滚令牌额度
		if s.tokenConsumed > 0 && !s.relayInfo.IsPlayground {
			if rollbackErr := model.IncreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, s.tokenConsumed); rollbackErr != nil {
				common.SysLog(common.LogText("error rolling back token quota (userId=%d, tokenId=%d, amount=%d, fundingErr=%s): %s",
					s.relayInfo.UserId, s.relayInfo.TokenId, s.tokenConsumed, err.Error(), rollbackErr.Error()))
			}
			s.tokenConsumed = 0
		}
		// TODO: model 层应定义哨兵错误（如 ErrNoActiveSubscription），用 errors.Is 替代字符串匹配
		if s.funding.Source() == BillingSourceTeam {
			return teamBillingError(err)
		}
		if errors.Is(err, model.ErrWalletTokenQuota) || errors.Is(err, model.ErrSubscriptionTokenQuota) {
			return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		if errors.Is(err, ErrInsufficientWalletQuota) {
			userQuota, quotaErr := model.GetUserQuota(s.relayInfo.UserId, false)
			if quotaErr != nil {
				userQuota = 0
			}
			return types.NewErrorWithStatusCode(
				errors.New(i18n.T(c, i18n.MsgQuotaUserInsufficient, map[string]any{"Remaining": logger.FormatQuota(userQuota)})),
				types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		errMsg := err.Error()
		if strings.Contains(errMsg, "no active subscription") || strings.Contains(errMsg, "subscription quota insufficient") {
			return types.NewErrorWithStatusCode(errors.New(i18n.T(c, i18n.MsgQuotaSubscriptionInsufficient, map[string]any{"Error": errMsg})), types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}

	s.preConsumedQuota = effectiveQuota
	if s.managesTokenQuota() {
		s.tokenConsumed = effectiveQuota
	}

	// ---- 同步 RelayInfo 兼容字段 ----
	s.syncRelayInfo()

	return nil
}

func (s *BillingSession) reserveFunding(delta int, requireAvailableQuota bool) error {
	switch funding := s.funding.(type) {
	case *WalletFunding:
		if err := funding.ReserveIncrement(delta, requireAvailableQuota); err != nil {
			if errors.Is(err, ErrInsufficientWalletQuota) {
				return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
			}
			if errors.Is(err, model.ErrWalletTokenQuota) {
				return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
			}
			return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
		}
		return nil
	case *SubscriptionFunding:
		if err := funding.Reserve(delta); err != nil {
			if errors.Is(err, model.ErrSubscriptionTokenQuota) {
				return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
			}
			return types.NewErrorWithStatusCode(
				errors.New(i18n.Translate(s.lang, i18n.MsgQuotaSubscriptionInsufficient, map[string]any{"Error": err.Error()})),
				types.ErrorCodeInsufficientUserQuota,
				http.StatusForbidden,
				types.ErrOptionWithSkipRetry(),
				types.ErrOptionWithNoRecordErrorLog(),
			)
		}
		return nil
	case *TeamFunding:
		if err := funding.PreConsume(delta); err != nil {
			return teamBillingError(err)
		}
		return nil
	default:
		return types.NewError(fmt.Errorf("unsupported funding source: %s", s.funding.Source()), types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}
}

func (s *BillingSession) rollbackFundingReserve(delta int) {
	switch funding := s.funding.(type) {
	case *WalletFunding:
		if err := funding.RollbackReserve(delta); err != nil {
			common.SysLog(common.LogText("error rolling back wallet funding reserve: %s", err.Error()))
		}
	case *SubscriptionFunding:
		if err := funding.Reserve(-delta); err != nil {
			common.SysLog(common.LogText("error rolling back subscription funding reserve: %s", err.Error()))
		}
	case *TeamFunding:
		if err := funding.RollbackReserve(delta); err != nil {
			common.SysLog(common.LogText("error rolling back team funding reserve: %s", err.Error()))
		}
	}
}

func (s *BillingSession) reserveToken(delta int) error {
	if delta <= 0 || s.relayInfo.IsPlayground || s.managesTokenQuota() {
		return nil
	}
	if err := PreConsumeTokenQuota(s.relayInfo, delta); err != nil {
		return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	return nil
}

// shouldTrust 统一信任额度检查，适用于钱包和订阅。
func (s *BillingSession) shouldTrust(c *gin.Context) bool {
	// 异步任务（ForcePreConsume=true）必须预扣全额，不允许信任旁路
	if s.relayInfo.ForcePreConsume {
		return false
	}

	trustQuota := operation_setting.GetQuotaSetting().TrustQuotaUSD * common.QuotaPerUnit
	if trustQuota <= 0 || math.IsNaN(trustQuota) || math.IsInf(trustQuota, 0) {
		return false
	}

	// 检查令牌是否充足
	tokenTrusted := s.relayInfo.TokenUnlimited
	if !tokenTrusted {
		tokenQuota := c.GetInt("token_quota")
		tokenTrusted = float64(tokenQuota) > trustQuota
	}
	if !tokenTrusted {
		return false
	}

	switch s.funding.Source() {
	case BillingSourceWallet:
		return float64(s.relayInfo.UserQuota) > trustQuota
	case BillingSourceSubscription:
		// 订阅不能启用信任旁路。原因：
		// 1. PreConsumeUserSubscription 要求 amount>0 来创建预扣记录并锁定订阅
		// 2. SubscriptionFunding.PreConsume 忽略参数，始终用 s.amount 预扣
		// 3. 若信任旁路将 effectiveQuota 设为 0，会导致 preConsumedQuota 与实际订阅预扣不一致
		return false
	default:
		return false
	}
}

// syncRelayInfo 将 BillingSession 的状态同步到 RelayInfo 的兼容字段上。
func (s *BillingSession) syncRelayInfo() {
	info := s.relayInfo
	info.FinalPreConsumedQuota = s.preConsumedQuota
	info.BillingSource = s.funding.Source()
	if team, ok := s.funding.(*TeamFunding); ok {
		info.TeamID = team.TeamID
	}

	if sub, ok := s.funding.(*SubscriptionFunding); ok {
		info.SubscriptionId = sub.subscriptionId
		info.SubscriptionPreConsumed = sub.preConsumed
		info.SubscriptionPostDelta = 0
		info.SubscriptionAmountTotal = sub.AmountTotal
		info.SubscriptionAmountUsedAfterPreConsume = sub.AmountUsedAfter + int64(s.extraReserved)
		info.SubscriptionPlanId = sub.PlanId
		info.SubscriptionPlanTitle = sub.PlanTitle
	} else {
		info.SubscriptionId = 0
		info.SubscriptionPreConsumed = 0
	}
}

// ---------------------------------------------------------------------------
// NewBillingSession 工厂 — 根据计费偏好创建会话并处理回退
// ---------------------------------------------------------------------------

// NewBillingSession 根据用户计费偏好创建 BillingSession，处理 subscription_first / wallet_first 的回退。
func NewBillingSession(c *gin.Context, relayInfo *relaycommon.RelayInfo, preConsumedQuota int) (*BillingSession, *types.NewAPIError) {
	if relayInfo == nil {
		return nil, types.NewError(fmt.Errorf("relayInfo is nil"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	if relayInfo.RequestId == "" {
		relayInfo.RequestId = common.GetUUID()
	}
	if relayInfo.TokenId > 0 {
		binding, err := model.AuthorizeTeamToken(relayInfo.TokenId)
		if err != nil {
			return nil, teamBillingError(err)
		}
		if binding != nil {
			return newTeamBillingSession(c, relayInfo, preConsumedQuota, binding)
		}
	}

	pref := common.NormalizeBillingPreference(relayInfo.UserSetting.BillingPreference)

	// 钱包路径需要先检查用户额度
	tryWallet := func() (*BillingSession, *types.NewAPIError) {
		userQuota, err := model.GetUserQuota(relayInfo.UserId, false)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		relayInfo.UserQuota = userQuota

		session := &BillingSession{
			relayInfo: relayInfo,
			funding:   NewWalletFunding(relayInfo.UserId, relayInfo.TokenId, relayInfo.RequestId, relayInfo.SubsiteBilling, relayInfo.IsPlayground),
			lang:      i18n.StatedLang(c),
		}
		if apiErr := session.preConsume(c, preConsumedQuota); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	trySubscription := func() (*BillingSession, *types.NewAPIError) {
		tokenID := relayInfo.TokenId
		if relayInfo.IsPlayground {
			tokenID = 0
		}
		subConsume := int64(preConsumedQuota)
		if subConsume <= 0 {
			subConsume = 1
		}
		session := &BillingSession{
			relayInfo: relayInfo,
			lang:      i18n.StatedLang(c),
			funding: &SubscriptionFunding{
				requestId: relayInfo.RequestId,
				userId:    relayInfo.UserId,
				modelName: relayInfo.GetBillingModelName(),
				groupName: relayInfo.UsingGroup,
				tokenId:   tokenID,
				amount:    subConsume,
			},
		}
		// 必须传 subConsume 而非 preConsumedQuota，保证 SubscriptionFunding.amount、
		// preConsume 参数和 FinalPreConsumedQuota 三者一致，避免订阅多扣费。
		if apiErr := session.preConsume(c, int(subConsume)); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}
	if relayInfo.SubsiteBilling != nil && relayInfo.SubsiteBilling.FundingSource == "bonus" {
		return tryWallet()
	}

	switch pref {
	case "subscription_only":
		return trySubscription()
	case "wallet_only":
		return tryWallet()
	case "wallet_first":
		session, err := tryWallet()
		if err != nil {
			if err.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
				return trySubscription()
			}
			return nil, err
		}
		return session, nil
	case "subscription_first":
		fallthrough
	default:
		hasSub, subCheckErr := model.HasActiveUserSubscriptionForGroup(relayInfo.UserId, relayInfo.UsingGroup)
		if subCheckErr != nil {
			return nil, types.NewError(subCheckErr, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if !hasSub {
			return tryWallet()
		}
		session, apiErr := trySubscription()
		if apiErr != nil {
			if apiErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
				// 仅当用户的活跃订阅允许钱包回退时才回退到钱包，否则返回订阅额度不足错误
				allowOverflow, overflowErr := model.UserActiveSubscriptionsAllowWalletOverflowForGroup(relayInfo.UserId, relayInfo.UsingGroup)
				if overflowErr != nil {
					return nil, types.NewError(overflowErr, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
				}
				if allowOverflow {
					return tryWallet()
				}
				return nil, apiErr
			}
			return nil, apiErr
		}
		return session, nil
	}
}

func newTeamBillingSession(c *gin.Context, info *relaycommon.RelayInfo, quota int, binding *model.TeamToken) (*BillingSession, *types.NewAPIError) {
	if binding.UserID != info.UserId || info.IsPlayground {
		return nil, teamBillingError(model.ErrTeamForbidden)
	}
	session := &BillingSession{relayInfo: info, funding: NewTeamFunding(binding.TeamID, binding.UserID, binding.TokenID, info.RequestId), lang: i18n.StatedLang(c)}
	session.funding.(*TeamFunding).SetPricingSnapshot(info.SubsiteBilling)
	if apiErr := session.preConsume(c, quota); apiErr != nil {
		return nil, apiErr
	}
	return session, nil
}

func teamBillingError(err error) *types.NewAPIError {
	if errors.Is(err, model.ErrTeamTokenQuota) {
		return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	if errors.Is(err, model.ErrTeamQuota) || errors.Is(err, model.ErrTeamForbidden) || errors.Is(err, model.ErrTeamConflict) || errors.Is(err, model.ErrTeamInput) {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
}
