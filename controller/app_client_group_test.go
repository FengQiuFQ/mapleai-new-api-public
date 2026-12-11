package controller

import (
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAppClientTokenUnicodeGroupBoundaries(t *testing.T) {
	user, identity := setupAppClientTest(t)
	ensure := func(c *gin.Context) { c.Set("group", user.Group); EnsureAppClientToken(c) }
	for _, test := range []struct {
		name, group string
		status      int
	}{
		{"78 UTF-8 bytes", strings.Repeat("组", 26), http.StatusOK},
		{"64 ASCII characters", strings.Repeat("a", 64), http.StatusOK},
		{"64 Unicode characters", strings.Repeat("组", 63) + "🧭", http.StatusOK},
		{"65 ASCII characters", strings.Repeat("a", 65), http.StatusBadRequest},
		{"65 Unicode characters", strings.Repeat("组", 65), http.StatusBadRequest},
		{"control character", "route\nname", http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			usable, err := common.Marshal(map[string]string{test.group: "Public group"})
			require.NoError(t, err)
			ratios, err := common.Marshal(map[string]float64{test.group: 1})
			require.NoError(t, err)
			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(string(usable)))
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(string(ratios)))
			body, err := common.Marshal(map[string]string{"device_id": "unicode-group-device", "name": "Application key", "group": test.group})
			require.NoError(t, err)
			response := securityEnrollmentRequest("POST", "/api/app/token/ensure", string(body), "", identity, ensure)
			require.Equal(t, test.status, response.Code, response.Body.String())
			if test.status != http.StatusOK {
				return
			}
			var result struct {
				Data model.AppClientTokenResult `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			assert.Equal(t, test.group, result.Data.Group)
			stored, err := model.GetTokenById(result.Data.ID)
			require.NoError(t, err)
			assert.Equal(t, test.group, stored.Group)
		})
	}
	t.Run("invalid raw UTF-8", func(t *testing.T) {
		body := `{"device_id":"unicode-device","name":"Application key","group":"` + string([]byte{0xff}) + `"}`
		response := securityEnrollmentRequest("POST", "/api/app/token/ensure", body, "", identity, ensure)
		require.Equal(t, http.StatusBadRequest, response.Code)
	})
}

func TestAppClientTokenPublicRenamePreservesKeyAndRouteChangesRemainBound(t *testing.T) {
	user, identity := setupAppClientTest(t)
	ensure := func(c *gin.Context) { c.Set("group", user.Group); EnsureAppClientToken(c) }
	route := strings.Repeat("组", 26)
	usable, err := common.Marshal(map[string]string{route: "Public details", "vip": "Another route"})
	require.NoError(t, err)
	ratios, err := common.Marshal(map[string]float64{route: 1, "vip": 2})
	require.NoError(t, err)
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(string(usable)))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(string(ratios)))
	body, err := common.Marshal(map[string]string{"device_id": "stable-device", "name": "Application key", "group": route})
	require.NoError(t, err)
	response := securityEnrollmentRequest("POST", "/api/app/token/ensure", string(body), "", identity, ensure)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var first struct {
		Data model.AppClientTokenResult `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &first))
	beforeCatalog := config.GlobalConfig.ExportAllConfigs()["group_catalog.entries"]
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": beforeCatalog}))
	})
	catalog, err := common.Marshal(map[string]any{route: map[string]string{"label": "Renamed public group", "platform": "openai"}})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": string(catalog)}))
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", string(body), "", identity, ensure)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var reused struct {
		Data model.AppClientTokenResult `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &reused))
	assert.Equal(t, first.Data.ID, reused.Data.ID)
	assert.Equal(t, first.Data.Key, reused.Data.Key)
	assert.Equal(t, route, reused.Data.Group)
	assert.False(t, reused.Data.Created)
	otherBody := strings.Replace(string(body), route, "vip", 1)
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", otherBody, "", identity, ensure)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var other struct {
		Data model.AppClientTokenResult `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &other))
	assert.Equal(t, "vip", other.Data.Group)
	assert.NotEqual(t, first.Data.ID, other.Data.ID)
	assert.NotEqual(t, first.Data.Key, other.Data.Key)
	response = securityEnrollmentRequest("PUT", "/api/token/verification", `{"mode":"on","expected_version":0}`, "", identity, UpdateTokenCreateVerification)
	require.Equal(t, http.StatusOK, response.Code)
	response = securityEnrollmentRequest("POST", "/api/token/prepare-create", string(body), "", identity, PrepareTokenCreateVerification)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	proof := issueSecurityEnrollmentProof(t, identity, service.TokenCreateOperation("create", nil, 1, body), "password")
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", otherBody, proof, identity, ensure)
	require.Equal(t, http.StatusForbidden, response.Code)
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", string(body), proof, identity, ensure)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", string(body), proof, identity, ensure)
	require.Equal(t, http.StatusForbidden, response.Code)
	require.NoError(t, model.DB.Model(&model.TokenCreateVerificationPreference{}).Where("user_id = ?", user.Id).Update("mode", "off").Error)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", first.Data.ID).Update("group", "vip").Error)
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", string(body), "", identity, ensure)
	require.Equal(t, http.StatusConflict, response.Code)
	assert.Contains(t, response.Body.String(), "token_credential_changed")
	assert.NotContains(t, response.Body.String(), first.Data.Key)
}
