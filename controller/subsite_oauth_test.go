package controller

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupSubsiteOAuthBrokerFixture(t *testing.T) (*model.User, *model.Subsite, *service.SubsiteTenant) {
	t.Helper()
	owner, _ := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.AutoMigrate(model.SubsiteMigrationModels()...))
	user := &model.User{Username: "broker-tenant-user", AffCode: "broker-tenant-user", SubsiteID: 7, Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, AuthVersion: 1, Password: owner.Password, GitHubId: "broker-external-user"}
	require.NoError(t, model.DB.Create(user).Error)
	site := &model.Subsite{ID: 7, OwnerUserID: owner.Id, Status: model.SubsiteActive, Revision: 1, SiteName: "Tenant Alpha"}
	require.NoError(t, model.DB.Create(site).Error)
	now := time.Now()
	domain := model.SubsiteDomain{SubsiteID: site.ID, Domain: "tenant.example.com", Status: model.SubsiteActive, DNSVerifiedAt: &now,
		CNAMEVerifiedAt: &now, CertStatus: "valid"}
	require.NoError(t, model.DB.Create(&domain).Error)
	const provider = "subsite-broker-fixture"
	oauth.Register(provider, &authFlowTestOAuthProvider{})
	t.Cleanup(func() { oauth.Unregister(provider) })
	public, err := common.Marshal(service.SubsiteSecurity{OAuth: map[string]service.SubsiteOAuthConfig{provider: {Mode: service.SubsiteSecurityInherit}}})
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&model.SubsiteSecurityConfig{SubsiteID: site.ID, PublicJSON: string(public)}).Error)
	return user, site, &service.SubsiteTenant{ID: site.ID, Domain: domain.Domain}
}

func createSubsiteOAuthTicketFixture(t *testing.T, user *model.User, tenant *service.SubsiteTenant, nonce string) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/oauth/subsite-broker-fixture?state=fixture-state", nil)
	broker := &subsiteOAuthBroker{Domain: tenant.Domain, Revision: 0, NonceHash: subsiteOAuthNonceHash(nonce)}
	writeSubsiteOAuthHandoff(c, user, "subsite-broker-fixture", broker, nil)
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			HandoffURL string `json:"handoff_url"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, recorder.Body.String())
	require.Empty(t, recorder.Header().Values("Set-Cookie"), "main callback must not create a tenant session")
	assert.NotContains(t, recorder.Body.String(), "access_token")
	handoff, err := url.Parse(response.Data.HandoffURL)
	require.NoError(t, err)
	assert.Equal(t, "https", handoff.Scheme)
	assert.Equal(t, tenant.Domain, handoff.Host)
	assert.Empty(t, handoff.RawQuery)
	fragment, err := url.ParseQuery(handoff.Fragment)
	require.NoError(t, err)
	ticket := fragment.Get("ticket")
	flow, err := model.GetAuthFlow(ticket, model.AuthFlowMatch{Purpose: subsiteOAuthTicketPurpose, SubsiteID: &tenant.ID})
	require.NoError(t, err)
	assert.LessOrEqual(t, flow.ExpiresAt, time.Now().Add(30*time.Second))
	return ticket
}

func exchangeSubsiteOAuthFixture(tenant *service.SubsiteTenant, ticket, nonce string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	body, _ := common.Marshal(map[string]string{"ticket": ticket})
	c.Request = httptest.NewRequest(http.MethodPost, "/api/oauth/subsite/exchange", strings.NewReader(string(body)))
	if tenant != nil {
		c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), tenant))
	}
	if nonce != "" {
		c.Request.AddCookie(&http.Cookie{Name: subsiteOAuthCookie("subsite-broker-fixture"), Value: nonce})
	}
	ExchangeSubsiteOAuthTicket(c)
	return recorder
}

func TestSubsiteOAuthBrokerIssuesOnlyTenantBoundSingleUseSession(t *testing.T) {
	user, _, tenant := setupSubsiteOAuthBrokerFixture(t)
	nonce := strings.Repeat("a", 43)
	ticket := createSubsiteOAuthTicketFixture(t, user, tenant, nonce)
	response := exchangeSubsiteOAuthFixture(tenant, ticket, nonce)
	var result securityEnrollmentResponse
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	var bundle service.AuthBundle
	require.NoError(t, common.Unmarshal(result.Data, &bundle))
	identity, err := service.ParseAccessToken(bundle.AccessToken)
	require.NoError(t, err)
	assert.Equal(t, tenant.ID, identity.SubsiteID)
	assert.Equal(t, user.Id, identity.UserID)
	response = exchangeSubsiteOAuthFixture(tenant, ticket, nonce)
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	assert.False(t, result.Success, response.Body.String())
}

func TestSubsiteOAuthBrokerKeepsEnrolledLoginFactorOnTenantOrigin(t *testing.T) {
	user, _, tenant := setupSubsiteOAuthBrokerFixture(t)
	require.NoError(t, model.DB.Create(&model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
	nonce := strings.Repeat("a", 43)
	ticket := createSubsiteOAuthTicketFixture(t, user, tenant, nonce)
	response := exchangeSubsiteOAuthFixture(tenant, ticket, nonce)
	var result securityEnrollmentResponse
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	var challenge service.LoginChallenge
	require.NoError(t, common.Unmarshal(result.Data, &challenge))
	assert.True(t, challenge.RequireVerification)
	assert.NotEmpty(t, challenge.FlowToken)
	assert.NotContains(t, response.Body.String(), "access_token")
	flow, err := model.GetAuthFlow(challenge.FlowToken, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeLoginVerification, SubsiteID: &tenant.ID})
	require.NoError(t, err)
	assert.Equal(t, user.Id, flow.UserId)
	count, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
	require.NoError(t, err)
	assert.Zero(t, count)
}

func TestSubsiteOAuthBrokerRejectsWrongOriginNonceExpiredAndChangedAuthority(t *testing.T) {
	for _, scenario := range []string{"main site", "wrong tenant", "wrong domain", "missing nonce", "wrong nonce", "expired", "revoked user", "suspended domain", "changed security revision"} {
		t.Run(scenario, func(t *testing.T) {
			user, _, tenant := setupSubsiteOAuthBrokerFixture(t)
			nonce := strings.Repeat("a", 43)
			ticket := createSubsiteOAuthTicketFixture(t, user, tenant, nonce)
			requestTenant := *tenant
			var currentTenant = &requestTenant
			switch scenario {
			case "main site":
				currentTenant = nil
			case "wrong tenant":
				requestTenant.ID++
			case "wrong domain":
				requestTenant.Domain = "other.example.com"
			case "missing nonce":
				nonce = ""
			case "wrong nonce":
				nonce = strings.Repeat("b", 43)
			case "expired":
				require.NoError(t, model.DB.Model(&model.AuthFlow{}).Where("purpose = ?", subsiteOAuthTicketPurpose).Update("expires_at", time.Now().Add(-time.Second)).Error)
			case "revoked user":
				require.NoError(t, model.DB.Model(user).Update("auth_version", user.AuthVersion+1).Error)
			case "suspended domain":
				require.NoError(t, model.DB.Model(&model.SubsiteDomain{}).Where("subsite_id = ?", tenant.ID).Update("status", model.SubsiteSuspended).Error)
			case "changed security revision":
				require.NoError(t, model.DB.Model(&model.SubsiteSecurityConfig{}).Where("subsite_id = ?", tenant.ID).Update("revision", 1).Error)
			}
			before, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
			require.NoError(t, err)
			response := exchangeSubsiteOAuthFixture(currentTenant, ticket, nonce)
			var result securityEnrollmentResponse
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			assert.False(t, result.Success, response.Body.String())
			after, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
			require.NoError(t, err)
			assert.Equal(t, before, after)
			// Failed presentation must never leave a reusable short bearer ticket.
			_, err = model.GetAuthFlow(ticket, model.AuthFlowMatch{Purpose: subsiteOAuthTicketPurpose})
			require.Error(t, err)
		})
	}
}
