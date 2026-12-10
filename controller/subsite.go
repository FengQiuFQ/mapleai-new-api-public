package controller

import (
	"errors"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// RegisterSubsiteRoutes is mounted under the existing UserAuth /api group.
// Owner consoles always run on the main site, with an interactive session.
func GetMySubsite(c *gin.Context) {
	site, err := model.GetSubsiteByOwner(c.GetInt("subsite_actor_id"))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		subsiteResult(c, nil, nil)
		return
	}
	if err != nil {
		subsiteResult(c, nil, err)
		return
	}
	site.Fulfillment, err = model.GetSubsiteFulfillment(c.Request.Context(), site.ID)
	if err != nil {
		subsiteResult(c, nil, err)
		return
	}
	subsiteResult(c, model.CleanSubsitePublic(*site), nil)
}

func GetSubsitePublicContext(c *gin.Context) {
	tenant, ok := service.SubsiteTenantFromContext(c.Request.Context())
	if !ok {
		common.ApiSuccess(c, nil)
		return
	}
	common.ApiSuccess(c, tenant)
}

func GetMySubsiteApplication(c *gin.Context) {
	var application model.SubsiteApplication
	err := model.DB.WithContext(c.Request.Context()).Where("user_id = ?", c.GetInt("subsite_actor_id")).First(&application).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		subsiteResult(c, nil, nil)
		return
	}
	if err == nil {
		err = model.AttachSubsiteApplicationFulfillment(c.Request.Context(), &application)
	}
	subsiteResult(c, application, err)
}

func SubmitSubsiteApplication(c *gin.Context) {
	var input struct {
		SiteName         string `json:"site_name"`
		Reason           string `json:"reason"`
		PolicyRevision   *int64 `json:"policy_revision"`
		ExpectedFeeQuota *int   `json:"expected_fee_quota"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	brand, err := service.NormalizeSubsiteBrand(model.Subsite{SiteName: input.SiteName})
	if err != nil || strings.TrimSpace(input.Reason) == "" || input.PolicyRevision == nil || input.ExpectedFeeQuota == nil {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	row, err := model.SubmitSubsiteApplication(c.Request.Context(), c.GetInt("subsite_actor_id"), brand.SiteName, input.Reason, *input.PolicyRevision, *input.ExpectedFeeQuota)
	if err == nil && row.Status == "approved" {
		service.WakeSubsiteFulfillment()
	}
	subsiteResult(c, row, err)
}

func GetMySubsiteApplicationStatus(c *gin.Context) {
	row, err := model.GetSubsiteApplicationStatus(c.Request.Context(), c.GetInt("subsite_actor_id"))
	subsiteResult(c, row, err)
}

func GetSubsiteApplicationPolicy(c *gin.Context) {
	row, err := model.GetSubsiteApplicationPolicy(c.Request.Context())
	subsiteResult(c, row, err)
}

func UpdateSubsiteApplicationPolicy(c *gin.Context) {
	var input struct {
		SelfApplyEnabled         *bool                           `json:"self_apply_enabled"`
		AutoApprove              *bool                           `json:"auto_approve"`
		MinTotalRecharged        *float64                        `json:"min_total_recharged"`
		BalanceFee               *float64                        `json:"balance_fee"`
		Revision                 int64                           `json:"revision"`
		AutoProvisionEnabled     *bool                           `json:"auto_provision_enabled"`
		ManagedDomainSuffix      *string                         `json:"managed_domain_suffix"`
		DefaultGroupAutoSyncRule *model.SubsiteGroupAutoSyncRule `json:"default_group_auto_sync_rule"`
		OpeningEmailEnabled      *bool                           `json:"opening_email_enabled"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	if input.SelfApplyEnabled == nil || input.AutoApprove == nil || input.MinTotalRecharged == nil || input.BalanceFee == nil || input.Revision < 1 {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	if !requireSubsiteProof(c, 0, "policy", 0, input.Revision, input) {
		return
	}
	policy, err := model.GetSubsiteApplicationPolicy(c.Request.Context())
	if err != nil {
		subsiteResult(c, nil, err)
		return
	}
	policy.SelfApplyEnabled, policy.AutoApprove, policy.MinTotalRecharged, policy.BalanceFee, policy.Revision = *input.SelfApplyEnabled, *input.AutoApprove, *input.MinTotalRecharged, *input.BalanceFee, input.Revision
	if input.AutoProvisionEnabled != nil {
		policy.AutoProvisionEnabled = *input.AutoProvisionEnabled
	}
	if input.ManagedDomainSuffix != nil {
		policy.ManagedDomainSuffix = *input.ManagedDomainSuffix
	}
	if input.DefaultGroupAutoSyncRule != nil {
		policy.DefaultGroupAutoSyncRule = *input.DefaultGroupAutoSyncRule
	}
	if input.OpeningEmailEnabled != nil {
		policy.OpeningEmailEnabled = *input.OpeningEmailEnabled
	}
	row, err := model.UpdateSubsiteApplicationPolicy(c.Request.Context(), c.GetInt("subsite_actor_id"), policy)
	subsiteResult(c, row, err)
}

func GetSubsiteOverview(c *gin.Context) {
	site := managedSubsite(c)
	var users int64
	err := model.DB.WithContext(c.Request.Context()).Model(&model.User{}).Where("subsite_id = ?", site.ID).Count(&users).Error
	if err == nil {
		site.Fulfillment, err = model.GetSubsiteFulfillment(c.Request.Context(), site.ID)
	}
	subsiteResult(c, gin.H{"subsite": model.CleanSubsitePublic(*site), "total_users": users, "fulfillment": site.Fulfillment}, err)
}

func GetSubsiteBrand(c *gin.Context) {
	subsiteResult(c, model.CleanSubsitePublic(*managedSubsite(c)), nil)
}

func UpdateSubsiteBrand(c *gin.Context) {
	var input model.Subsite
	if !subsiteBind(c, &input) {
		return
	}
	input, err := service.NormalizeSubsiteBrand(input)
	if err != nil {
		subsiteResult(c, nil, err)
		return
	}
	row, err := model.UpdateSubsiteBrand(c.Request.Context(), managedSubsite(c).ID, c.GetInt("subsite_actor_id"), input.Revision, input)
	if err != nil {
		subsiteResult(c, nil, err)
		return
	}
	subsiteResult(c, model.CleanSubsitePublic(*row), nil)
}

func ListSubsiteDomains(c *gin.Context) {
	var rows []model.SubsiteDomain
	err := model.DB.WithContext(c.Request.Context()).Where("subsite_id = ?", managedSubsite(c).ID).Order("id").Find(&rows).Error
	subsiteResult(c, gin.H{"items": rows, "txt_prefix": service.SubsiteDNSVerifyTXTPrefix, "cname_target": os.Getenv("SUBSITE_CNAME_TARGET")}, err)
}

func AddSubsiteDomain(c *gin.Context) {
	var input struct {
		Domain  string `json:"domain"`
		Primary bool   `json:"primary"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	row, err := service.AddSubsiteDomain(c.Request.Context(), managedSubsite(c).ID, c.GetInt("subsite_actor_id"), input.Domain, input.Primary)
	subsiteResult(c, row, err)
}

func VerifySubsiteDomainDNS(c *gin.Context)  { subsiteVerifyDomain(c, "dns") }
func CheckSubsiteDomainCNAME(c *gin.Context) { subsiteVerifyDomain(c, "cname") }
func CheckSubsiteDomainHTTPS(c *gin.Context) { subsiteVerifyDomain(c, "https") }

func subsiteVerifyDomain(c *gin.Context, kind string) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	site := managedSubsite(c)
	row, err := model.GetSubsiteDomain(c.Request.Context(), site.ID, id)
	if err != nil {
		subsiteResult(c, nil, err)
		return
	}
	var verified bool
	switch kind {
	case "dns":
		verified, err = service.VerifySubsiteDomainDNS(c.Request.Context(), nil, row.Domain, row.VerifyToken)
	case "cname":
		verified, err = service.CheckSubsiteDomainCNAME(c.Request.Context(), nil, row.Domain, os.Getenv("SUBSITE_CNAME_TARGET"))
	case "https":
		if row.DNSVerifiedAt == nil || row.CNAMEVerifiedAt == nil {
			subsiteResult(c, nil, model.ErrSubsiteDomainUnverified)
			return
		}
		err = service.CheckSubsiteDomainHTTPS(c.Request.Context(), nil, row.Domain)
		verified = err == nil
	}
	if !verified || err != nil {
		if saveErr := model.InvalidateSubsiteDomainProof(c.Request.Context(), site.ID, row.ID, row.VerifyToken, kind); saveErr != nil {
			subsiteResult(c, nil, saveErr)
			return
		}
		subsiteResult(c, nil, model.ErrSubsiteDomainUnverified)
		return
	}
	updated, err := model.SaveSubsiteDomainProof(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), *row, kind == "dns", kind == "cname", kind == "https")
	subsiteResult(c, updated, err)
}

func DeleteSubsiteDomain(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	site := managedSubsite(c)
	if !requireSubsiteProof(c, site.ID, "domain_delete", id, 0, struct{}{}) {
		return
	}
	subsiteResult(c, true, model.DeleteSubsiteDomain(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), id))
}

func ListSubsiteGroups(c *gin.Context) {
	rows, err := model.ListSubsiteGroups(c.Request.Context(), managedSubsite(c).ID)
	subsiteResult(c, gin.H{"revision": managedSubsite(c).Revision, "items": rows}, err)
}

func ListSubsiteAssignableGroups(c *gin.Context) {
	var rows []model.SubsiteDistribution
	err := model.DB.WithContext(c.Request.Context()).Where("enabled = ?", true).Order("route").Find(&rows).Error
	subsiteResult(c, rows, err)
}

func UpdateSubsiteGroups(c *gin.Context) {
	var input struct {
		Revision int64                      `json:"revision"`
		Items    []model.SubsiteGroupConfig `json:"items"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	for _, row := range input.Items {
		if len([]rune(row.DisplayName)) == 0 || len([]rune(row.DisplayName)) > 80 || len([]rune(row.Description)) > 500 {
			subsiteResult(c, nil, model.ErrSubsiteInvalid)
			return
		}
		if _, leaks := service.MapleDetectLeak([]byte(row.DisplayName+row.Description), false); leaks {
			subsiteResult(c, nil, model.ErrSubsiteInvalid)
			return
		}
	}
	subsiteResult(c, true, model.UpdateSubsiteGroups(c.Request.Context(), managedSubsite(c).ID, c.GetInt("subsite_actor_id"), input.Revision, input.Items))
}

func UpdateSubsiteAutoSync(c *gin.Context) {
	var input struct {
		model.SubsiteGroupAutoSyncRule
		Revision      int64 `json:"revision"`
		ApplyExisting bool  `json:"apply_existing"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	site := managedSubsite(c)
	if !requireSubsiteProof(c, site.ID, "autosync", 0, input.Revision, input) {
		return
	}
	count, err := model.UpdateSubsiteAutoSyncRule(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), input.Revision, input.SubsiteGroupAutoSyncRule, input.ApplyExisting)
	subsiteResult(c, gin.H{"synced_count": count}, err)
}

func ListSubsiteUsers(c *gin.Context) {
	page := subsitePageQuery(c)
	rows, total, err := model.ListSubsiteUsers(c.Request.Context(), managedSubsite(c).ID, page.GetStartIdx(), page.GetPageSize())
	subsiteResult(c, gin.H{"items": rows, "total": total}, err)
}

func UpdateSubsiteUserStatus(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	var input struct {
		Status int `json:"status"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	site := managedSubsite(c)
	if !requireSubsiteProof(c, site.ID, "user_status", id, 0, input) {
		return
	}
	subsiteResult(c, true, model.SetSubsiteUserStatus(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), id, input.Status))
}

func UpdateSubsiteUserPolicy(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	var input struct {
		Routes          []string `json:"routes"`
		Restrict        bool     `json:"restrict"`
		BalanceDisabled bool     `json:"balance_disabled"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	site := managedSubsite(c)
	if !requireSubsiteProof(c, site.ID, "user_policy", id, 0, input) {
		return
	}
	subsiteResult(c, true, model.SetSubsiteUserPolicy(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), id, input.Routes, input.Restrict, input.BalanceDisabled))
}

func GetSubsiteUserAccess(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	data, err := model.GetSubsiteUserAccess(c.Request.Context(), managedSubsite(c).ID, c.GetInt("subsite_actor_id"), id)
	subsiteResult(c, data, err)
}

func UpdateSubsiteUserRate(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	var input struct {
		Route string   `json:"route"`
		Rate  *float64 `json:"rate"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	site := managedSubsite(c)
	if !requireSubsiteProof(c, site.ID, "user_rate", id, 0, input) {
		return
	}
	subsiteResult(c, true, model.SetSubsiteUserGroupRate(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), id, input.Route, input.Rate))
}

func ListSubsiteAudit(c *gin.Context) {
	var rows []model.SubsiteAuditLog
	page := subsitePageQuery(c)
	err := model.DB.WithContext(c.Request.Context()).Where("subsite_id = ?", managedSubsite(c).ID).Order("id desc").Offset(page.GetStartIdx()).Limit(min(page.GetPageSize(), 100)).Find(&rows).Error
	subsiteResult(c, rows, err)
}

func ListAdminSubsites(c *gin.Context) {
	var rows []model.Subsite
	page := subsitePageQuery(c)
	err := model.DB.WithContext(c.Request.Context()).Order("id desc").Offset(page.GetStartIdx()).Limit(min(page.GetPageSize(), 100)).Find(&rows).Error
	for i := range rows {
		if err != nil {
			break
		}
		rows[i].Fulfillment, err = model.GetSubsiteFulfillment(c.Request.Context(), rows[i].ID)
	}
	subsiteResult(c, rows, err)
}

func ListAdminSubsiteDomains(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	var rows []model.SubsiteDomain
	err := model.DB.WithContext(c.Request.Context()).Where("subsite_id = ?", id).Order("id").Find(&rows).Error
	subsiteResult(c, rows, err)
}

func CreateAdminSubsite(c *gin.Context) {
	var input struct {
		OwnerUserID int    `json:"owner_user_id"`
		SiteName    string `json:"site_name"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	brand, err := service.NormalizeSubsiteBrand(model.Subsite{SiteName: input.SiteName})
	if err != nil {
		subsiteResult(c, nil, err)
		return
	}
	if !requireSubsiteProof(c, 0, "create", input.OwnerUserID, 0, input) {
		return
	}
	row, err := model.CreateSubsite(c.Request.Context(), c.GetInt("subsite_actor_id"), input.OwnerUserID, brand.SiteName)
	if err == nil {
		service.WakeSubsiteFulfillment()
		row.Fulfillment, err = model.GetSubsiteFulfillment(c.Request.Context(), row.ID)
	}
	subsiteResult(c, row, err)
}

func ListSubsiteApplications(c *gin.Context) {
	var rows []model.SubsiteApplication
	page := subsitePageQuery(c)
	err := model.DB.WithContext(c.Request.Context()).Order("id desc").Offset(page.GetStartIdx()).Limit(min(page.GetPageSize(), 100)).Find(&rows).Error
	for i := range rows {
		if err != nil {
			break
		}
		err = model.AttachSubsiteApplicationFulfillment(c.Request.Context(), &rows[i])
	}
	subsiteResult(c, rows, err)
}

func RetrySubsiteFulfillment(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	var input struct {
		Revision int64  `json:"revision"`
		Target   string `json:"target"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	if input.Revision < 1 || input.Target != "domain" && input.Target != "email" {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	if !requireSubsiteProof(c, id, "fulfillment_retry", 0, input.Revision, input) {
		return
	}
	if err := model.RetrySubsiteFulfillment(c.Request.Context(), id, c.GetInt("subsite_actor_id"), input.Revision, input.Target); err != nil {
		subsiteResult(c, nil, err)
		return
	}
	service.WakeSubsiteFulfillment()
	row, err := model.GetSubsiteFulfillment(c.Request.Context(), id)
	subsiteResult(c, row, err)
}

func ReviewSubsiteApplication(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	var input struct {
		Approve bool   `json:"approve"`
		Note    string `json:"note"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	if len(input.Note) > 500 {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	if !requireSubsiteProof(c, 0, "review", id, 0, input) {
		return
	}
	row, err := model.ReviewSubsiteApplication(c.Request.Context(), c.GetInt("subsite_actor_id"), id, input.Approve, input.Note)
	if err == nil && input.Approve {
		service.WakeSubsiteFulfillment()
		row.Fulfillment, err = model.GetSubsiteFulfillment(c.Request.Context(), row.ID)
	}
	subsiteResult(c, row, err)
}

func UpdateSubsiteLifecycle(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	var input struct {
		Revision int64  `json:"revision"`
		Status   string `json:"status"`
		Reason   string `json:"reason"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	if len(input.Reason) > 500 {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	if !requireSubsiteProof(c, id, "lifecycle", 0, input.Revision, input) {
		return
	}
	row, err := model.SetSubsiteLifecycle(c.Request.Context(), id, c.GetInt("subsite_actor_id"), input.Revision, input.Status, input.Reason)
	subsiteResult(c, row, err)
}

func UpdateAdminSubsitePolicy(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	var input model.Subsite
	if !subsiteBind(c, &input) {
		return
	}
	if len(input.AdminNote) > 500 {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	if !requireSubsiteProof(c, id, "policy", 0, input.Revision, input) {
		return
	}
	row, err := model.UpdateSubsitePolicy(c.Request.Context(), id, c.GetInt("subsite_actor_id"), input)
	subsiteResult(c, row, err)
}

func ListSubsiteDistribution(c *gin.Context) {
	var rows []model.SubsiteDistribution
	err := model.DB.WithContext(c.Request.Context()).Order("route").Find(&rows).Error
	subsiteResult(c, rows, err)
}

func UpdateSubsiteDistribution(c *gin.Context) {
	var input model.SubsiteDistribution
	if !subsiteBind(c, &input) {
		return
	}
	if !ratio_setting.ContainsGroupRatio(input.Route) {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	if !requireSubsiteProof(c, 0, "distribution", 0, 0, input) {
		return
	}
	subsiteResult(c, true, model.UpdateSubsiteDistribution(c.Request.Context(), c.GetInt("subsite_actor_id"), input))
}

func UpdateSubsiteDomainStatus(c *gin.Context) {
	id := subsiteID(c, "id")
	domainID := subsiteID(c, "domain_id")
	if id == 0 || domainID == 0 {
		return
	}
	var input struct {
		Active bool `json:"active"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	if !requireSubsiteProof(c, id, "domain_status", domainID, 0, input) {
		return
	}
	subsiteResult(c, true, model.SetSubsiteDomainStatus(c.Request.Context(), id, c.GetInt("subsite_actor_id"), domainID, input.Active))
}
