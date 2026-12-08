package controller

import (
	"crypto/rand"
	"encoding/hex"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func GetSubsiteUserBonus(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	site := managedSubsite(c)
	if _, err := model.GetSubsiteUserAccess(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), id); err != nil {
		subsiteResult(c, nil, err)
		return
	}
	wallet, err := model.GetSubsiteBonusWallet(c.Request.Context(), site.ID, id)
	if err != nil {
		subsiteResult(c, nil, err)
		return
	}
	var ledger []model.SubsiteBonusLedger
	page := subsitePageQuery(c)
	err = model.DB.Where("subsite_id = ? AND user_id = ?", site.ID, id).Order("id desc").Offset(page.GetStartIdx()).Limit(page.GetPageSize()).Find(&ledger).Error
	subsiteResult(c, gin.H{"wallet": wallet, "items": ledger}, err)
}

func ClawbackSubsiteUserBonus(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	var input struct {
		Quota     int    `json:"quota"`
		Reference string `json:"reference"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	site := managedSubsite(c)
	if !requireSubsiteProof(c, site.ID, "bonus_clawback", id, 0, input) {
		return
	}
	replay, err := model.ClawbackSubsiteBonus(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), id, input.Quota, input.Reference)
	subsiteResult(c, gin.H{"idempotent_replay": replay}, err)
}

func GetSubsiteWallet(c *gin.Context) {
	site := managedSubsite(c)
	var wallet model.SubsiteWallet
	err := model.DB.WithContext(c.Request.Context()).First(&wallet, site.ID).Error
	subsiteResult(c, wallet, err)
}

func ListSubsiteCommission(c *gin.Context) {
	var rows []model.SubsiteCommissionLedger
	page := subsitePageQuery(c)
	err := model.DB.Where("subsite_id = ?", managedSubsite(c).ID).Order("id desc").Offset(page.GetStartIdx()).Limit(min(page.GetPageSize(), 100)).Find(&rows).Error
	subsiteResult(c, rows, err)
}
func ListSubsiteTransfers(c *gin.Context) {
	var rows []model.SubsiteFundTransfer
	page := subsitePageQuery(c)
	err := model.DB.Where("subsite_id = ?", managedSubsite(c).ID).Order("id desc").Offset(page.GetStartIdx()).Limit(min(page.GetPageSize(), 100)).Find(&rows).Error
	subsiteResult(c, rows, err)
}

func TransferSubsiteFunds(c *gin.Context) {
	var input struct {
		UserID    int    `json:"user_id"`
		Quota     int    `json:"quota"`
		Reference string `json:"reference"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	site := managedSubsite(c)
	if !requireSubsiteProof(c, site.ID, "transfer", input.UserID, 0, input) {
		return
	}
	row, replay, err := model.TransferSubsiteFunds(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), input.UserID, input.Quota, input.Reference)
	subsiteResult(c, gin.H{"entry": row, "idempotent_replay": replay}, err)
}

func TransferSubsiteCommission(c *gin.Context) {
	var input struct {
		Quota     int    `json:"quota"`
		Reference string `json:"reference"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	site := managedSubsite(c)
	if !requireSubsiteProof(c, site.ID, "commission", 0, 0, input) {
		return
	}
	row, replay, err := model.TransferSubsiteCommission(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), input.Quota, input.Reference)
	subsiteResult(c, gin.H{"entry": row, "idempotent_replay": replay}, err)
}

func ListSubsiteRedeemCodes(c *gin.Context) {
	var rows []model.SubsiteRedeemCode
	page := subsitePageQuery(c)
	err := model.DB.Where("subsite_id = ?", managedSubsite(c).ID).Order("id desc").Offset(page.GetStartIdx()).Limit(min(page.GetPageSize(), 100)).Find(&rows).Error
	subsiteResult(c, rows, err)
}

func IssueSubsiteRedeemCodes(c *gin.Context) {
	var input struct {
		Kind      string    `json:"kind"`
		Quota     int       `json:"quota"`
		Count     int       `json:"count"`
		ExpiresAt time.Time `json:"expires_at"`
		Reference string    `json:"reference"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	site := managedSubsite(c)
	if input.Kind == "" {
		input.Kind = "balance"
	}
	if input.Kind != "balance" && input.Kind != "bonus" {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	if input.Count < 1 || input.Count > 100 {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	if !requireSubsiteProof(c, site.ID, "redeem_issue", 0, 0, input) {
		return
	}
	codes := make([]string, input.Count)
	for i := range codes {
		buf := make([]byte, 24)
		if _, err := rand.Read(buf); err != nil {
			subsiteResult(c, nil, err)
			return
		}
		codes[i] = "mrc_" + hex.EncodeToString(buf)
	}
	issue := model.IssueSubsiteRedeemCodes
	if input.Kind == "bonus" {
		issue = model.IssueSubsiteBonusCodes
	}
	rows, replay, err := issue(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), input.Quota, input.ExpiresAt, input.Reference, codes)
	if replay || err != nil {
		codes = nil
	}
	subsiteResult(c, gin.H{"items": rows, "codes": codes, "idempotent_replay": replay}, err)
}

func RevokeSubsiteRedeemCode(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	site := managedSubsite(c)
	if !requireSubsiteProof(c, site.ID, "redeem_revoke", id, 0, struct{}{}) {
		return
	}
	quota, replay, err := model.RevokeSubsiteRedeemCode(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), id)
	subsiteResult(c, gin.H{"quota": quota, "idempotent_replay": replay}, err)
}

func RedeemSubsiteCode(c *gin.Context) {
	tenant, ok := service.SubsiteTenantFromContext(c.Request.Context())
	if !ok {
		subsiteResult(c, nil, model.ErrSubsiteForbidden)
		return
	}
	var input struct {
		Code string `json:"code"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	quota, kind, replay, err := model.RedeemSubsiteCodeWithKind(c.Request.Context(), tenant.ID, c.GetInt("id"), input.Code)
	subsiteResult(c, gin.H{"quota": quota, "kind": kind, "idempotent_replay": replay}, err)
}
