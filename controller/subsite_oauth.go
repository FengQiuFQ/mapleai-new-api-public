package controller

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const subsiteOAuthTicketPurpose = "subsite_oauth_ticket"

type subsiteOAuthBroker struct {
	Domain    string `json:"domain"`
	Revision  int64  `json:"revision"`
	NonceHash string `json:"nonce_hash"`
}

type subsiteOAuthTicket struct {
	Broker      subsiteOAuthBroker             `json:"broker"`
	AuthVersion int64                          `json:"auth_version"`
	Migration   *service.LegacyGitHubMigration `json:"migration,omitempty"`
	FlowPayload string                         `json:"flow_payload,omitempty"`
	Subject     string                         `json:"subject,omitempty"`
}

func subsiteOAuthNonceHash(nonce string) string {
	digest := sha256.Sum256([]byte(nonce))
	return hex.EncodeToString(digest[:])
}

func subsiteOAuthCookie(provider string) string { return "__Host-maple-oauth-" + provider }

func prepareSubsiteOAuthBroker(c *gin.Context, runtime *service.SubsiteOAuthRuntime, provider, intent string) (*subsiteOAuthBroker, error) {
	tenant, ok := service.SubsiteTenantFromContext(c.Request.Context())
	if !ok || !runtime.Inherited {
		return nil, nil
	}
	current, err := service.ResolveSubsiteByDomain(c.Request.Context(), tenant.Domain)
	if err != nil || current.ID != tenant.ID {
		return nil, model.ErrAuthFlowInvalid
	}
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return nil, err
	}
	nonce := base64.RawURLEncoding.EncodeToString(bytes)
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(subsiteOAuthCookie(provider), nonce, int(oauthAuthFlowTTL/time.Second), "/", "", true, true)
	return &subsiteOAuthBroker{Domain: tenant.Domain, Revision: runtime.Revision, NonceHash: subsiteOAuthNonceHash(nonce)}, nil
}

// Cross-site lookup is permitted only for a server-created broker flow
// returning at the main site. Ordinary OAuth flows keep the strict tenant match.
func findOAuthCallbackFlow(c *gin.Context, state, provider string) (*model.AuthFlow, error) {
	tenantID := service.SubsiteTenantID(c.Request.Context())
	if len(state) == 0 || len(state) > 256 {
		return nil, model.ErrAuthFlowInvalid
	}
	flow, err := model.GetAuthFlow(state, model.AuthFlowMatch{SubsiteID: &tenantID, Purpose: model.AuthFlowPurposeOAuth, Provider: provider})
	if err == nil {
		return flow, nil
	}
	if tenantID != 0 {
		return nil, err
	}
	flow, err = model.GetAuthFlow(state, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuth, Provider: provider})
	if err != nil || flow.SubsiteID <= 0 {
		return nil, model.ErrAuthFlowInvalid
	}
	if flow.Intent != model.AuthFlowIntentLogin && flow.Intent != model.AuthFlowIntentBind && flow.Intent != model.AuthFlowIntentVerify {
		return nil, model.ErrAuthFlowInvalid
	}
	var payload oauthFlowPayload
	if common.UnmarshalJsonStr(flow.Payload, &payload) != nil || payload.Broker == nil {
		return nil, model.ErrAuthFlowInvalid
	}
	tenant, err := validateSubsiteOAuthBroker(c, flow.SubsiteID, provider, payload.Broker)
	if err != nil {
		return nil, err
	}
	c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), tenant))
	c.Set("subsite_oauth_broker_callback", true)
	return flow, nil
}

func validateSubsiteOAuthBroker(c *gin.Context, siteID int, provider string, broker *subsiteOAuthBroker) (*service.SubsiteTenant, error) {
	if broker == nil || len(broker.NonceHash) != 64 {
		return nil, model.ErrAuthFlowInvalid
	}
	tenant, err := service.ResolveSubsiteByDomain(c.Request.Context(), broker.Domain)
	if err != nil || tenant.ID != siteID {
		return nil, model.ErrAuthFlowInvalid
	}
	ctx := service.WithSubsiteTenant(c.Request.Context(), tenant)
	runtime, err := service.ResolveSubsiteOAuthProvider(ctx, provider)
	if err != nil || !runtime.Enabled || !runtime.Inherited || runtime.Revision != broker.Revision {
		return nil, model.ErrAuthFlowInvalid
	}
	return tenant, nil
}

func writeSubsiteOAuthHandoff(c *gin.Context, user *model.User, provider string, broker *subsiteOAuthBroker, migration *service.LegacyGitHubMigration) {
	if _, err := validateSubsiteOAuthBroker(c, user.SubsiteID, provider, broker); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	payload, err := common.Marshal(subsiteOAuthTicket{Broker: *broker, AuthVersion: user.AuthVersion, Migration: migration})
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	flow := &model.AuthFlow{SubsiteID: user.SubsiteID, Provider: provider, Intent: model.AuthFlowIntentLogin, UserId: user.Id, ExpiresAt: time.Now().Add(30 * time.Second)}
	writeSubsiteOAuthTicket(c, flow, string(payload), broker)
}

func writeSubsiteOAuthPrimaryHandoff(c *gin.Context, flow *model.AuthFlow, subject string, broker *subsiteOAuthBroker) {
	if _, err := validateSubsiteOAuthBroker(c, flow.SubsiteID, flow.Provider, broker); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	payload, err := common.Marshal(subsiteOAuthTicket{Broker: *broker, FlowPayload: flow.Payload, Subject: subject})
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	writeSubsiteOAuthTicket(c, flow, string(payload), broker)
}

func writeSubsiteOAuthTicket(c *gin.Context, source *model.AuthFlow, payload string, broker *subsiteOAuthBroker) {
	expiresAt := time.Now().Add(30 * time.Second)
	if source.ExpiresAt.Before(expiresAt) {
		expiresAt = source.ExpiresAt
	}
	token, _, err := model.CreateAuthFlow(model.AuthFlowCreate{Purpose: subsiteOAuthTicketPurpose, SubsiteID: source.SubsiteID,
		Provider: source.Provider, Intent: source.Intent, UserId: source.UserId, SessionId: source.SessionId, Payload: payload, ExpiresAt: expiresAt})
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	setAuthNoStore(c)
	// This response intentionally contains no session or refresh credential.
	fragment := url.Values{"ticket": {token}, "provider": {source.Provider}, "intent": {source.Intent}, "state": {c.Query("state")}}
	common.ApiSuccess(c, gin.H{"handoff_url": "https://" + broker.Domain + "/oauth/subsite#" + fragment.Encode()})
}

func ExchangeSubsiteOAuthTicket(c *gin.Context) {
	setAuthNoStore(c)
	var request struct {
		Ticket string `json:"ticket"`
	}
	if common.DecodeJson(c.Request.Body, &request) != nil || len(request.Ticket) == 0 || len(request.Ticket) > 256 {
		writeSecurityOperationError(c, model.ErrAuthFlowInvalid)
		return
	}
	// Consume before tenant/nonce checks: even a wrong-domain presentation burns
	// this short-lived bearer ticket instead of leaving it available for replay.
	flow, err := model.ConsumeAuthFlow(request.Ticket, model.AuthFlowMatch{Purpose: subsiteOAuthTicketPurpose})
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	var payload subsiteOAuthTicket
	if common.UnmarshalJsonStr(flow.Payload, &payload) != nil {
		writeSecurityOperationError(c, model.ErrAuthFlowInvalid)
		return
	}
	tenant, ok := service.SubsiteTenantFromContext(c.Request.Context())
	if !ok || tenant.ID != flow.SubsiteID || tenant.Domain != payload.Broker.Domain {
		writeSecurityOperationError(c, model.ErrAuthFlowInvalid)
		return
	}
	if _, err := validateSubsiteOAuthBroker(c, flow.SubsiteID, flow.Provider, &payload.Broker); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	nonce, err := c.Cookie(subsiteOAuthCookie(flow.Provider))
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(subsiteOAuthCookie(flow.Provider), "", -1, "/", "", true, true)
	if err != nil || len(nonce) != 43 || subtle.ConstantTimeCompare([]byte(subsiteOAuthNonceHash(nonce)), []byte(payload.Broker.NonceHash)) != 1 {
		writeSecurityOperationError(c, model.ErrAuthFlowInvalid)
		return
	}
	if flow.Intent == model.AuthFlowIntentBind || flow.Intent == model.AuthFlowIntentVerify {
		identity, ok := middleware.GetSessionAuthIdentity(c)
		if !ok || identity.SubsiteID != flow.SubsiteID || identity.UserID != flow.UserId || identity.SessionID != flow.SessionId || payload.Subject == "" {
			writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
			return
		}
		if _, _, err := service.ValidateLoginSession(identity); err != nil {
			writeSecurityOperationError(c, err)
			return
		}
		continuation := *flow
		continuation.Payload = payload.FlowPayload
		if flow.Intent == model.AuthFlowIntentVerify {
			handleOAuthVerification(c, flow.Provider, &oauth.OAuthUser{ProviderUserID: payload.Subject}, &continuation)
			return
		}
		runtime, err := service.ResolveSubsiteOAuthProvider(c.Request.Context(), flow.Provider)
		if err != nil {
			writeSecurityOperationError(c, err)
			return
		}
		token, next, err := model.CreateAuthFlow(model.AuthFlowCreate{Purpose: model.AuthFlowPurposeOAuth, SubsiteID: flow.SubsiteID,
			Provider: flow.Provider, Intent: flow.Intent, UserId: flow.UserId, SessionId: flow.SessionId, Payload: payload.FlowPayload, ExpiresAt: flow.ExpiresAt})
		if err != nil {
			writeSecurityOperationError(c, err)
			return
		}
		handleOAuthBind(c, flow.Provider, runtime.Provider, &oauth.OAuthUser{ProviderUserID: payload.Subject}, next, token,
			model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuth, SubsiteID: &flow.SubsiteID, Provider: flow.Provider, Intent: flow.Intent, UserId: flow.UserId, SessionId: flow.SessionId})
		return
	}
	if flow.Intent != model.AuthFlowIntentLogin {
		writeSecurityOperationError(c, model.ErrAuthFlowInvalid)
		return
	}
	user, err := model.GetUserById(flow.UserId, false)
	if err != nil || user.SubsiteID != flow.SubsiteID || user.Role != common.RoleCommonUser || user.Status != common.UserStatusEnabled || user.AuthVersion != payload.AuthVersion {
		writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
		return
	}
	c.Set("login_method", strings.TrimSpace(flow.Provider))
	// MFA starts on the tenant origin, preserving its session and Passkey origin.
	setupLogin(user, payload.Migration, c)
}
