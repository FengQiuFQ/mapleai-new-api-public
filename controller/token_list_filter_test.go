package controller

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestTokenListFilterMatchesBeforePaginationAndScopesOwner(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	rows := []model.Token{
		{Id: 1, UserId: 10, Name: "direct", Group: "vip", Status: 1, UnlimitedQuota: true},
		{Id: 2, UserId: 10, Name: "secondary", Group: "auto", AutoGroups: `["default","vip"]`, Status: 1, UnlimitedQuota: true},
		{Id: 3, UserId: 10, Name: "global", Group: "auto", Status: 1, UnlimitedQuota: true},
		{Id: 4, UserId: 10, Name: "not-member", Group: "auto", AutoGroups: `["default"]`, Status: 1, UnlimitedQuota: true},
		{Id: 5, UserId: 20, Name: "another-owner", Group: "vip", Status: 1, UnlimitedQuota: true},
		{Id: 6, UserId: 10, Name: "empty-group", Group: "", Status: 1, UnlimitedQuota: true},
	}
	for i := range rows {
		rows[i].Key = fmt.Sprintf("filter-key-%d", i)
		require.NoError(t, db.Create(&rows[i]).Error)
	}
	group := "vip"
	filter := model.TokenListFilter{Group: &group, InheritedAutoGroups: []string{"default", "vip"}, Now: 100}
	for page, want := range []string{"global", "secondary", "direct"} {
		items, total, err := model.SearchUserTokens(10, "", "", page, 1, filter)
		require.NoError(t, err)
		require.EqualValues(t, 3, total)
		require.Len(t, items, 1)
		require.Equal(t, want, items[0].Name)
	}
	group = ""
	items, total, err := model.SearchUserTokens(10, "", "", 0, 10, filter)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "empty-group", items[0].Name)
}

func TestTokenListFilterTreatsGroupNamesAsLiteralJSONValues(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	group := `special_%!"group`
	encoded := &model.Token{UserId: 10, Name: "literal", Key: "literal-key", Group: "auto", Status: 1, UnlimitedQuota: true}
	require.NoError(t, encoded.SetAutoGroups([]string{group}))
	require.NoError(t, db.Create(encoded).Error)
	require.NoError(t, db.Create(&model.Token{UserId: 10, Name: "substring", Key: "substring-key", Group: "auto", AutoGroups: `["not-special-XXgroup"]`, Status: 1, UnlimitedQuota: true}).Error)
	items, total, err := model.SearchUserTokens(10, "", "", 0, 10, model.TokenListFilter{Group: &group})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "literal", items[0].Name)
}

func TestTokenListFilterUsesEffectiveExpiryAndQuotaState(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	for i, row := range []model.Token{
		{Name: "enabled", Status: 1, ExpiredTime: -1, UnlimitedQuota: true},
		{Name: "expired-unobserved", Status: 1, ExpiredTime: 99, RemainQuota: 10},
		{Name: "exhausted-unobserved", Status: 1, ExpiredTime: -1, RemainQuota: 0},
		{Name: "disabled", Status: 2, ExpiredTime: 99, RemainQuota: 0},
		{Name: "expired-persisted", Status: 3, ExpiredTime: -1, UnlimitedQuota: true},
		{Name: "exhausted-persisted", Status: 4, ExpiredTime: -1, UnlimitedQuota: true},
	} {
		row.UserId, row.Key = 10, fmt.Sprintf("status-%d", i)
		require.NoError(t, db.Create(&row).Error)
	}
	for status, want := range map[int]int{common.TokenStatusEnabled: 1, common.TokenStatusDisabled: 1, common.TokenStatusExpired: 2, common.TokenStatusExhausted: 2} {
		items, total, err := model.SearchUserTokens(10, "", "", 0, 10, model.TokenListFilter{Status: status, Now: 100})
		require.NoError(t, err)
		require.EqualValues(t, want, total)
		require.Len(t, items, want)
	}
}
