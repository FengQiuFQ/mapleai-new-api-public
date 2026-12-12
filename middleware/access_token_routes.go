package middleware

import (
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
)

type accessTokenRuleKind int

const (
	// accessTokenRuleScope requires the token to carry scope.
	accessTokenRuleScope accessTokenRuleKind = iota + 1
	// accessTokenRuleAny accepts every valid scoped token; the handler applies
	// its own checks.
	accessTokenRuleAny
	// accessTokenRuleSession rejects every access token, legacy ones included.
	accessTokenRuleSession
)

type accessTokenRouteRule struct {
	kind  accessTokenRuleKind
	scope string
}

var (
	accessTokenAnyRule     = accessTokenRouteRule{kind: accessTokenRuleAny}
	accessTokenSessionRule = accessTokenRouteRule{kind: accessTokenRuleSession}
)

func accessTokenScopeRule(scope string) accessTokenRouteRule {
	return accessTokenRouteRule{kind: accessTokenRuleScope, scope: scope}
}

// accessTokenRouteRules declares the token rule of every dashboard route that
// is not guarded by RequirePermission, keyed by method and gin full path.
// Casbin-guarded routes declare themselves through
// DeclareAccessTokenPermissionRoute when they are registered.
var accessTokenRouteRules = map[string]accessTokenRouteRule{
	"GET /api/app/device/authorization":     accessTokenSessionRule,
	"POST /api/app/device/approve":          accessTokenSessionRule,
	"POST /api/app/device/deny":             accessTokenSessionRule,
	"POST /api/app/token/ensure":            accessTokenSessionRule,
	"GET /api/app/models":                   accessTokenSessionRule,
	"GET /api/app/usage/summary":            accessTokenSessionRule,
	"POST /api/app/share":                   accessTokenSessionRule,
	"GET /api/app/share":                    accessTokenSessionRule,
	"DELETE /api/app/share/:id":             accessTokenSessionRule,
	"GET /api/admin/app-release":            accessTokenSessionRule,
	"PUT /api/admin/app-release":            accessTokenSessionRule,
	"GET /api/app/sync/state":               accessTokenSessionRule,
	"GET /api/app/sync/items":               accessTokenSessionRule,
	"PUT /api/app/sync/items/:kind/:id":     accessTokenSessionRule,
	"PUT /api/app/sync/key-check":           accessTokenSessionRule,
	"DELETE /api/app/sync":                  accessTokenSessionRule,
	"GET /api/ops-center/small/config":      accessTokenSessionRule,
	"PUT /api/ops-center/small/config":      accessTokenSessionRule,
	"GET /api/ops-center/small/stats":       accessTokenSessionRule,
	"GET /api/ops-center/small/records":     accessTokenSessionRule,
	"GET /api/ops-center/small/records/:id": accessTokenSessionRule,
	"POST /api/ops-center/small/prepare":    accessTokenSessionRule,
	"DELETE /api/ops-center/small/records":  accessTokenSessionRule,

	// Browser-mediated API key creation proofs are session-only on both sides.
	"POST /api/app/token/proof/start":        accessTokenSessionRule,
	"POST /api/app/token/proof/poll":         accessTokenSessionRule,
	"POST /api/app/token/proof/cancel":       accessTokenSessionRule,
	"GET /api/app/token/proof/authorization": accessTokenSessionRule,
	"POST /api/app/token/proof/approve":      accessTokenSessionRule,
	"POST /api/app/token/proof/deny":         accessTokenSessionRule,

	// Session-only fusion consoles and financial operations.
	"DELETE /api/admin/subsites/:id/tickets/attachments/:attachment_id":         accessTokenSessionRule,
	"DELETE /api/ops-center/capture/tasks/:task":                                accessTokenSessionRule,
	"DELETE /api/ops-center/quality/plans/:id":                                  accessTokenSessionRule,
	"DELETE /api/subsite-admin/announcements/:announcement_id":                  accessTokenSessionRule,
	"DELETE /api/subsite-admin/domains/:id":                                     accessTokenSessionRule,
	"DELETE /api/subsite-admin/self-operated/channels/:id":                      accessTokenSessionRule,
	"DELETE /api/subsite-admin/tickets/attachments/:attachment_id":              accessTokenSessionRule,
	"DELETE /api/team/:team_id":                                                 accessTokenSessionRule,
	"DELETE /api/team/:team_id/invitations/:invite_id":                          accessTokenSessionRule,
	"DELETE /api/team/:team_id/keys/:token_id":                                  accessTokenSessionRule,
	"DELETE /api/team/:team_id/members/:user_id":                                accessTokenSessionRule,
	"GET /api/admin/backups/config":                                             accessTokenSessionRule,
	"GET /api/admin/backups/records":                                            accessTokenSessionRule,
	"GET /api/admin/crypto-chain/addresses":                                     accessTokenSessionRule,
	"GET /api/admin/crypto-chain/config":                                        accessTokenSessionRule,
	"GET /api/admin/crypto-chain/deposits":                                      accessTokenSessionRule,
	"GET /api/admin/crypto-chain/shared-orders":                                 accessTokenSessionRule,
	"GET /api/admin/crypto-chain/shared-orders/:id":                             accessTokenSessionRule,
	"GET /api/admin/crypto-chain/sweeps":                                        accessTokenSessionRule,
	"GET /api/admin/crypto-payment/config":                                      accessTokenSessionRule,
	"GET /api/admin/crypto-payment/orders":                                      accessTokenSessionRule,
	"GET /api/admin/invoices/:id":                                               accessTokenSessionRule,
	"GET /api/admin/invoices/:id/download":                                      accessTokenSessionRule,
	"GET /api/admin/invoices/config":                                            accessTokenSessionRule,
	"GET /api/admin/invoices/orders":                                            accessTokenSessionRule,
	"GET /api/admin/invoices/upstream-status":                                   accessTokenSessionRule,
	"GET /api/admin/payment-events":                                             accessTokenSessionRule,
	"GET /api/admin/payment-refunds":                                            accessTokenSessionRule,
	"GET /api/admin/payment-refunds/config":                                     accessTokenSessionRule,
	"GET /api/admin/subsites":                                                   accessTokenSessionRule,
	"GET /api/admin/subsites/:id/domains":                                       accessTokenSessionRule,
	"GET /api/admin/subsites/:id/security":                                      accessTokenSessionRule,
	"GET /api/admin/subsites/:id/tickets":                                       accessTokenSessionRule,
	"GET /api/admin/subsites/:id/tickets/:ticket_id":                            accessTokenSessionRule,
	"GET /api/admin/subsites/:id/tickets/:ticket_id/attachments/:attachment_id": accessTokenSessionRule,
	"GET /api/admin/subsites/applications":                                      accessTokenSessionRule,
	"GET /api/admin/subsites/application-policy":                                accessTokenSessionRule,
	"GET /api/admin/subsites/distribution":                                      accessTokenSessionRule,
	"GET /api/ops-center/capture/config":                                        accessTokenSessionRule,
	"GET /api/ops-center/capture/tasks":                                         accessTokenSessionRule,
	"GET /api/ops-center/capture/tasks/:task/export":                            accessTokenSessionRule,
	"GET /api/ops-center/capture/tasks/:task/records":                           accessTokenSessionRule,
	"GET /api/ops-center/capture/tasks/:task/records/:record":                   accessTokenSessionRule,
	"GET /api/ops-center/capture/tasks/:task/records/:record/content/:part":     accessTokenSessionRule,
	"GET /api/ops-center/capture/tasks/:task/records/:record/export":            accessTokenSessionRule,
	"GET /api/ops-center/incidents":                                             accessTokenSessionRule,
	"GET /api/ops-center/incidents/:id":                                         accessTokenSessionRule,
	"GET /api/ops-center/quality/plans":                                         accessTokenSessionRule,
	"GET /api/ops-center/quality/plans/:id/results":                             accessTokenSessionRule,
	"GET /api/ops-center/settings":                                              accessTokenSessionRule,
	"GET /api/ops-center/snapshot":                                              accessTokenSessionRule,
	"GET /api/subsite-admin/announcements":                                      accessTokenSessionRule,
	"GET /api/subsite-admin/announcements/:announcement_id/read-status":         accessTokenSessionRule,
	"GET /api/subsite-admin/assignable-groups":                                  accessTokenSessionRule,
	"GET /api/subsite-admin/audit-logs":                                         accessTokenSessionRule,
	"GET /api/subsite-admin/balance-transfers":                                  accessTokenSessionRule,
	"GET /api/subsite-admin/brand":                                              accessTokenSessionRule,
	"GET /api/subsite-admin/commission-ledger":                                  accessTokenSessionRule,
	"GET /api/subsite-admin/domains":                                            accessTokenSessionRule,
	"GET /api/subsite-admin/groups":                                             accessTokenSessionRule,
	"GET /api/subsite-admin/orders":                                             accessTokenSessionRule,
	"GET /api/subsite-admin/orders/:order_key":                                  accessTokenSessionRule,
	"GET /api/subsite-admin/orders/:order_key/refunds":                          accessTokenSessionRule,
	"GET /api/subsite-admin/overview":                                           accessTokenSessionRule,
	"GET /api/subsite-admin/redeem-codes":                                       accessTokenSessionRule,
	"GET /api/subsite-admin/security":                                           accessTokenSessionRule,
	"GET /api/subsite-admin/self-operated/channels":                             accessTokenSessionRule,
	"GET /api/subsite-admin/self-operated/channels/:id":                         accessTokenSessionRule,
	"GET /api/subsite-admin/tickets":                                            accessTokenSessionRule,
	"GET /api/subsite-admin/tickets/:ticket_id":                                 accessTokenSessionRule,
	"GET /api/subsite-admin/tickets/:ticket_id/attachments/:attachment_id":      accessTokenSessionRule,
	"GET /api/subsite-admin/usage":                                              accessTokenSessionRule,
	"GET /api/subsite-admin/usage/dashboard/:dimension":                         accessTokenSessionRule,
	"GET /api/subsite-admin/usage/stats":                                        accessTokenSessionRule,
	"GET /api/subsite-admin/users":                                              accessTokenSessionRule,
	"GET /api/subsite-admin/users/:id/bonus":                                    accessTokenSessionRule,
	"GET /api/subsite-admin/users/:id/policy":                                   accessTokenSessionRule,
	"GET /api/subsite-admin/wallet":                                             accessTokenSessionRule,
	"GET /api/user/subsite-announcements":                                       accessTokenScopeRule("profile:read"),
	"GET /api/user/subsite-announcements/item/:announcement_id":                 accessTokenScopeRule("profile:read"),
	"GET /api/user/subsite-announcements/popups":                                accessTokenScopeRule("profile:read"),
	"GET /api/user/subsite-announcements/summary":                               accessTokenScopeRule("profile:read"),
	"GET /api/subsite/application":                                              accessTokenSessionRule,
	"GET /api/subsite/application/status":                                       accessTokenSessionRule,
	"GET /api/subsite/mine":                                                     accessTokenSessionRule,
	"GET /api/team":                                                             accessTokenSessionRule,
	"GET /api/team/:team_id":                                                    accessTokenSessionRule,
	"GET /api/team/:team_id/invitations":                                        accessTokenSessionRule,
	"GET /api/team/:team_id/keys":                                               accessTokenSessionRule,
	"GET /api/team/:team_id/members":                                            accessTokenSessionRule,
	"GET /api/team/:team_id/usage":                                              accessTokenSessionRule,
	"GET /api/team/:team_id/wallet/ledger":                                      accessTokenSessionRule,
	"GET /api/team/invitations/mine":                                            accessTokenSessionRule,
	"GET /api/user/crypto-chain/deposits":                                       accessTokenSessionRule,
	"GET /api/user/crypto-chain/options":                                        accessTokenSessionRule,
	"GET /api/user/crypto-chain/shared-orders":                                  accessTokenSessionRule,
	"GET /api/user/crypto-chain/shared-orders/:id":                              accessTokenSessionRule,
	"GET /api/user/crypto-chain/shared-orders/active":                           accessTokenSessionRule,
	"GET /api/user/crypto-payment/options":                                      accessTokenSessionRule,
	"GET /api/user/crypto-payment/orders":                                       accessTokenSessionRule,
	"GET /api/user/crypto-payment/orders/:id":                                   accessTokenSessionRule,
	"GET /api/user/invoices":                                                    accessTokenSessionRule,
	"GET /api/user/invoices/:id":                                                accessTokenSessionRule,
	"GET /api/user/invoices/:id/download":                                       accessTokenSessionRule,
	"GET /api/user/invoices/options":                                            accessTokenSessionRule,
	"GET /api/user/invoices/sources":                                            accessTokenSessionRule,
	"GET /api/user/payment-refunds":                                             accessTokenSessionRule,
	"GET /api/user/payment-refunds/source":                                      accessTokenSessionRule,
	"PATCH /api/team/:team_id":                                                  accessTokenSessionRule,
	"PATCH /api/team/:team_id/members/:user_id":                                 accessTokenSessionRule,
	"POST /api/admin/backups/execute/:action":                                   accessTokenSessionRule,
	"POST /api/admin/backups/prepare":                                           accessTokenSessionRule,
	"POST /api/admin/crypto-chain/operation":                                    accessTokenSessionRule,
	"POST /api/admin/crypto-chain/prepare":                                      accessTokenSessionRule,
	"POST /api/admin/crypto-payment/orders/:id/close-review":                    accessTokenSessionRule,
	"POST /api/admin/crypto-payment/orders/:id/retry":                           accessTokenSessionRule,
	"POST /api/admin/crypto-payment/prepare":                                    accessTokenSessionRule,
	"POST /api/admin/invoices/:id/:action":                                      accessTokenSessionRule,
	"POST /api/admin/invoices/prepare":                                          accessTokenSessionRule,
	"POST /api/admin/invoices/webhook/test":                                     accessTokenSessionRule,
	"POST /api/admin/payment-events/:id/replay":                                 accessTokenSessionRule,
	"POST /api/admin/payment-refunds":                                           accessTokenSessionRule,
	"POST /api/admin/payment-refunds/:id/:action":                               accessTokenSessionRule,
	"POST /api/admin/payment-refunds/prepare":                                   accessTokenSessionRule,
	"POST /api/admin/subsites":                                                  accessTokenSessionRule,
	"POST /api/admin/subsites/:id/domains/:domain_id/status":                    accessTokenSessionRule,
	"POST /api/admin/subsites/:id/fulfillment/retry":                            accessTokenSessionRule,
	"POST /api/admin/subsites/:id/tickets/:ticket_id/replies":                   accessTokenSessionRule,
	"POST /api/admin/subsites/:id/tickets/attachments":                          accessTokenSessionRule,
	"POST /api/admin/subsites/:id/tickets/batch-status":                         accessTokenSessionRule,
	"POST /api/admin/subsites/applications/:id/review":                          accessTokenSessionRule,
	"POST /api/ops-center/capture/prepare":                                      accessTokenSessionRule,
	"POST /api/ops-center/capture/tasks":                                        accessTokenSessionRule,
	"POST /api/ops-center/capture/tasks/:task/stop":                             accessTokenSessionRule,
	"POST /api/ops-center/quality/plans":                                        accessTokenSessionRule,
	"POST /api/ops-center/quality/plans/:id/run":                                accessTokenSessionRule,
	"POST /api/subsite-admin/announcements":                                     accessTokenSessionRule,
	"POST /api/subsite-admin/announcements/batch":                               accessTokenSessionRule,
	"POST /api/subsite-admin/balance-transfers":                                 accessTokenSessionRule,
	"POST /api/subsite-admin/commission/transfer-to-balance":                    accessTokenSessionRule,
	"POST /api/subsite-admin/domains":                                           accessTokenSessionRule,
	"POST /api/subsite-admin/domains/:id/check-cname":                           accessTokenSessionRule,
	"POST /api/subsite-admin/domains/:id/check-https":                           accessTokenSessionRule,
	"POST /api/subsite-admin/domains/:id/verify-dns":                            accessTokenSessionRule,
	"POST /api/subsite-admin/orders/:order_key/refund-request":                  accessTokenSessionRule,
	"POST /api/subsite-admin/redeem-codes":                                      accessTokenSessionRule,
	"POST /api/subsite-admin/redeem-codes/:id/revoke":                           accessTokenSessionRule,
	"POST /api/subsite-admin/refunds/:id/cancel":                                accessTokenSessionRule,
	"POST /api/subsite-admin/self-operated/channels":                            accessTokenSessionRule,
	"POST /api/subsite-admin/self-operated/channels/:id/models":                 accessTokenSessionRule,
	"POST /api/subsite-admin/self-operated/channels/:id/models/preview":         accessTokenSessionRule,
	"POST /api/subsite-admin/self-operated/channels/:id/test":                   accessTokenSessionRule,
	"POST /api/subsite-admin/self-operated/channels/models/preview":             accessTokenSessionRule,
	"POST /api/subsite-admin/tickets":                                           accessTokenSessionRule,
	"POST /api/subsite-admin/tickets/:ticket_id/replies":                        accessTokenSessionRule,
	"POST /api/subsite-admin/tickets/attachments":                               accessTokenSessionRule,
	"POST /api/subsite-admin/tickets/batch-status":                              accessTokenSessionRule,
	"POST /api/subsite-admin/usage/export":                                      accessTokenSessionRule,
	"POST /api/subsite-admin/users/:id/bonus-clawback":                          accessTokenSessionRule,
	"POST /api/user/subsite-announcements/:announcement_id/read":                accessTokenSessionRule,
	"POST /api/subsite/application":                                             accessTokenSessionRule,
	"POST /api/team":                                                            accessTokenSessionRule,
	"POST /api/team/:team_id/invitations":                                       accessTokenSessionRule,
	"POST /api/team/:team_id/keys":                                              accessTokenSessionRule,
	"POST /api/team/:team_id/leave":                                             accessTokenSessionRule,
	"POST /api/team/:team_id/members/:user_id/reset-quota":                      accessTokenSessionRule,
	"POST /api/team/:team_id/transfer-ownership":                                accessTokenSessionRule,
	"POST /api/team/:team_id/wallet/deposit":                                    accessTokenSessionRule,
	"POST /api/team/:team_id/wallet/withdraw":                                   accessTokenSessionRule,
	"POST /api/team/invitations/:invite_id/accept":                              accessTokenSessionRule,
	"POST /api/team/invitations/:invite_id/decline":                             accessTokenSessionRule,
	"POST /api/team/invitations/accept":                                         accessTokenSessionRule,
	"POST /api/user/crypto-chain/address":                                       accessTokenSessionRule,
	"POST /api/user/crypto-chain/shared-orders":                                 accessTokenSessionRule,
	"POST /api/user/crypto-chain/shared-orders/:id/cancel":                      accessTokenSessionRule,
	"POST /api/user/crypto-payment/orders":                                      accessTokenSessionRule,
	"POST /api/user/crypto-payment/orders/:id/cancel":                           accessTokenSessionRule,
	"POST /api/user/invoices":                                                   accessTokenSessionRule,
	"POST /api/user/invoices/:id/sync":                                          accessTokenSessionRule,
	"POST /api/user/invoices/preview":                                           accessTokenSessionRule,
	"POST /api/user/payment-refunds":                                            accessTokenSessionRule,
	"POST /api/user/payment-refunds/:id/cancel":                                 accessTokenSessionRule,
	"PUT /api/admin/crypto-payment/config":                                      accessTokenSessionRule,
	"PUT /api/admin/invoices/config":                                            accessTokenSessionRule,
	"PUT /api/admin/invoices/webhook":                                           accessTokenSessionRule,
	"PUT /api/admin/payment-refunds/config":                                     accessTokenSessionRule,
	"PUT /api/admin/subsites/:id/lifecycle":                                     accessTokenSessionRule,
	"PUT /api/admin/subsites/:id/policy":                                        accessTokenSessionRule,
	"PUT /api/admin/subsites/:id/security":                                      accessTokenSessionRule,
	"PUT /api/admin/subsites/:id/tickets/:ticket_id/status":                     accessTokenSessionRule,
	"PUT /api/admin/subsites/distribution":                                      accessTokenSessionRule,
	"PUT /api/admin/subsites/application-policy":                                accessTokenSessionRule,
	"PUT /api/ops-center/capture/config":                                        accessTokenSessionRule,
	"PUT /api/ops-center/incidents/:id/resolution":                              accessTokenSessionRule,
	"PUT /api/ops-center/settings":                                              accessTokenSessionRule,
	"PUT /api/subsite-admin/announcements/:announcement_id":                     accessTokenSessionRule,
	"PUT /api/subsite-admin/brand":                                              accessTokenSessionRule,
	"PUT /api/subsite-admin/groups":                                             accessTokenSessionRule,
	"PUT /api/subsite-admin/groups/auto-sync":                                   accessTokenSessionRule,
	"PUT /api/subsite-admin/security":                                           accessTokenSessionRule,
	"PUT /api/subsite-admin/self-operated/channels/:id":                         accessTokenSessionRule,
	"PUT /api/subsite-admin/tickets/:ticket_id/status":                          accessTokenSessionRule,
	"PUT /api/subsite-admin/users/:id/policy":                                   accessTokenSessionRule,
	"PUT /api/subsite-admin/users/:id/rates":                                    accessTokenSessionRule,
	"PUT /api/subsite-admin/users/:id/status":                                   accessTokenSessionRule,
	"PUT /api/team/:team_id/keys/:token_id":                                     accessTokenSessionRule,

	"POST /api/token/:id/prepare-rotate": accessTokenSessionRule,
	"POST /api/token/:id/secret/prepare": accessTokenSessionRule,
	"POST /api/token/:id/secret/read":    accessTokenSessionRule,
	"PUT /api/token/:id/secret":          accessTokenSessionRule,
	"DELETE /api/token/:id/secret":       accessTokenSessionRule,
	"POST /api/token/:id/rotate":         accessTokenSessionRule,

	// Authentication feature routes registered by the P2 integration.
	"POST /api/oauth/subsite/exchange":                    accessTokenSessionRule,
	"GET /api/user/notification-emails":                   accessTokenScopeRule("account_security:read"),
	"POST /api/user/notification-emails/verification":     accessTokenScopeRule("account_security:write"),
	"POST /api/user/notification-emails/confirm":          accessTokenScopeRule("account_security:write"),
	"PATCH /api/user/notification-emails/:id":             accessTokenScopeRule("account_security:write"),
	"DELETE /api/user/notification-emails/:id":            accessTokenScopeRule("account_security:write"),
	"PATCH /api/user/passkey/:credential_id":              accessTokenScopeRule("account_security:write"),
	"DELETE /api/user/passkey/:credential_id":             accessTokenScopeRule("account_security:write"),
	"GET /api/user/registration-invitations":              accessTokenScopeRule("user:read"),
	"GET /api/user/registration-invitations/policy":       accessTokenScopeRule("user:read"),
	"GET /api/user/registration-email-blacklist":          accessTokenScopeRule("user:read"),
	"POST /api/user/registration-email-blacklist/matches": accessTokenScopeRule("user:read"),
	"POST /api/user/registration-invitations":             accessTokenScopeRule("user:write"),
	"PUT /api/user/registration-invitations/policy":       accessTokenScopeRule("user:write"),
	"PUT /api/user/registration-invitations/:id":          accessTokenScopeRule("user:write"),
	"DELETE /api/user/registration-invitations/:id":       accessTokenScopeRule("user:write"),
	"PUT /api/user/registration-email-blacklist":          accessTokenScopeRule("user:write"),
	"POST /api/user/registration-email-blacklist/disable": accessTokenScopeRule("user:write"),
	// router/api-router.go: top level
	"GET /api/models":                               accessTokenScopeRule("profile:read"),
	"GET /api/status/test":                          accessTokenScopeRule("log:read"),
	"GET /api/pricing":                              accessTokenAnyRule,
	"GET /api/perf-metrics/summary":                 accessTokenAnyRule,
	"GET /api/perf-metrics":                         accessTokenAnyRule,
	"GET /api/service-status":                       accessTokenAnyRule,
	"GET /api/vendor-status":                        accessTokenAnyRule,
	"GET /api/group-notifications":                  accessTokenScopeRule("profile:read"),
	"PUT /api/group-notifications/preferences":      accessTokenScopeRule("profile:write"),
	"PUT /api/group-notifications/subscriptions":    accessTokenScopeRule("profile:write"),
	"DELETE /api/group-notifications/subscriptions": accessTokenScopeRule("profile:write"),
	"GET /api/rankings":                             accessTokenAnyRule,
	"POST /api/oauth/state":                         accessTokenSessionRule,
	"POST /api/oauth/email/bind/start":              accessTokenScopeRule("account_security:write"),
	"POST /api/oauth/email/bind/resend":             accessTokenScopeRule("account_security:write"),
	"POST /api/oauth/email/bind":                    accessTokenScopeRule("account_security:write"),
	"POST /api/oauth/wechat/bind":                   accessTokenScopeRule("account_security:write"),
	"POST /api/oauth/telegram/bind/start":           accessTokenSessionRule,
	"GET /api/oauth/:provider":                      accessTokenSessionRule,
	"GET /api/verify/methods":                       accessTokenAnyRule,
	"POST /api/verify":                              accessTokenAnyRule,

	// router/api-router.go: /api/user (self)
	"GET /api/user/sessions":                       accessTokenSessionRule,
	"DELETE /api/user/sessions/:sid":               accessTokenSessionRule,
	"POST /api/user/sessions/revoke-others":        accessTokenSessionRule,
	"GET /api/user/self/groups":                    accessTokenScopeRule("profile:read"),
	"GET /api/user/self":                           accessTokenScopeRule("profile:read"),
	"GET /api/user/models":                         accessTokenScopeRule("profile:read"),
	"PUT /api/user/self":                           accessTokenScopeRule("profile:write"),
	"DELETE /api/user/self":                        accessTokenScopeRule("account_security:write"),
	"GET /api/user/access_tokens":                  accessTokenSessionRule,
	"GET /api/user/access_tokens/catalog":          accessTokenSessionRule,
	"GET /api/user/access_tokens/scopes":           accessTokenSessionRule,
	"POST /api/user/access_tokens":                 accessTokenSessionRule,
	"PATCH /api/user/access_tokens/:id":            accessTokenSessionRule,
	"DELETE /api/user/access_tokens/:id":           accessTokenSessionRule,
	"DELETE /api/user/access_tokens/legacy":        accessTokenSessionRule,
	"GET /api/user/passkey":                        accessTokenScopeRule("account_security:read"),
	"POST /api/user/passkey/register/begin":        accessTokenScopeRule("account_security:write"),
	"POST /api/user/passkey/register/finish":       accessTokenScopeRule("account_security:write"),
	"POST /api/user/passkey/verify/begin":          accessTokenAnyRule,
	"POST /api/user/passkey/verify/finish":         accessTokenAnyRule,
	"DELETE /api/user/passkey":                     accessTokenScopeRule("account_security:write"),
	"GET /api/user/aff":                            accessTokenScopeRule("wallet:read"),
	"GET /api/user/topup/info":                     accessTokenScopeRule("wallet:read"),
	"GET /api/user/topup/self":                     accessTokenScopeRule("wallet:read"),
	"POST /api/user/topup":                         accessTokenScopeRule("wallet:write"),
	"POST /api/user/pay":                           accessTokenScopeRule("wallet:write"),
	"GET /api/user/epay/orders/:trade_no":          accessTokenScopeRule("wallet:read"),
	"POST /api/user/amount":                        accessTokenScopeRule("wallet:read"),
	"POST /api/user/stripe/pay":                    accessTokenScopeRule("wallet:write"),
	"POST /api/user/stripe/amount":                 accessTokenScopeRule("wallet:read"),
	"POST /api/user/creem/pay":                     accessTokenScopeRule("wallet:write"),
	"POST /api/user/waffo/amount":                  accessTokenScopeRule("wallet:read"),
	"POST /api/user/waffo/pay":                     accessTokenScopeRule("wallet:write"),
	"POST /api/user/waffo-pancake/amount":          accessTokenScopeRule("wallet:read"),
	"POST /api/user/waffo-pancake/pay":             accessTokenScopeRule("wallet:write"),
	"POST /api/user/aff_transfer":                  accessTokenScopeRule("wallet:write"),
	"PUT /api/user/setting":                        accessTokenScopeRule("profile:write"),
	"GET /api/user/2fa/status":                     accessTokenScopeRule("account_security:read"),
	"POST /api/user/2fa/setup":                     accessTokenScopeRule("account_security:write"),
	"POST /api/user/2fa/enable":                    accessTokenScopeRule("account_security:write"),
	"POST /api/user/2fa/disable":                   accessTokenScopeRule("account_security:write"),
	"POST /api/user/2fa/backup_codes":              accessTokenScopeRule("account_security:write"),
	"GET /api/user/checkin":                        accessTokenScopeRule("wallet:read"),
	"POST /api/user/checkin":                       accessTokenScopeRule("wallet:write"),
	"GET /api/user/oauth/bindings":                 accessTokenScopeRule("account_security:read"),
	"DELETE /api/user/oauth/bindings/:provider_id": accessTokenScopeRule("account_security:write"),

	// router/api-router.go: /api/user (admin)
	"GET /api/user/":                                   accessTokenScopeRule("user:read"),
	"GET /api/user/topup":                              accessTokenScopeRule("billing:read"),
	"POST /api/user/topup/complete":                    accessTokenScopeRule("billing:write"),
	"GET /api/user/search":                             accessTokenScopeRule("user:read"),
	"GET /api/user/pricing-groups":                     accessTokenScopeRule("user:read"),
	"PUT /api/user/pricing-groups":                     accessTokenScopeRule("user:write"),
	"GET /api/user/:id/oauth/bindings":                 accessTokenScopeRule("user:read"),
	"DELETE /api/user/:id/oauth/bindings/:provider_id": accessTokenScopeRule("user:write"),
	"DELETE /api/user/:id/bindings/:binding_type":      accessTokenScopeRule("user:write"),
	"GET /api/user/:id":                                accessTokenScopeRule("user:read"),
	"POST /api/user/":                                  accessTokenScopeRule("user:write"),
	"POST /api/user/manage":                            accessTokenScopeRule("user:write"),
	"PUT /api/user/":                                   accessTokenScopeRule("user:write"),
	"DELETE /api/user/:id":                             accessTokenScopeRule("user:write"),
	"DELETE /api/user/:id/reset_passkey":               accessTokenScopeRule("user:write"),
	"GET /api/user/2fa/stats":                          accessTokenScopeRule("user:read"),
	"DELETE /api/user/:id/2fa":                         accessTokenScopeRule("user:write"),

	// router/api-router.go: /api/subscription
	"GET /api/subscription/plans":                                       accessTokenScopeRule("wallet:read"),
	"GET /api/subscription/self":                                        accessTokenScopeRule("wallet:read"),
	"PUT /api/subscription/self/preference":                             accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/balance/pay":                                accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/epay/pay":                                   accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/stripe/pay":                                 accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/creem/pay":                                  accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/waffo-pancake/pay":                          accessTokenScopeRule("wallet:write"),
	"GET /api/subscription/admin/plans":                                 accessTokenScopeRule("billing:read"),
	"POST /api/subscription/admin/plans":                                accessTokenScopeRule("billing:write"),
	"PUT /api/subscription/admin/plans/:id":                             accessTokenScopeRule("billing:write"),
	"PATCH /api/subscription/admin/plans/:id":                           accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/bind":                                 accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/plans/:id/subscriptions/reset":        accessTokenScopeRule("billing:write"),
	"GET /api/subscription/admin/users/:id/subscriptions":               accessTokenScopeRule("billing:read"),
	"POST /api/subscription/admin/users/:id/subscriptions":              accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/users/:id/subscriptions/reset":        accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/user_subscriptions/:id/windows/reset": accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/user_subscriptions/:id/extend":        accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/user_subscriptions/:id/invalidate":    accessTokenScopeRule("billing:write"),
	"DELETE /api/subscription/admin/user_subscriptions/:id":             accessTokenScopeRule("billing:write"),

	// router/api-router.go: /api/option
	"GET /api/option/":                                           accessTokenScopeRule("option:read"),
	"GET /api/option/request_policy":                             accessTokenScopeRule("option:read"),
	"PATCH /api/option/request_policy":                           accessTokenScopeRule("option:write"),
	"PUT /api/option/":                                           accessTokenScopeRule("option:write"),
	"PUT /api/option/passkey/domains":                            accessTokenScopeRule("option:write"),
	"GET /api/option/model_pricing":                              accessTokenScopeRule("option:read"),
	"GET /api/option/model_pricing/issues":                       accessTokenScopeRule("option:read"),
	"PATCH /api/option/model_pricing":                            accessTokenScopeRule("option:write"),
	"POST /api/option/model_pricing/convert":                     accessTokenScopeRule("option:read"),
	"POST /api/option/model_pricing/preview":                     accessTokenScopeRule("option:read"),
	"POST /api/option/payment_compliance":                        accessTokenSessionRule,
	"GET /api/option/channel_affinity_cache":                     accessTokenScopeRule("option:read"),
	"DELETE /api/option/channel_affinity_cache":                  accessTokenScopeRule("option:write"),
	"POST /api/option/rest_model_ratio":                          accessTokenScopeRule("option:write"),
	"GET /api/option/waffo-pancake/catalog":                      accessTokenScopeRule("option:read"),
	"POST /api/option/waffo-pancake/pair":                        accessTokenScopeRule("option:write"),
	"POST /api/option/waffo-pancake/save":                        accessTokenScopeRule("option:write"),
	"POST /api/option/waffo-pancake/subscription-product":        accessTokenScopeRule("option:write"),
	"GET /api/option/waffo-pancake/subscription-product-options": accessTokenScopeRule("option:read"),

	// router/api-router.go: /api/custom-oauth-provider, /api/ratio_sync
	"POST /api/custom-oauth-provider/discovery": accessTokenScopeRule("option:write"),
	"GET /api/custom-oauth-provider/":           accessTokenScopeRule("option:read"),
	"GET /api/custom-oauth-provider/:id":        accessTokenScopeRule("option:read"),
	"POST /api/custom-oauth-provider/":          accessTokenScopeRule("option:write"),
	"PUT /api/custom-oauth-provider/:id":        accessTokenScopeRule("option:write"),
	"DELETE /api/custom-oauth-provider/:id":     accessTokenScopeRule("option:write"),
	"GET /api/ratio_sync/channels":              accessTokenScopeRule("option:read"),
	"POST /api/ratio_sync/fetch":                accessTokenScopeRule("option:write"),

	// router/api-router.go: /api/performance, /api/system-task, /api/system-info
	"GET /api/performance/stats":                   accessTokenScopeRule("ops:read"),
	"DELETE /api/performance/disk_cache":           accessTokenScopeRule("ops:write"),
	"POST /api/performance/reset_stats":            accessTokenScopeRule("ops:write"),
	"POST /api/performance/gc":                     accessTokenScopeRule("ops:write"),
	"GET /api/performance/logs":                    accessTokenScopeRule("ops:read"),
	"DELETE /api/performance/logs":                 accessTokenScopeRule("ops:write"),
	"POST /api/system-task/log-cleanup":            accessTokenScopeRule("ops:write"),
	"GET /api/system-task/list":                    accessTokenScopeRule("ops:read"),
	"DELETE /api/system-task/history":              accessTokenScopeRule("ops:write"),
	"GET /api/system-task/current":                 accessTokenScopeRule("ops:read"),
	"GET /api/system-task/:task_id":                accessTokenScopeRule("ops:read"),
	"GET /api/system-info/instances":               accessTokenScopeRule("ops:read"),
	"GET /api/system-info/sync":                    accessTokenScopeRule("ops:read"),
	"DELETE /api/system-info/stale-instances":      accessTokenScopeRule("ops:write"),
	"DELETE /api/system-info/instances/:node_name": accessTokenScopeRule("ops:write"),

	// router/api-router.go: /api/plugin/task
	"GET /api/plugin/task":                           accessTokenScopeRule("plugin:read"),
	"POST /api/plugin/task":                          accessTokenScopeRule("plugin:write"),
	"PUT /api/plugin/task":                           accessTokenScopeRule("plugin:write"),
	"GET /api/plugin/task/runtime/status":            accessTokenScopeRule("plugin:read"),
	"GET /api/plugin/task/marketplace/sources":       accessTokenScopeRule("plugin:read"),
	"PUT /api/plugin/task/marketplace/sources":       accessTokenScopeRule("plugin:write"),
	"GET /api/plugin/task/:key":                      accessTokenScopeRule("plugin:read"),
	"GET /api/plugin/task/:key/icon":                 accessTokenScopeRule("plugin:read"),
	"GET /api/plugin/task/:key/versions":             accessTokenScopeRule("plugin:read"),
	"POST /api/plugin/task/:key/activate":            accessTokenScopeRule("plugin:write"),
	"POST /api/plugin/task/:key/status":              accessTokenScopeRule("plugin:write"),
	"POST /api/plugin/task/:key/dryrun":              accessTokenScopeRule("plugin:write"),
	"DELETE /api/plugin/task/:key/versions/:version": accessTokenScopeRule("plugin:write"),
	// router/api-router.go: /api/request_plugin
	"PUT /api/request_plugin/instances": accessTokenScopeRule("plugin:write"),
	"POST /api/request_plugin/dry_run":  accessTokenScopeRule("plugin:write"),

	// router/channel-router.go: the key route is RootAuth, not Casbin-guarded.
	"POST /api/channel/:id/key": accessTokenScopeRule(service.AccessTokenScopeOf(authz.ChannelSecretView)),

	// router/authz-router.go
	"GET /api/authz/catalog": accessTokenScopeRule("user:read"),

	// router/api-router.go: /api/token
	"GET /api/token/verification":    accessTokenScopeRule("api_key:read"),
	"PUT /api/token/verification":    accessTokenScopeRule("api_key:write"),
	"POST /api/token/prepare-create": accessTokenScopeRule("api_key:write"),
	"GET /api/token/":                accessTokenScopeRule("api_key:read"),
	"GET /api/token/search":          accessTokenScopeRule("api_key:read"),
	"GET /api/token/auto-groups":     accessTokenScopeRule("api_key:read"),
	"GET /api/token/usage-24h":       accessTokenScopeRule("api_key:read"),
	"GET /api/token/:id":             accessTokenScopeRule("api_key:read"),
	"PATCH /api/token/:id":           accessTokenScopeRule("api_key:write"),
	"POST /api/token/:id/key":        accessTokenScopeRule("api_key:reveal"),
	"POST /api/token/":               accessTokenScopeRule("api_key:write"),
	"PUT /api/token/":                accessTokenScopeRule("api_key:write"),
	"DELETE /api/token/:id":          accessTokenScopeRule("api_key:write"),
	"POST /api/token/batch":          accessTokenScopeRule("api_key:write"),
	"POST /api/token/batch/keys":     accessTokenScopeRule("api_key:reveal"),

	// router/api-router.go: /api/redemption
	"GET /api/redemption/":           accessTokenScopeRule("redemption:read"),
	"GET /api/redemption/search":     accessTokenScopeRule("redemption:read"),
	"GET /api/redemption/:id":        accessTokenScopeRule("redemption:read"),
	"POST /api/redemption/":          accessTokenScopeRule("redemption:write"),
	"POST /api/redemption/batch":     accessTokenScopeRule("redemption:write"),
	"PUT /api/redemption/":           accessTokenScopeRule("redemption:write"),
	"DELETE /api/redemption/invalid": accessTokenScopeRule("redemption:write"),
	"DELETE /api/redemption/:id":     accessTokenScopeRule("redemption:write"),

	// router/api-router.go: /api/audit, /api/log, /api/data
	"GET /api/audit/self":                       accessTokenScopeRule("usage:read"),
	"GET /api/log/":                             accessTokenScopeRule("log:read"),
	"GET /api/log/stat":                         accessTokenScopeRule("log:read"),
	"GET /api/log/self/stat":                    accessTokenScopeRule("usage:read"),
	"GET /api/log/channel_affinity_usage_cache": accessTokenScopeRule("log:read"),
	"GET /api/log/search":                       accessTokenScopeRule("log:read"),
	"GET /api/log/self":                         accessTokenScopeRule("usage:read"),
	"GET /api/log/self/search":                  accessTokenScopeRule("usage:read"),
	"GET /api/log/export":                       accessTokenScopeRule("log:read"),
	"GET /api/log/self/export":                  accessTokenScopeRule("usage:read"),
	"GET /api/data/":                            accessTokenScopeRule("log:read"),
	"GET /api/data/perf-metrics/summary":        accessTokenScopeRule("log:read"),
	"GET /api/data/users":                       accessTokenScopeRule("log:read"),
	"GET /api/data/self":                        accessTokenScopeRule("usage:read"),
	"GET /api/data/flow":                        accessTokenScopeRule("log:read"),
	"GET /api/data/flow/self":                   accessTokenScopeRule("usage:read"),

	// router/api-router.go: /api/group, /api/prefill_group
	"GET /api/group/":               accessTokenScopeRule("group:read"),
	"GET /api/prefill_group/":       accessTokenScopeRule("group:read"),
	"POST /api/prefill_group/":      accessTokenScopeRule("group:write"),
	"PUT /api/prefill_group/":       accessTokenScopeRule("group:write"),
	"DELETE /api/prefill_group/:id": accessTokenScopeRule("group:write"),

	// router/api-router.go: /api/mj, /api/task
	"GET /api/mj/self":                 accessTokenScopeRule("usage:read"),
	"GET /api/mj/":                     accessTokenScopeRule("log:read"),
	"GET /api/task/self":               accessTokenScopeRule("usage:read"),
	"GET /api/task":                    accessTokenScopeRule("log:read"),
	"GET /api/task/:task_id/artifacts": accessTokenScopeRule("usage:read"),

	// router/api-router.go: /api/vendors, /api/models (admin)
	"POST /api/vendors/operations/preview":  accessTokenScopeRule("model:read"),
	"POST /api/vendors/operations":          accessTokenScopeRule("model:write"),
	"GET /api/vendors/":                     accessTokenScopeRule("model:read"),
	"GET /api/vendors/search":               accessTokenScopeRule("model:read"),
	"GET /api/vendors/:id":                  accessTokenScopeRule("model:read"),
	"POST /api/vendors/":                    accessTokenScopeRule("model:write"),
	"PUT /api/vendors/":                     accessTokenScopeRule("model:write"),
	"DELETE /api/vendors/:id":               accessTokenScopeRule("model:write"),
	"GET /api/models/sync_upstream/preview": accessTokenScopeRule("model:read"),
	"POST /api/models/sync_upstream":        accessTokenScopeRule("model:write"),
	"POST /api/models/delete":               accessTokenScopeRule("model:write"),
	"GET /api/models/missing":               accessTokenScopeRule("model:read"),
	"GET /api/models/square_usage":          accessTokenScopeRule("log:read"),
	"GET /api/models/":                      accessTokenScopeRule("model:read"),
	"GET /api/models/search":                accessTokenScopeRule("model:read"),
	"GET /api/models/:id":                   accessTokenScopeRule("model:read"),
	"POST /api/models/":                     accessTokenScopeRule("model:write"),
	"PUT /api/models/":                      accessTokenScopeRule("model:write"),
	"DELETE /api/models/:id":                accessTokenScopeRule("model:write"),

	// router/api-router.go: /api/deployments
	"GET /api/deployments/settings":                     accessTokenScopeRule("deployment:read"),
	"POST /api/deployments/settings/test-connection":    accessTokenScopeRule("deployment:write"),
	"GET /api/deployments/":                             accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/search":                       accessTokenScopeRule("deployment:read"),
	"POST /api/deployments/test-connection":             accessTokenScopeRule("deployment:write"),
	"GET /api/deployments/hardware-types":               accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/locations":                    accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/available-replicas":           accessTokenScopeRule("deployment:read"),
	"POST /api/deployments/price-estimation":            accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/check-name":                   accessTokenScopeRule("deployment:read"),
	"POST /api/deployments/":                            accessTokenScopeRule("deployment:write"),
	"GET /api/deployments/:id":                          accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/:id/logs":                     accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/:id/containers":               accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/:id/containers/:container_id": accessTokenScopeRule("deployment:read"),
	"PUT /api/deployments/:id":                          accessTokenScopeRule("deployment:write"),
	"PUT /api/deployments/:id/name":                     accessTokenScopeRule("deployment:write"),
	"POST /api/deployments/:id/extend":                  accessTokenScopeRule("deployment:write"),
	"DELETE /api/deployments/:id":                       accessTokenScopeRule("deployment:write"),

	// router/relay-router.go
	"POST /pg/chat/completions": accessTokenSessionRule,
}

var (
	permissionRouteRulesMu sync.RWMutex
	permissionRouteRules   = map[string]accessTokenRouteRule{}
)

// DeclareAccessTokenPermissionRoute records that the Casbin permission guarding
// a route is also the token scope it requires. It runs while routes are
// registered and panics on conflicting declarations.
func DeclareAccessTokenPermissionRoute(method, fullPath string, permission authz.Permission) {
	key := method + " " + fullPath
	rule := accessTokenScopeRule(service.AccessTokenScopeOf(permission))
	if _, ok := accessTokenRouteRules[key]; ok {
		panic(fmt.Sprintf("access token route %s is declared twice", key))
	}
	permissionRouteRulesMu.Lock()
	defer permissionRouteRulesMu.Unlock()
	if existing, ok := permissionRouteRules[key]; ok && existing != rule {
		panic(fmt.Sprintf("access token route %s is declared with %s and %s", key, existing.scope, rule.scope))
	}
	permissionRouteRules[key] = rule
}

// AccessTokenRouteRule returns the rule for "METHOD /full/path".
func AccessTokenRouteRule(key string) (accessTokenRouteRule, bool) {
	if rule, ok := accessTokenRouteRules[key]; ok {
		return rule, true
	}
	permissionRouteRulesMu.RLock()
	defer permissionRouteRulesMu.RUnlock()
	rule, ok := permissionRouteRules[key]
	return rule, ok
}

// AccessTokenRouteRuleKeys lists every declared route key, sorted.
func AccessTokenRouteRuleKeys() []string {
	permissionRouteRulesMu.RLock()
	keys := slices.Collect(maps.Keys(permissionRouteRules))
	permissionRouteRulesMu.RUnlock()
	keys = slices.AppendSeq(keys, maps.Keys(accessTokenRouteRules))
	slices.Sort(keys)
	return keys
}

// Scope returns the token scope the rule requires, or "" for any/session rules.
func (rule accessTokenRouteRule) Scope() string {
	return rule.scope
}

// Kind names the rule category: "scope", "any" or "session".
func (rule accessTokenRouteRule) Kind() string {
	switch rule.kind {
	case accessTokenRuleScope:
		return "scope"
	case accessTokenRuleAny:
		return "any"
	case accessTokenRuleSession:
		return "session"
	}
	return ""
}
