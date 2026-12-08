package controller

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestTokenFieldPatchActualController(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	user := setupTokenAutoGroupsControllerTest(t)
	token := model.Token{UserId: user.Id, Name: "preserved", Key: "field-patch-controller", Group: "auto", AutoGroups: `["vip","default"]`, CrossGroupRetry: true, Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 40, UnlimitedQuota: true}
	require.NoError(t, model.DB.Create(&token).Error)
	for _, test := range []struct {
		name string
		body map[string]any
		ok   bool
	}{
		{"zero false presence", map[string]any{"remain_quota": 0, "unlimited_quota": false, "status": common.TokenStatusDisabled}, true},
		{"group change", map[string]any{"group": "vip"}, true},
		{"team injection", map[string]any{"team_id": 9, "group": "default"}, false},
		{"owner injection", map[string]any{"user_id": 999, "group": "default"}, false},
		{"null rejected", map[string]any{"group": nil}, false},
		{"empty rejected", map[string]any{}, false},
		{"unauthorized group", map[string]any{"group": "missing"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, w := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPatch, "/api/token/"+stringInt(token.Id), test.body, user.Id)
			c.Params = gin.Params{{Key: "id", Value: stringInt(token.Id)}}
			PatchTokenFields(c)
			response := decodeAPIResponse(t, w)
			require.Equal(t, test.ok, response.Success, response.Message)
		})
	}
	require.NoError(t, model.DB.First(&token, token.Id).Error)
	require.Equal(t, "preserved", token.Name)
	require.Equal(t, "vip", token.Group)
	require.Empty(t, token.AutoGroups)
	require.False(t, token.CrossGroupRetry)
	require.Zero(t, token.RemainQuota)
	require.False(t, token.UnlimitedQuota)
}
