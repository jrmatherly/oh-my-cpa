package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/auth"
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

// A row for a route that skips the guard would claim a protection that is not there.
func TestEveryGuardedRouteNeedsASignIn(t *testing.T) {
	t.Parallel()
	handler := demoHandler(t, "")
	handler.cfg.IsDemoMode = false // the demo signs every visitor in
	router := handler.routes()
	parameter := regexp.MustCompile(`\{[^}]*\}|\*`)
	for route, roles := range rolePolicy {
		if len(roles) == 0 {
			continue
		}
		method, pattern, _ := strings.Cut(route, " ")
		path := parameter.ReplaceAllString(strings.ReplaceAll(pattern, "{workspace:agent|playground}", "agent"), "x")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(method, path, nil))
		if recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s answers %d without a sign-in", route, recorder.Code)
		}
	}
}

// The management key may call every guarded route, so only a public pattern, where the guard
// lets nobody through, shows that both ways to sign in ask the table.
func TestSignInAsksTheRolePolicy(t *testing.T) {
	t.Parallel()
	handler := demoHandler(t, "")
	handler.cfg.IsDemoMode = false // the demo refuses a bearer
	issued := httptest.NewRecorder()
	if err := handler.auth.Issue(issued, auth.SessionLifetime); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Get("/*", func(http.ResponseWriter, *http.Request) {})
	routeContext := chi.NewRouteContext()
	routeContext.Routes = router
	for name, header := range map[string][2]string{
		"session": {"Cookie", issued.Result().Cookies()[0].String()},
		"bearer":  {"Authorization", "Bearer demo-fixture-management-key"},
	} {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/capabilities", nil)
		request = request.WithContext(context.WithValue(request.Context(), chi.RouteCtxKey, routeContext))
		request.Header.Set(header[0], header[1])
		recorder := httptest.NewRecorder()
		handler.requireConsoleOrCapability(http.NotFoundHandler()).ServeHTTP(recorder, request)
		if recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(), `"code":"role_forbidden"`) {
			t.Errorf("%s: %d %s", name, recorder.Code, recorder.Body)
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
		{access.RoleAuditor, http.MethodGet, "/api/events", http.StatusForbidden},
		{access.RoleAuditor, http.MethodGet, "/api/v1/management/providers?include_keys=true", http.StatusForbidden},
		{access.RoleAuditor, http.MethodGet, "/api/v1/management/auth-files/download", http.StatusForbidden},
		{access.RoleOperator, http.MethodPut, "/api/v1/management/providers/openai-0", http.StatusForbidden},
		{access.RoleOperator, http.MethodGet, "/api/v1/preferences/playground_session", http.StatusForbidden},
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

func TestOnlyAnAdminChangesACredentialProxy(t *testing.T) {
	t.Parallel()
	handler := demoHandler(t, "")
	for _, probe := range []struct {
		role   access.Role
		field  string
		status int
	}{
		{access.RoleOperator, `"proxy_url":"http://operator.example:8080"`, http.StatusForbidden},
		{access.RoleOperator, `"proxy-url":""`, http.StatusForbidden},
		// Past the role check: this handler has no CPA.
		{access.RoleOperator, `"priority":1`, http.StatusServiceUnavailable},
		{access.RoleAdmin, `"proxy_url":"http://proxy.example:8080"`, http.StatusServiceUnavailable},
	} {
		request := httptest.NewRequest(http.MethodPatch, "/api/v1/management/auth-files/fields", strings.NewReader(`{"name":"a.json",`+probe.field+`}`))
		request = request.WithContext(access.WithActor(request.Context(), access.Actor{Kind: access.KindPerson, ID: "p-1", Role: probe.role}))
		recorder := httptest.NewRecorder()
		handler.patchManagementAuthFileFields(recorder, request)
		isRefused := probe.status == http.StatusForbidden
		// A handler that refuses and then carries on writes a second JSON object.
		if recorder.Code != probe.status || !json.Valid(recorder.Body.Bytes()) || strings.Contains(recorder.Body.String(), `"code":"role_forbidden"`) != isRefused {
			t.Errorf("%s %s = %d %s, want %d", probe.role, probe.field, recorder.Code, recorder.Body, probe.status)
		}
	}
}
