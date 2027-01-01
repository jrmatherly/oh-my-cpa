package api

import (
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"
	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
)

// routeAccess is the set of roles that may call a route. It is a set and not a lowest role,
// because an Auditor may export the audit log and an Operator may not.
type routeAccess []access.Role

var (
	accessPublic  = routeAccess{}
	accessRead    = routeAccess{access.RoleAdmin, access.RoleOperator, access.RoleAuditor}
	accessOperate = routeAccess{access.RoleAdmin, access.RoleOperator}
	accessAudit   = routeAccess{access.RoleAdmin, access.RoleAuditor}
	accessAdmin   = routeAccess{access.RoleAdmin}
	// accessOwn is for routes that serve what belongs to the caller alone, or what every page needs
	// to show it.
	accessOwn = routeAccess{access.RoleAdmin, access.RoleOperator, access.RoleAuditor, access.RoleUser}
)

// accessFor returns the roles that may call the route of a request. A route without an entry
// is for Admins. It asks chi for the pattern, so the guard and the router cannot disagree
// about which route a path belongs to.
func (h *Handler) accessFor(request *http.Request) routeAccess {
	path := request.URL.RawPath // chi routes on the encoded path when there is one
	if path == "" {
		path = request.URL.Path
	}
	pattern := chi.RouteContext(request.Context()).Routes.Find(chi.NewRouteContext(), request.Method, path)
	if roles, ok := rolePolicy[request.Method+" "+stripBasePath(h.cfg.BasePath, pattern)]; ok {
		return roles
	}
	return accessAdmin
}

// serveAs passes a request on in the name of its actor, or refuses it when the actor's role
// may not call the route.
func (h *Handler) serveAs(actor access.Actor, next http.Handler, writer http.ResponseWriter, request *http.Request) {
	if !slices.Contains(h.accessFor(request), actor.Role) {
		writeRoleForbidden(writer)
		return
	}
	if actor.Role != access.RoleAdmin {
		writer = reducedWriter{writer}
	}
	next.ServeHTTP(writer, request.WithContext(access.WithActor(request.Context(), actor)))
}

func writeRoleForbidden(writer http.ResponseWriter) {
	writeErrorCode(writer, http.StatusForbidden, "role_forbidden", "your role does not allow this")
}

// rolePolicy classifies every route the server registers, by method and chi pattern without
// the base path. Only accessOwn holds RoleUser, so the guard refuses a User everywhere else.
var rolePolicy = map[string]routeAccess{
	// Public: the guard does not run on these.
	"GET /*":                                 accessPublic,
	"HEAD /*":                                accessPublic,
	"GET /api/auth/database-backup/callback": accessPublic,
	"GET " + companyCallbackPath:             accessPublic,
	"GET " + companyStartPath:                accessPublic,
	"POST /api/auth/login":                   accessPublic,
	"POST /api/auth/logout":                  accessPublic,
	"GET /api/auth/session":                  accessPublic,
	"GET /api/healthz":                       accessPublic,
	"GET /assets/*":                          accessPublic,
	"HEAD /assets/*":                         accessPublic,
	"GET /favicon.svg":                       accessPublic,
	"HEAD /favicon.svg":                      accessPublic,
	"GET /icons/*":                           accessPublic,
	"HEAD /icons/*":                          accessPublic,
	"GET /lobe-icons/*":                      accessPublic,
	"HEAD /lobe-icons/*":                     accessPublic,
	"GET /manifest.webmanifest":              accessPublic,
	"HEAD /manifest.webmanifest":             accessPublic,
	"GET /robots.txt":                        accessPublic,
	"GET /v0/resource/plugins/*":             accessPublic, // a redirect to the guarded route
	"HEAD /robots.txt":                       accessPublic,

	// Own: everybody with a role. The handler takes the person from the session.
	"DELETE /api/v1/me/keys/{id}": accessOwn,
	"GET /api/v1/me/keys":         accessOwn,
	"POST /api/v1/me/keys":        accessOwn,
	"GET /api/v1/me/requests":     accessOwn,
	"GET /api/v1/me/usage":        accessOwn,

	// Own: what every page needs to show itself.
	"GET /api/v1/preferences":       accessOwn,
	"GET /api/v1/preferences/{key}": accessOwn,
	"GET /api/v1/exchange-rates":    accessOwn,

	// Read: Admin, Operator and Auditor. Some of these leave a part out of the reply for a role;
	// see role_projection.go.
	"GET /api/events":                                             accessRead,
	"GET /api/v1/events":                                          accessRead,
	"GET /api/v1/management/api-keys":                             accessRead,
	"GET /api/v1/management/identity-directory":                   accessRead,
	"GET /api/v1/management/providers":                            accessRead,
	"GET /api/v1/management/ranking/status":                       accessRead,
	"GET /api/v1/custom-icons":                                    accessRead,
	"GET /api/v1/custom-icons/{id}/content":                       accessRead,
	"HEAD /api/v1/custom-icons/{id}/content":                      accessRead,
	"GET /api/v1/fonts":                                           accessRead,
	"GET /api/v1/fonts/{id}/faces/{faceId}":                       accessRead,
	"HEAD /api/v1/fonts/{id}/faces/{faceId}":                      accessRead,
	"GET /api/v1/management/audit/events":                         accessRead,
	"GET /api/v1/management/audit/summary":                        accessRead,
	"GET /api/v1/management/auth-files":                           accessRead,
	"GET /api/v1/management/auth-files/excluded-models":           accessRead,
	"GET /api/v1/management/auth-files/model-aliases":             accessRead,
	"GET /api/v1/management/auth-files/models":                    accessRead,
	"GET /api/v1/management/auth-files/provider-models":           accessRead,
	"GET /api/v1/management/auth-files/request-scoped-errors":     accessRead,
	"GET /api/v1/management/auth-files/safe-fields":               accessRead,
	"GET /api/v1/management/client-key-aliases":                   accessRead,
	"GET /api/v1/management/client-key-usage":                     accessRead,
	"GET /api/v1/management/dashboard":                            accessRead,
	"GET /api/v1/management/dashboard/models":                     accessRead,
	"GET /api/v1/management/dashboard/providers":                  accessRead,
	"GET /api/v1/management/dashboard/tail":                       accessRead,
	"GET /api/v1/management/dashboard/token-heatmap":              accessRead,
	"GET /api/v1/management/insights/clients":                     accessRead,
	"GET /api/v1/management/insights/cube":                        accessRead,
	"GET /api/v1/management/insights/rhythm":                      accessRead,
	"GET /api/v1/management/model-square":                         accessRead,
	"GET /api/v1/management/oauth/providers":                      accessRead,
	"GET /api/v1/management/overview":                             accessRead,
	"GET /api/v1/management/providers/balances":                   accessRead,
	"GET /api/v1/management/quota":                                accessRead,
	"GET /api/v1/management/quota/ledger":                         accessRead,
	"GET /api/v1/management/quota/warmup/settings":                accessRead,
	"GET /api/v1/management/quota/{authIndex}":                    accessRead,
	"GET /api/v1/management/quota/{authIndex}/capacity":           accessRead,
	"GET /api/v1/management/quota/{authIndex}/subscription-cycle": accessRead,
	"GET /api/v1/management/ranking/avatars/github/{user_id}":     accessRead,
	"HEAD /api/v1/management/ranking/avatars/github/{user_id}":    accessRead,
	"GET /api/v1/management/ranking/avatars/{id}":                 accessRead,
	"HEAD /api/v1/management/ranking/avatars/{id}":                accessRead,
	"GET /api/v1/management/ranking/leaderboard":                  accessRead,
	"GET /api/v1/management/ranking/preview":                      accessRead,
	"GET /api/v1/management/routing":                              accessRead,
	"GET /api/v1/management/routing/models":                       accessRead,
	"GET /api/v1/management/system":                               accessRead,
	"GET /api/v1/management/system/data-retention":                accessRead,
	"GET /api/v1/management/system/live":                          accessRead,
	"GET /api/v1/management/system/maintenance":                   accessRead,
	"GET /api/v1/management/system/releases":                      accessRead,
	"GET /api/v1/management/system/repository":                    accessRead,
	"GET /api/v1/management/system/updater":                       accessRead,
	"GET /api/v1/management/system/updates":                       accessRead,
	"GET /api/v1/management/trends/quota":                         accessRead,
	"GET /api/v1/management/trends/telemetry":                     accessRead,
	"GET /api/v1/management/trends/usage":                         accessRead,
	"GET /api/v1/pricing":                                         accessRead,
	"GET /api/v1/pricing/attention":                               accessRead,
	"GET /api/v1/pricing/catalog":                                 accessRead,
	"GET /api/v1/pricing/models/{model}":                          accessRead,
	"GET /api/v1/pricing/sync-schedule":                           accessRead,
	"GET /api/v1/resources":                                       accessRead,
	"GET /api/v1/usage/events":                                    accessRead,
	"GET /api/v1/usage/events/{id}":                               accessRead,
	"GET /api/v1/usage/facets":                                    accessRead,
	"GET /api/v1/usage/ingest-status":                             accessRead,
	"GET /api/v1/usage/live":                                      accessRead,
	"GET /api/v1/usage/routing":                                   accessRead,

	// Operate: Admin and Operator.
	"PUT /api/v1/preferences/{key}":                                 accessOperate,
	"POST /api/v1/custom-icons":                                     accessOperate,
	"POST /api/v1/custom-icons/preview":                             accessOperate,
	"DELETE /api/v1/custom-icons/{id}":                              accessOperate,
	"PATCH /api/v1/custom-icons/{id}":                               accessOperate,
	"POST /api/v1/exchange-rates/refresh":                           accessOperate,
	"POST /api/v1/fonts/google":                                     accessOperate,
	"POST /api/v1/fonts/upload":                                     accessOperate,
	"DELETE /api/v1/fonts/{id}":                                     accessOperate,
	"POST /api/v1/instances/default/discover":                       accessOperate,
	"POST /api/v1/management/api-keys":                              accessOperate,
	"DELETE /api/v1/management/api-keys/{index}":                    accessOperate,
	"DELETE /api/v1/management/auth-files":                          accessOperate,
	"PUT /api/v1/management/auth-files/display-name":                accessOperate,
	"PATCH /api/v1/management/auth-files/excluded-models":           accessOperate,
	"PATCH /api/v1/management/auth-files/fields":                    accessOperate,
	"PATCH /api/v1/management/auth-files/model-aliases":             accessOperate,
	"POST /api/v1/management/auth-files/refresh":                    accessOperate,
	"PATCH /api/v1/management/auth-files/request-scoped-errors":     accessOperate,
	"PATCH /api/v1/management/auth-files/status":                    accessOperate,
	"POST /api/v1/management/auth-files/verify":                     accessOperate,
	"PUT /api/v1/management/client-key-aliases":                     accessOperate,
	"DELETE /api/v1/management/client-key-aliases/{fingerprint}":    accessOperate,
	"POST /api/v1/management/model-square/refresh-catalogs":         accessOperate,
	"POST /api/v1/management/oauth/callback":                        accessOperate,
	"DELETE /api/v1/management/oauth/session":                       accessOperate,
	"POST /api/v1/management/oauth/siwc/bind":                       accessOperate,
	"POST /api/v1/management/oauth/siwc/callback":                   accessOperate,
	"DELETE /api/v1/management/oauth/siwc/session":                  accessOperate,
	"GET /api/v1/management/oauth/siwc/status":                      accessOperate,
	"POST /api/v1/management/oauth/start":                           accessOperate,
	"GET /api/v1/management/oauth/status":                           accessOperate,
	"POST /api/v1/management/providers/balances/refresh":            accessOperate,
	"GET /api/v1/management/providers/pending-remaps":               accessOperate,
	"POST /api/v1/management/providers/pending-remaps/{id}/resolve": accessOperate,
	"PATCH /api/v1/management/providers/status":                     accessOperate,
	"PUT /api/v1/management/providers/{id}/name":                    accessOperate,
	"POST /api/v1/management/quota/clear-cooldown":                  accessOperate,
	"POST /api/v1/management/quota/redeem-credit":                   accessOperate,
	"POST /api/v1/management/quota/refresh":                         accessOperate,
	"POST /api/v1/management/quota/reset":                           accessOperate,
	"DELETE /api/v1/management/quota/warmup/runs":                   accessOperate,
	"POST /api/v1/management/quota/warmup/tasks":                    accessOperate,
	"DELETE /api/v1/management/quota/warmup/tasks/{id}":             accessOperate,
	"PUT /api/v1/management/quota/warmup/tasks/{id}":                accessOperate,
	"POST /api/v1/management/quota/warmup/tasks/{id}/run":           accessOperate,
	"PATCH /api/v1/management/routing":                              accessOperate,
	"DELETE /api/v1/management/routing/session-affinity":            accessOperate,
	"DELETE /api/v1/pricing/channels/{channel}":                     accessOperate,
	"PUT /api/v1/pricing/channels/{channel}":                        accessOperate,
	"DELETE /api/v1/pricing/models/{model}":                         accessOperate,
	"PUT /api/v1/pricing/models/{model}":                            accessOperate,
	"POST /api/v1/pricing/models/{model}/dismiss-candidate":         accessOperate,
	"POST /api/v1/pricing/models/{model}/price-unpriced":            accessOperate,
	"POST /api/v1/pricing/price-unpriced":                           accessOperate,
	"POST /api/v1/pricing/sync":                                     accessOperate,
	"PUT /api/v1/pricing/sync-schedule":                             accessOperate,
	"PATCH /api/v1/resources/{id}/override":                         accessOperate,
	"POST /api/v1/usage/ingest/refresh":                             accessOperate,

	// Audit: Admin and Auditor.
	"GET /api/v1/management/audit/export":                 accessAudit,
	"GET /api/v1/management/people":                       accessAudit,
	"PUT /api/v1/management/people/{id}/status":           accessAdmin,
	"DELETE /api/v1/management/people/{id}":               accessAdmin,
	"POST /api/v1/management/people/{id}/revoke-keys":     accessAdmin,
	"PUT /api/v1/management/people/{id}/gateway-identity": accessAdmin,
	"PUT /api/v1/management/client-key-owners":            accessAdmin,

	// Admin only.
	// Whoever sets where a connection or a credential sends its requests can receive everybody's
	// prompts, and a custom header can copy the caller's raw client key.
	"POST /api/v1/management/auth-files":               accessAdmin,
	"POST /api/v1/management/auth-files/vertex-import": accessAdmin,
	"POST /api/v1/management/providers":                accessAdmin,
	"POST /api/v1/management/providers/probe":          accessAdmin,
	"DELETE /api/v1/management/providers/{id}":         accessAdmin,
	"PUT /api/v1/management/providers/{id}":            accessAdmin,
	// Replaces the text of a client key, so its next holder is the caller's choice.
	"PUT /api/v1/management/api-keys/{index}": accessAdmin,
	// The guard does not run on /api/mcp: serveMCP admits only the management key.
	"DELETE /api/mcp":                                     accessAdmin,
	"GET /api/mcp":                                        accessAdmin,
	"POST /api/mcp":                                       accessAdmin,
	"POST /api/v1/agent/data-rows":                        accessAdmin,
	"GET /api/v1/agent/images/{id}":                       accessAdmin,
	"GET /api/v1/agent/mcp":                               accessAdmin,
	"GET /api/v1/agent/operations/{id}":                   accessAdmin,
	"POST /api/v1/agent/operations/{id}/decision":         accessAdmin,
	"POST /api/v1/agent/operations/{id}/oauth":            accessAdmin,
	"POST /api/v1/agent/run":                              accessAdmin,
	"GET /api/v1/agent/session":                           accessAdmin,
	"POST /api/v1/agent/session/reset":                    accessAdmin,
	"GET /api/v1/capabilities":                            accessAdmin,
	"POST /api/v1/capabilities/invoke":                    accessAdmin,
	"GET /api/v1/capabilities/operations/{id}":            accessAdmin,
	"GET /api/v1/management/auth-files/download":          accessAdmin,
	"GET /api/v1/management/config":                       accessAdmin,
	"PATCH /api/v1/management/config":                     accessAdmin,
	"GET /api/v1/management/config/backups":               accessAdmin,
	"POST /api/v1/management/config/backups":              accessAdmin,
	"PUT /api/v1/management/config/backups/settings":      accessAdmin,
	"DELETE /api/v1/management/config/backups/{id}":       accessAdmin,
	"GET /api/v1/management/config/backups/{id}":          accessAdmin,
	"POST /api/v1/management/config/backups/{id}/restore": accessAdmin,
	"GET /api/v1/management/config/source":                accessAdmin,
	"PUT /api/v1/management/config/source":                accessAdmin,
	"PUT /api/v1/management/config/{key}":                 accessAdmin,
	"GET /api/v1/management/cpa-credential":               accessAdmin,
	"GET /api/v1/management/github-token":                 accessAdmin,
	"PUT /api/v1/management/github-token":                 accessAdmin,
	"POST /api/v1/management/github-token/test":           accessAdmin,
	"DELETE /api/v1/management/logs":                      accessAdmin,
	"GET /api/v1/management/logs":                         accessAdmin,
	"GET /api/v1/management/logs/status":                  accessAdmin,
	"GET /api/v1/management/outbound-proxy":               accessAdmin,
	"PUT /api/v1/management/outbound-proxy":               accessAdmin,
	"GET /api/v1/management/plugin-store":                 accessAdmin,
	"POST /api/v1/management/plugin-store/{id}/install":   accessAdmin,
	"GET /api/v1/management/plugins":                      accessAdmin,
	"GET /api/v1/management/plugins/settings":             accessAdmin,
	"PUT /api/v1/management/plugins/settings":             accessAdmin,
	"DELETE /api/v1/management/plugins/{id}":              accessAdmin,
	"GET /api/v1/management/plugins/{id}/config":          accessAdmin,
	"PUT /api/v1/management/plugins/{id}/config":          accessAdmin,
	"POST /api/v1/management/plugins/{id}/models/refresh": accessAdmin,
	"PATCH /api/v1/management/plugins/{id}/enabled":       accessAdmin,
	// Sends a stored key to any address the caller names.
	"POST /api/v1/management/providers/pull-models":      accessAdmin,
	"POST /api/v1/management/ranking/register/complete":  accessAdmin,
	"DELETE /api/v1/management/ranking/register/pending": accessAdmin,
	"POST /api/v1/management/ranking/register/start":     accessAdmin,
	"POST /api/v1/management/ranking/reset":              accessAdmin,
	"PUT /api/v1/management/ranking/settings":            accessAdmin,
	"POST /api/v1/management/ranking/sync":               accessAdmin,
	"POST /api/v1/management/ranking/withdraw":           accessAdmin,
	"GET /api/v1/management/request-error-logs":          accessAdmin,
	"GET /api/v1/management/request-error-logs/{name}":   accessAdmin,
	"GET /api/v1/management/request-logs/{id}":           accessAdmin,
	"GET /api/v1/management/service-logs":                accessAdmin,
	// Carries the scalar settings of GET /api/v1/management/config.
	"GET /api/v1/management/state":                                               accessAdmin,
	"POST /api/v1/management/system/check-updates":                               accessAdmin,
	"PUT /api/v1/management/system/data-retention":                               accessAdmin,
	"GET /api/v1/management/system/database-backup-archives":                     accessAdmin,
	"POST /api/v1/management/system/database-backup-archives/inspect":            accessAdmin,
	"GET /api/v1/management/system/database-backup-archives/{key}/download":      accessAdmin,
	"POST /api/v1/management/system/database-backup-authorization":               accessAdmin,
	"DELETE /api/v1/management/system/database-backup-authorization/{id}":        accessAdmin,
	"GET /api/v1/management/system/database-backup-authorization/{id}":           accessAdmin,
	"POST /api/v1/management/system/database-backup-authorization/{id}/complete": accessAdmin,
	"GET /api/v1/management/system/database-backup-automation":                   accessAdmin,
	"PUT /api/v1/management/system/database-backup-automation":                   accessAdmin,
	"POST /api/v1/management/system/database-backup-automation/run":              accessAdmin,
	"POST /api/v1/management/system/database-backup-destinations/{id}/probe":     accessAdmin,
	"DELETE /api/v1/management/system/database-backup-jobs/{id}":                 accessAdmin,
	"GET /api/v1/management/system/database-backup-jobs/{id}":                    accessAdmin,
	"GET /api/v1/management/system/database-backup-recovery-profile":             accessAdmin,
	"GET /api/v1/management/system/database-backups":                             accessAdmin,
	"POST /api/v1/management/system/database-backups":                            accessAdmin,
	"GET /api/v1/management/system/database-backups/{id}/download":               accessAdmin,
	"POST /api/v1/management/system/database-restores":                           accessAdmin,
	"POST /api/v1/management/system/database-restores/{id}/apply":                accessAdmin,
	"GET /api/v1/management/system/diagnostics":                                  accessAdmin,
	"POST /api/v1/management/system/maintenance/checkpoint":                      accessAdmin,
	"POST /api/v1/management/system/maintenance/vacuum":                          accessAdmin,
	"POST /api/v1/management/system/updater/apply":                               accessAdmin,
	"POST /api/v1/playground/chat":                                               accessAdmin,
	"GET /api/v1/playground/models":                                              accessAdmin,
	"DELETE /api/v1/plugin-host/v0/management/*":                                 accessAdmin,
	"GET /api/v1/plugin-host/v0/management/*":                                    accessAdmin,
	"HEAD /api/v1/plugin-host/v0/management/*":                                   accessAdmin,
	"PATCH /api/v1/plugin-host/v0/management/*":                                  accessAdmin,
	"POST /api/v1/plugin-host/v0/management/*":                                   accessAdmin,
	"PUT /api/v1/plugin-host/v0/management/*":                                    accessAdmin,
	"GET /api/v1/plugin-host/v0/resource/plugins/*":                              accessAdmin,
	"GET /api/v1/plugin-host/v1/models":                                          accessAdmin,
	"DELETE /api/v1/plugin-host/v8/management/*":                                 accessAdmin,
	"GET /api/v1/plugin-host/v8/management/*":                                    accessAdmin,
	"HEAD /api/v1/plugin-host/v8/management/*":                                   accessAdmin,
	"PATCH /api/v1/plugin-host/v8/management/*":                                  accessAdmin,
	"POST /api/v1/plugin-host/v8/management/*":                                   accessAdmin,
	"PUT /api/v1/plugin-host/v8/management/*":                                    accessAdmin,
	"DELETE /api/v1/plugin-host/v8/management/plugin-routes/{id}/*":              accessAdmin,
	"GET /api/v1/plugin-host/v8/management/plugin-routes/{id}/*":                 accessAdmin,
	"HEAD /api/v1/plugin-host/v8/management/plugin-routes/{id}/*":                accessAdmin,
	"PATCH /api/v1/plugin-host/v8/management/plugin-routes/{id}/*":               accessAdmin,
	"POST /api/v1/plugin-host/v8/management/plugin-routes/{id}/*":                accessAdmin,
	"PUT /api/v1/plugin-host/v8/management/plugin-routes/{id}/*":                 accessAdmin,
	"GET /api/v1/usage/events/{id}/request-log":                                  accessAdmin,
	"GET /api/v1/{workspace:agent|playground}/runs/active":                       accessAdmin,
	"GET /api/v1/{workspace:agent|playground}/runs/{id}":                         accessAdmin,
	"POST /api/v1/{workspace:agent|playground}/runs/{id}/cancel":                 accessAdmin,
}
