package model

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type TeamUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	CacheTokens  int `json:"cache_tokens"`
}

// One reservation is also the single usage charge receipt. Settlement never
// writes a second charge ledger or derives cost from client-provided usage.
type TeamReservation struct {
	ID               int                     `json:"id"`
	TeamID           int                     `json:"team_id" gorm:"uniqueIndex:idx_team_request;index"`
	RequestID        string                  `json:"request_id" gorm:"type:varchar(128);uniqueIndex:idx_team_request"`
	UserID           int                     `json:"user_id" gorm:"index"`
	TokenID          int                     `json:"token_id" gorm:"index"`
	Status           string                  `json:"status" gorm:"type:varchar(20);index"`
	Reserved         int                     `json:"reserved" gorm:"type:bigint"`
	Actual           int                     `json:"actual" gorm:"type:bigint"`
	InputTokens      int                     `json:"input_tokens" gorm:"type:bigint"`
	OutputTokens     int                     `json:"output_tokens" gorm:"type:bigint"`
	CacheTokens      int                     `json:"cache_tokens" gorm:"type:bigint"`
	MemberGeneration int64                   `json:"member_generation" gorm:"bigint"`
	CreatedTime      int64                   `json:"created_time" gorm:"bigint;index"`
	CompletedTime    int64                   `json:"completed_time" gorm:"bigint;index"`
	SubsiteSnapshot  *SubsiteBillingSnapshot `json:"-" gorm:"serializer:json;type:text"`
}

func ReserveTeamQuota(teamID, userID, tokenID int, requestID string, target int) (*TeamReservation, error) {
	var record *TeamReservation
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		record, _, err = reserveTeamQuotaTx(tx, teamID, userID, tokenID, requestID, target)
		return err
	})
	return record, err
}

func reserveTeamQuotaTx(tx *gorm.DB, teamID, userID, tokenID int, requestID string, target int) (*TeamReservation, int, error) {
	if teamID <= 0 || userID <= 0 || tokenID <= 0 || strings.TrimSpace(requestID) == "" || len(requestID) > 128 || !teamQuotaValid(target) {
		return nil, 0, ErrTeamInput
	}
	var record TeamReservation
	oldReserved := 0
	err := func() error {
		team, member, err := lockedTeamMember(tx, teamID, userID, true)
		if err != nil {
			return err
		}
		var binding TeamToken
		if err := tx.Where("team_id = ? AND user_id = ? AND token_id = ? AND revoked = ?", teamID, userID, tokenID, false).First(&binding).Error; err != nil {
			return ErrTeamForbidden
		}
		findErr := tx.Where("team_id = ? AND request_id = ?", teamID, requestID).First(&record).Error
		if findErr == nil && (record.UserID != userID || record.TokenID != tokenID || record.Status != "reserved") {
			return ErrTeamConflict
		}
		if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}
		oldReserved = record.Reserved
		if record.ID != 0 && target <= record.Reserved {
			return nil
		}
		delta := target - record.Reserved
		if team.Quota < delta || member.QuotaLimit > 0 && (member.UsedQuota > member.QuotaLimit || member.ReservedQuota > member.QuotaLimit-member.UsedQuota || delta > member.QuotaLimit-member.UsedQuota-member.ReservedQuota) {
			return ErrTeamQuota
		}
		for _, budget := range []struct {
			limit int
			since int64
		}{{team.DailyLimit, common.GetTimestamp() - 86400}, {team.MonthlyLimit, common.GetTimestamp() - 30*86400}} {
			if budget.limit == 0 {
				continue
			}
			var records []TeamReservation
			if err := tx.Where("team_id = ? AND (status = ? OR (status = ? AND completed_time >= ?))", teamID, "reserved", "settled", budget.since).Find(&records).Error; err != nil {
				return err
			}
			remaining := budget.limit
			for _, prior := range records {
				used := prior.Actual
				if prior.Status == "reserved" {
					used = prior.Reserved
				}
				if used > remaining {
					return ErrTeamQuota
				}
				remaining -= used
			}
			if delta > remaining {
				return ErrTeamQuota
			}
		}
		if team.ReservedQuota > common.MaxWalletQuota-delta || member.ReservedQuota > common.MaxWalletQuota-delta {
			return ErrTeamQuota
		}
		team.Quota -= delta
		team.ReservedQuota += delta
		member.ReservedQuota += delta
		if err := tx.Model(team).Updates(map[string]any{"quota": team.Quota, "reserved_quota": team.ReservedQuota}).Error; err != nil {
			return err
		}
		if err := tx.Model(member).Update("reserved_quota", member.ReservedQuota).Error; err != nil {
			return err
		}
		if record.ID == 0 {
			record = TeamReservation{TeamID: teamID, RequestID: requestID, UserID: userID, TokenID: tokenID, Status: "reserved", MemberGeneration: member.QuotaGeneration, CreatedTime: common.GetTimestamp()}
		}
		record.Reserved = target
		return tx.Save(&record).Error
	}()
	return &record, oldReserved, err
}

func SettleTeamQuota(teamID, userID, tokenID int, requestID string, actual int, usage TeamUsage, snapshots ...*SubsiteBillingSnapshot) error {
	if !teamQuotaValid(actual) || usage.InputTokens < 0 || usage.OutputTokens < 0 || usage.CacheTokens < 0 {
		return ErrTeamInput
	}
	return finishTeamQuota(teamID, userID, tokenID, requestID, actual, usage, false, snapshots...)
}

func RefundTeamQuota(teamID, userID, tokenID int, requestID string, snapshots ...*SubsiteBillingSnapshot) error {
	return finishTeamQuota(teamID, userID, tokenID, requestID, 0, TeamUsage{}, true, snapshots...)
}

// ReleaseTeamReservation rolls back only an unsent increment when the existing
// billing session could not reserve the corresponding token quota.
func ReleaseTeamReservation(teamID, userID, tokenID int, requestID string, amount int) error {
	if !teamQuotaValid(amount) {
		return ErrTeamInput
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var team Team
		if err := lockForUpdate(tx).First(&team, teamID).Error; err != nil {
			return err
		}
		var record TeamReservation
		if err := tx.Where("team_id = ? AND request_id = ?", teamID, requestID).First(&record).Error; err != nil {
			return err
		}
		if record.UserID != userID || record.TokenID != tokenID || record.Status != "reserved" || record.Reserved < amount {
			return ErrTeamConflict
		}
		var member TeamMember
		if err := tx.Where("team_id = ? AND user_id = ?", teamID, userID).First(&member).Error; err != nil {
			return err
		}
		if member.ReservedQuota < amount || team.ReservedQuota < amount || team.Quota > common.MaxWalletQuota-amount {
			return ErrTeamQuota
		}
		if err := tx.Model(&team).Updates(map[string]any{"quota": team.Quota + amount, "reserved_quota": team.ReservedQuota - amount}).Error; err != nil {
			return err
		}
		if err := tx.Model(&member).Update("reserved_quota", member.ReservedQuota-amount).Error; err != nil {
			return err
		}
		return tx.Model(&record).Update("reserved", record.Reserved-amount).Error
	})
}

func finishTeamQuota(teamID, userID, tokenID int, requestID string, actual int, usage TeamUsage, refund bool, snapshots ...*SubsiteBillingSnapshot) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		_, err := finishTeamQuotaTx(tx, teamID, userID, tokenID, requestID, actual, usage, refund, snapshots...)
		return err
	})
}

// finishTeamQuotaTx keeps task and token terminal state in the caller's same
// transaction. Replay reports an already matching terminal receipt, so callers
// can skip their associated token delta as well.
func finishTeamQuotaTx(tx *gorm.DB, teamID, userID, tokenID int, requestID string, actual int, usage TeamUsage, refund bool, snapshots ...*SubsiteBillingSnapshot) (bool, error) {
	if !teamQuotaValid(actual) || usage.InputTokens < 0 || usage.OutputTokens < 0 || usage.CacheTokens < 0 || refund && (actual != 0 || usage != (TeamUsage{})) || len(snapshots) > 1 {
		return false, ErrTeamInput
	}
	replay := false
	err := func() error {
		var team Team
		if err := lockForUpdate(tx).First(&team, teamID).Error; err != nil {
			return err
		}
		var record TeamReservation
		if err := lockForUpdate(tx).Where("team_id = ? AND request_id = ?", teamID, requestID).First(&record).Error; err != nil {
			return err
		}
		if record.UserID != userID || record.TokenID != tokenID {
			return ErrTeamForbidden
		}
		if len(snapshots) == 1 {
			snapshot := snapshots[0]
			if snapshot != nil && (snapshot.UserID != userID || snapshot.SiteID != team.SubsiteID || snapshot.FundingSource != "team") {
				return ErrTeamForbidden
			}
			if record.Status == "reserved" {
				if snapshot != nil {
					frozen := *snapshot
					record.SubsiteSnapshot = &frozen
				}
			} else if snapshot == nil && record.SubsiteSnapshot != nil || snapshot != nil && (record.SubsiteSnapshot == nil || *record.SubsiteSnapshot != *snapshot) {
				return ErrTeamConflict
			}
		}
		status := "settled"
		if refund {
			status = "refunded"
		}
		if record.Status != "reserved" {
			if record.Status == status && record.Actual == actual && (refund || record.InputTokens == usage.InputTokens && record.OutputTokens == usage.OutputTokens && record.CacheTokens == usage.CacheTokens) {
				replay = true
				return nil
			}
			return ErrTeamConflict
		}
		var member TeamMember
		if err := lockForUpdate(tx).Where("team_id = ? AND user_id = ?", teamID, userID).First(&member).Error; err != nil {
			return err
		}
		// An actual upstream charge may exceed the estimate. Record that charge
		// as debt; new admissions still require a sufficient spendable wallet.
		delta := actual - record.Reserved
		if team.ReservedQuota < record.Reserved || member.ReservedQuota < record.Reserved || team.Quota < -common.MaxWalletQuota+max(delta, 0) || team.UsedQuota > common.MaxWalletQuota-actual || member.UsedQuota > common.MaxWalletQuota-actual {
			return ErrTeamQuota
		}
		team.Quota -= delta
		team.ReservedQuota -= record.Reserved
		team.UsedQuota += actual
		member.ReservedQuota -= record.Reserved
		// Resetting a member budget during an active request begins a new
		// generation; already admitted requests retain their original budget.
		if record.MemberGeneration == member.QuotaGeneration {
			member.UsedQuota += actual
		}
		if err := tx.Model(&team).Updates(map[string]any{"quota": team.Quota, "reserved_quota": team.ReservedQuota, "used_quota": team.UsedQuota}).Error; err != nil {
			return err
		}
		if err := tx.Model(&member).Updates(map[string]any{"reserved_quota": member.ReservedQuota, "used_quota": member.UsedQuota}).Error; err != nil {
			return err
		}
		record.Actual, record.Status, record.InputTokens, record.OutputTokens, record.CacheTokens, record.CompletedTime = actual, status, usage.InputTokens, usage.OutputTokens, usage.CacheTokens, common.GetTimestamp()
		if _, err := SettleSubsiteBilledCommissionTx(tx, record.SubsiteSnapshot, fmt.Sprintf("team:%d:%d", teamID, record.ID), actual); err != nil {
			return err
		}
		return tx.Save(&record).Error
	}()
	return replay, err
}

type TeamUsageSummary struct {
	Requests     int `json:"requests"`
	Quota        int `json:"quota"`
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	CacheTokens  int `json:"cache_tokens"`
}

func GetTeamUsage(teamID, actorID int, start, end int64, offset, limit int) ([]TeamReservation, *TeamUsageSummary, error) {
	if start < 0 || end < start || end-start > 366*86400 {
		return nil, nil, ErrTeamInput
	}
	var records []TeamReservation
	summary := TeamUsageSummary{}
	err := DB.Transaction(func(tx *gorm.DB) error {
		_, member, err := lockedTeamMember(tx, teamID, actorID, false)
		if err != nil {
			return err
		}
		query := tx.Where("team_id = ? AND status = ? AND completed_time >= ? AND completed_time <= ?", teamID, "settled", start, end)
		if member.Role == TeamRoleMember {
			query = query.Where("user_id = ?", actorID)
		}
		if err := query.Find(&records).Error; err != nil {
			return err
		}
		for _, record := range records {
			summary.Requests++
			summary.Quota += record.Actual
			summary.InputTokens += record.InputTokens
			summary.OutputTokens += record.OutputTokens
			summary.CacheTokens += record.CacheTokens
		}
		return query.Order("id DESC").Offset(max(offset, 0)).Limit(min(max(limit, 1), 100)).Find(&records).Error
	})
	return records, &summary, err
}
