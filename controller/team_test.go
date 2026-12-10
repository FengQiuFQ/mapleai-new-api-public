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

func TestTeamConsoleSummariesExposeNamesOnlyWithinAuthorizedTenant(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Token{}))
	require.NoError(t, model.MigrateTeams(model.DB))
	require.NoError(t, model.DB.Model(user).Update("display_name", "Fixture Owner").Error)
	team, err := model.CreateTeam(user.Id, model.TeamCreate{Name: "Research workspace"})
	require.NoError(t, err)
	peer := model.User{Username: "team_peer", AffCode: "peer01", DisplayName: "Peer", Status: common.UserStatusEnabled, SubsiteID: user.SubsiteID}
	require.NoError(t, model.DB.Create(&peer).Error)
	invitingTeam, err := model.CreateTeam(peer.Id, model.TeamCreate{Name: "Inviting workspace"})
	require.NoError(t, err)
	_, err = model.CreateTeamInvitation(invitingTeam.ID, peer.Id, model.TeamInviteInput{InviteeID: user.Id})
	require.NoError(t, err)
	foreign := model.User{Username: "foreign_member", AffCode: "for01", DisplayName: "Foreign tenant name", Status: common.UserStatusEnabled, SubsiteID: user.SubsiteID + 1}
	require.NoError(t, model.DB.Create(&foreign).Error)
	foreignTeam, err := model.CreateTeam(foreign.Id, model.TeamCreate{Name: "Foreign workspace"})
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&model.TeamInvitation{TeamID: foreignTeam.ID, InviterID: foreign.Id, InviteeID: user.Id, Role: model.TeamRoleMember, Status: "pending", TokenHash: "foreign-fixture-hash", MaxUses: 1, ExpiresTime: common.GetTimestamp() + 60}).Error)
	router := gin.New()
	api := router.Group("/api", func(c *gin.Context) {
		c.Set("id", identity.UserID)
		c.Set("user_subsite_id", identity.SubsiteID)
		c.Set("session_id", identity.SessionID)
		c.Set("auth_version", identity.UserAuthVersion)
		c.Set("session_version", identity.SessionVersion)
	})
	RegisterTeamRoutes(api)
	request := func(path string) string {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		return recorder.Body.String()
	}
	list := request("/api/team")
	assert.Contains(t, list, `"name":"Research workspace"`)
	assert.Contains(t, list, `"my_role":"owner"`)
	assert.Contains(t, list, `"member_count":1`)
	assert.NotContains(t, list, "Inviting workspace")
	assert.NotContains(t, list, "Foreign workspace")
	members := request("/api/team/" + strconv.Itoa(team.ID) + "/members")
	assert.Contains(t, members, `"display_name":"Fixture Owner"`)
	assert.Contains(t, members, `"username":"`+user.Username+`"`)
	assert.NotContains(t, members, `"password"`)
	assert.NotContains(t, members, `"access_token"`)
	invitations := request("/api/team/invitations/mine")
	assert.Contains(t, invitations, `"team_name":"Inviting workspace"`)
	assert.NotContains(t, invitations, "Foreign workspace")
	assert.NotContains(t, invitations, "foreign-fixture-hash")
}
