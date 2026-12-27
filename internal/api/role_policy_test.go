package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
)

// Fails when a route is added, by us or by upstream, and nobody classified it.
func TestRolePolicyMatchesTheRouter(t *testing.T) {
	t.Parallel()
	for _, basePath := range []string{"/", "/omc"} {
		registered := map[string]bool{}
		if err := chi.Walk(demoHandler(t, basePath).routes(), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
			registered[method+" "+stripBasePath(basePath, route)] = true
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		for route := range registered {
			if _, ok := rolePolicy[route]; !ok {
				t.Errorf("base path %s: %s has no role; classify it in role_policy.go", basePath, route)
			}
		}
		for route := range rolePolicy {
			if !registered[route] {
				t.Errorf("base path %s: role_policy.go classifies %s, which the router does not serve", basePath, route)
			}
		}
	}
}

// The management key is an Admin, so this is what keeps an install without company sign-in as
// it was. It also catches a guarded route that is classified as public, because the guard
// lets nobody through there.
func TestEveryGuardedRouteAllowsAdmin(t *testing.T) {
	t.Parallel()
	for route, roles := range rolePolicy {
		_, path, _ := strings.Cut(route, " ")
		isUnguarded := !strings.HasPrefix(path, "/api/") || path == "/api/healthz" || strings.HasPrefix(path, "/api/auth/")
		if !isUnguarded && !slices.Contains(roles, access.RoleAdmin) {
			t.Errorf("%s refuses an Admin", route)
		}
	}
}

func TestRoleGuard(t *testing.T) {
	t.Parallel()
	probes := []struct {
		role         access.Role
		method, path string
		status       int
	}{
		{access.RoleOperator, http.MethodPut, "/api/v1/pricing/models/openai%2Fgpt-5", http.StatusOK},
		{access.RoleAuditor, http.MethodPut, "/api/v1/pricing/models/openai%2Fgpt-5", http.StatusForbidden},
		{access.RoleOperator, http.MethodPut, "/api/v1/management/config/source", http.StatusForbidden},
		{access.RoleAuditor, http.MethodGet, "/api/v1/management/state", http.StatusForbidden},
		{access.RoleAuditor, http.MethodGet, "/api/v1/events", http.StatusForbidden},
		{access.RoleOperator, http.MethodGet, "/api/v1/management/audit/export", http.StatusForbidden},
		{access.RoleAuditor, http.MethodGet, "/api/v1/management/audit/export", http.StatusOK},
		{access.RoleAuditor, http.MethodGet, "/api/v1/management/api-keys?include_keys=true", http.StatusForbidden},
		{access.RoleOperator, http.MethodPost, "/api/v1/management/providers/pull-models", http.StatusForbidden},
		{access.RoleUser, http.MethodGet, "/api/v1/management/dashboard", http.StatusForbidden},
		{access.RoleOperator, http.MethodGet, "/api/v1/no/such", http.StatusForbidden},
		{access.RoleAdmin, http.MethodGet, "/api/v1/no/such", http.StatusOK},
		{"", http.MethodGet, "/api/v1/management/dashboard", http.StatusForbidden},
	}
	for _, basePath := range []string{"", "/omc"} {
		handler := demoHandler(t, basePath)
		routeContext := chi.NewRouteContext()
		routeContext.Routes = handler.routes()
		for _, probe := range probes {
			request := httptest.NewRequest(probe.method, basePath+probe.path, nil)
			request = request.WithContext(context.WithValue(request.Context(), chi.RouteCtxKey, routeContext))
			actor := access.Actor{Kind: access.KindPerson, ID: "p-1", Role: probe.role}
			isServed, served := false, access.Actor{}
			next := http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
				isServed, served = true, access.ActorFrom(request.Context())
			})
			recorder := httptest.NewRecorder()
			handler.serveAs(actor, next, recorder, request)

			name := string(probe.role) + " " + probe.method + " " + basePath + probe.path
			isAllowed := probe.status == http.StatusOK
			if recorder.Code != probe.status || isServed != isAllowed {
				t.Errorf("%s = %d, reached the handler: %t; want %d", name, recorder.Code, isServed, probe.status)
			}
			if isAllowed && served != actor {
				t.Errorf("%s was served as %+v, want %+v", name, served, actor)
			}
			if !isAllowed && !strings.Contains(recorder.Body.String(), `"code":"role_forbidden"`) {
				t.Errorf("%s was refused without the code: %s", name, recorder.Body)
			}
		}
	}
}
