package controller

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTeamWalletEndpointRequiresExactSingleUseProofAndIdempotentReceipt(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Token{}))
	require.NoError(t, model.MigrateTeams(model.DB))
	require.NoError(t, model.DB.Model(user).Update("quota", 500).Error)
	team, err := model.CreateTeam(user.Id, model.TeamCreate{Name: "Endpoint fixture"})
	require.NoError(t, err)
	router := gin.New()
	api := router.Group("/api", func(c *gin.Context) {
		c.Set("id", identity.UserID)
		c.Set("user_subsite_id", identity.SubsiteID)
		c.Set("session_id", identity.SessionID)
		c.Set("auth_version", identity.UserAuthVersion)
		c.Set("session_version", identity.SessionVersion)
	})
	RegisterTeamRoutes(api)
	path := "/api/team/" + strconv.Itoa(team.ID) + "/wallet/deposit"
	request := func(body, proof string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Security-Proof", proof)
		router.ServeHTTP(recorder, req)
		return recorder
	}
	body := `{"amount":100,"ref_id":"transfer-once","note":"shared research"}`
	response := request(body, "")
	assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	raw, err := common.Marshal(service.TeamWalletContext{TeamID: team.ID, Action: "deposit", Amount: 100, RefID: "transfer-once", Note: "shared research"})
	require.NoError(t, err)
	operation := service.VerificationOperation{Scope: service.VerificationScopeTeamWallet, Context: raw}
	proof := issueSecurityEnrollmentProof(t, identity, operation, service.VerificationMethodPassword)
	response = request(strings.Replace(body, "shared research", "changed", 1), proof)
	assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	response = request(body, proof)
	assert.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), `"idempotent_replay":false`)
	response = request(body, proof)
	assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	proof = issueSecurityEnrollmentProof(t, identity, operation, service.VerificationMethodPassword)
	response = request(body, proof)
	assert.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), `"idempotent_replay":true`)
	var storedTeam model.Team
	var storedUser model.User
	require.NoError(t, model.DB.First(&storedTeam, team.ID).Error)
	require.NoError(t, model.DB.First(&storedUser, user.Id).Error)
	assert.Equal(t, 100, storedTeam.Quota)
	assert.Equal(t, 400, storedUser.Quota)
	identity.SessionID = ""
	response = request(body, proof)
	assert.Equal(t, http.StatusUnauthorized, response.Code, response.Body.String())
}
