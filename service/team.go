package service

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// TeamTokenGrant keeps personal Token routing and quota semantics. Team scope
// changes only the funding wallet and adds current membership checks.
type TeamTokenGrant struct {
	Name               string                     `json:"name"`
	Status             int                        `json:"status"`
	ExpiredTime        int64                      `json:"expired_time"`
	RemainQuota        int                        `json:"remain_quota"`
	UnlimitedQuota     bool                       `json:"unlimited_quota"`
	Group              string                     `json:"group"`
	AutoGroups         []string                   `json:"auto_groups"`
	CrossGroupRetry    bool                       `json:"cross_group_retry"`
	ModelLimitsEnabled bool                       `json:"model_limits_enabled"`
	ModelLimits        string                     `json:"model_limits"`
	AllowIPs           *string                    `json:"allow_ips"`
	Admission          model.TokenAdmissionPolicy `json:"admission"`
}

func TeamTokenFromGrant(actorID int, grant TeamTokenGrant) (*model.Token, error) {
	if err := model.NormalizeTokenAdmissionPolicy(&grant.Admission); err != nil {
		return nil, err
	}
	group, err := model.GetUserGroup(actorID, false)
	if err != nil {
		return nil, err
	}
	if grant.Group != "" && grant.Group != "auto" && !IsUserSelectableGroup(group, grant.Group) {
		return nil, model.ErrTeamForbidden
	}
	for _, candidate := range grant.AutoGroups {
		if !IsUserSelectableGroup(group, candidate) {
			return nil, model.ErrTeamForbidden
		}
	}
	if grant.Group != "auto" && (len(grant.AutoGroups) != 0 || grant.CrossGroupRetry) {
		return nil, model.ErrTeamInput
	}
	token := &model.Token{Name: strings.TrimSpace(grant.Name), Status: grant.Status, ExpiredTime: grant.ExpiredTime, RemainQuota: grant.RemainQuota, UnlimitedQuota: grant.UnlimitedQuota, Group: grant.Group, CrossGroupRetry: grant.CrossGroupRetry, ModelLimitsEnabled: grant.ModelLimitsEnabled, ModelLimits: grant.ModelLimits, AllowIps: grant.AllowIPs}
	token.Admission = grant.Admission
	if token.Status == 0 {
		token.Status = common.TokenStatusEnabled
	}
	if err := token.SetAutoGroups(grant.AutoGroups); err != nil {
		return nil, err
	}
	return token, nil
}
