package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/auth"
	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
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
		{access.RoleAuditor, http.MethodGet, "/api/v1/management/auth-files/download", http.StatusForbidden},
		{access.RoleOperator, http.MethodPut, "/api/v1/management/providers/openai-0", http.StatusForbidden},
		{access.RoleOperator, http.MethodGet, "/api/v1/management/audit/export", http.StatusForbidden},
		{access.RoleAuditor, http.MethodGet, "/api/v1/management/audit/export", http.StatusOK},
		{access.RoleOperator, http.MethodPost, "/api/v1/management/providers/pull-models", http.StatusForbidden},
		{access.RoleOperator, http.MethodPost, "/api/v1/management/providers", http.StatusForbidden},
		{access.RoleOperator, http.MethodDelete, "/api/v1/management/providers/openai-0", http.StatusForbidden},
		{access.RoleOperator, http.MethodPost, "/api/v1/management/providers/probe", http.StatusForbidden},
		{access.RoleOperator, http.MethodPut, "/api/v1/management/providers/openai-0/name", http.StatusOK},
		{access.RoleOperator, http.MethodPost, "/api/v1/management/auth-files", http.StatusForbidden},
		{access.RoleOperator, http.MethodPost, "/api/v1/management/auth-files/vertex-import", http.StatusForbidden},
		{access.RoleOperator, http.MethodPut, "/api/v1/management/api-keys/0", http.StatusForbidden},
		{access.RoleOperator, http.MethodPost, "/api/v1/management/api-keys", http.StatusOK},
		{access.RoleOperator, http.MethodPost, "/api/v1/management/plugins/logger/models/refresh", http.StatusForbidden},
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

func TestOnlyAnAdminChangesWhereACredentialSends(t *testing.T) {
	t.Parallel()
	handler := demoHandler(t, "")
	for _, probe := range []struct {
		role   access.Role
		field  string
		status int
	}{
		{access.RoleOperator, `"proxy_url":"http://operator.example:8080"`, http.StatusForbidden},
		{access.RoleOperator, `"proxy-url":""`, http.StatusForbidden},
		{access.RoleOperator, `"headers":{"Host":"operator.example"}`, http.StatusForbidden},
		{access.RoleOperator, `"headers":{"X-Note":""}`, http.StatusForbidden},
		{access.RoleOperator, `"headers":null`, http.StatusForbidden},
		// Past the role check: this handler has no CPA.
		{access.RoleOperator, `"priority":1`, http.StatusServiceUnavailable},
		{access.RoleAdmin, `"proxy_url":"http://proxy.example:8080"`, http.StatusServiceUnavailable},
		{access.RoleAdmin, `"headers":{"X-Note":"a"}`, http.StatusServiceUnavailable},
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

func TestOnlyAnAdminRefreshesPluginModels(t *testing.T) {
	t.Parallel()
	handler := demoHandler(t, "")
	for _, probe := range []struct {
		role   access.Role
		body   string
		status int
	}{
		{access.RoleOperator, `{"include_plugins":true}`, http.StatusForbidden},
		{access.RoleOperator, `{"plugin_id":"logger"}`, http.StatusForbidden},
		// Past the role check: this handler has no CPA.
		{access.RoleOperator, ``, http.StatusServiceUnavailable},
		{access.RoleOperator, `{"include_plugins":false}`, http.StatusServiceUnavailable},
		{access.RoleAdmin, `{"include_plugins":true}`, http.StatusServiceUnavailable},
		{access.RoleAdmin, `{"plugin_id":"logger"}`, http.StatusServiceUnavailable},
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/management/model-square/refresh-catalogs", strings.NewReader(probe.body))
		request = request.WithContext(access.WithActor(request.Context(), access.Actor{Kind: access.KindPerson, ID: "p-1", Role: probe.role}))
		recorder := httptest.NewRecorder()
		handler.refreshModelSquareCatalogs(recorder, request)
		if recorder.Code != probe.status || isRoleForbidden(recorder) != (probe.status == http.StatusForbidden) {
			t.Errorf("%s %s = %d %s, want %d", probe.role, probe.body, recorder.Code, recorder.Body, probe.status)
		}
	}
}

// peopleHandler is an ordinary install: the demo signs every visitor in.
func peopleHandler(t *testing.T) *Handler {
	t.Helper()
	handler := demoHandler(t, "")
	handler.cfg.IsDemoMode = false
	return handler
}

// signInAs stores a person with a role and returns their ID and the cookie of their session.
func signInAs(t *testing.T, handler *Handler, role access.Role) (string, *http.Cookie) {
	t.Helper()
	if handler.company == nil {
		handler.cfg.Company = &config.CompanyConfig{}
		handler.setUpCompanySignIn()
	}
	person, err := handler.people.SignIn(context.Background(), access.Person{
		Issuer: "https://id.example", Subject: t.Name() + string(role), Email: string(role) + "@example.test", Name: "Ana", Role: role,
		Settings: handler.company.Settings(),
	}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	if err := handler.auth.IssuePerson(recorder, person.ID); err != nil {
		t.Fatal(err)
	}
	return person.ID, recorder.Result().Cookies()[0]
}

func serveWith(handler http.Handler, cookie *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if cookie != nil {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func isRoleForbidden(recorder *httptest.ResponseRecorder) bool {
	return recorder.Code == http.StatusForbidden && strings.Contains(recorder.Body.String(), `"code":"role_forbidden"`)
}

func TestASessionGetsTheRoleOfItsPerson(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	handler := peopleHandler(t)
	router := handler.Router()
	_, auditor := signInAs(t, handler, access.RoleAuditor)
	_, operator := signInAs(t, handler, access.RoleOperator)

	if recorder := serveWith(router, auditor, http.MethodGet, "/api/v1/exchange-rates", ""); recorder.Code != http.StatusOK {
		t.Errorf("an Auditor reads: %d %s", recorder.Code, recorder.Body)
	}
	for _, probe := range []struct {
		name, method, path string
		cookie             *http.Cookie
	}{
		{"Auditor", http.MethodPut, "/api/v1/pricing/models/x", auditor},
		{"Operator", http.MethodGet, "/api/v1/management/config", operator},
		{"Operator", http.MethodPost, "/api/v1/agent/run", operator},
	} {
		if recorder := serveWith(router, probe.cookie, probe.method, probe.path, "{}"); !isRoleForbidden(recorder) {
			t.Errorf("%s %s %s = %d %s", probe.name, probe.method, probe.path, recorder.Code, recorder.Body)
		}
	}
	if _, ok := handler.capabilityPrincipal(requestWith(operator)); ok {
		t.Error("an Operator got the agent's principal")
	}

	disabledID, disabled := signInAs(t, handler, access.RoleAdmin)
	if _, err := handler.people.SetDisabled(ctx, disabledID, true); err != nil {
		t.Fatal(err)
	}
	deletedID, deleted := signInAs(t, handler, access.RoleUser)
	if err := handler.people.Delete(ctx, deletedID); err != nil {
		t.Fatal(err)
	}
	for name, cookie := range map[string]*http.Cookie{"disabled": disabled, "deleted": deleted} {
		if recorder := serveWith(router, cookie, http.MethodGet, "/api/v1/exchange-rates", ""); recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s person = %d %s", name, recorder.Code, recorder.Body)
		}
		if recorder := serveWith(router, cookie, http.MethodGet, "/api/auth/session", ""); !strings.Contains(recorder.Body.String(), `"authenticated":false`) {
			t.Errorf("the session of the %s person = %s", name, recorder.Body)
		}
	}

	demo := demoHandler(t, "")
	if recorder := serveWith(demo.Router(), nil, http.MethodGet, "/api/v1/exchange-rates", ""); recorder.Code != http.StatusOK {
		t.Errorf("a visitor of the demo = %d %s", recorder.Code, recorder.Body)
	}
}

// The people could not be loaded, for example because one row is broken.
func TestOnlyTheManagementKeyWorksWithoutPeople(t *testing.T) {
	t.Parallel()
	handler := peopleHandler(t)
	_, person := signInAs(t, handler, access.RoleAdmin)
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `UPDATE ui_preferences SET pref_value = '{"role":7}' WHERE pref_key GLOB 'access_person_*'`); err != nil {
		t.Fatal(err)
	}
	restarted := NewHandler(handler.cfg, handler.repo, handler.cipher, nil, handler.auth)
	issued := httptest.NewRecorder()
	if err := handler.auth.Issue(issued, auth.SessionLifetime); err != nil {
		t.Fatal(err)
	}
	for want, cookie := range map[int]*http.Cookie{http.StatusUnauthorized: person, http.StatusOK: issued.Result().Cookies()[0]} {
		if recorder := serveWith(restarted.Router(), cookie, http.MethodGet, "/api/v1/exchange-rates", ""); recorder.Code != want {
			t.Errorf("%d %s, want %d", recorder.Code, recorder.Body, want)
		}
	}
}

func requestWith(cookie *http.Cookie) *http.Request {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.AddCookie(cookie)
	return request
}

func TestPreferencesReplyHoldsNoPerson(t *testing.T) {
	t.Parallel()
	handler := peopleHandler(t)
	_, cookie := signInAs(t, handler, access.RoleAdmin)
	recorder := serveWith(handler.Router(), cookie, http.MethodGet, "/api/v1/preferences", "")
	if body := recorder.Body.String(); recorder.Code != http.StatusOK || strings.Contains(body, "access_person_") || strings.Contains(body, "@example.test") {
		t.Fatalf("%d %s", recorder.Code, body)
	}
}

func TestEveryPreferenceHasAClass(t *testing.T) {
	t.Parallel()
	forAdmins := []string{
		repository.PreferencePlaygroundSession, repository.PreferencePlaygroundPresets, repository.PreferenceAgentTarget,
		repository.PreferenceOMCPluginSource, repository.PreferenceUpdateCheck, repository.PreferenceLogFilters,
		repository.PreferenceServiceLogFilters,
	}
	for _, key := range forAdmins {
		if sharedPreferences[key] {
			t.Errorf("%s is shared", key)
		}
	}
	for key := range knownPreferences {
		if !sharedPreferences[key] && !slices.Contains(forAdmins, key) {
			t.Errorf("%s has no class; list it in role_projection.go or here", key)
		}
	}
	for key := range sharedPreferences {
		if !knownPreferences[key] {
			t.Errorf("%s is shared and not known", key)
		}
	}
}

func TestPreferencesFollowTheRole(t *testing.T) {
	t.Parallel()
	handler := peopleHandler(t)
	router := handler.Router()
	for _, key := range []string{repository.PreferencePlaygroundSession, repository.PreferenceUpdateCheck, repository.PreferenceTheme} {
		if err := handler.repo.PutPreference(t.Context(), key, `"stored"`); err != nil {
			t.Fatal(err)
		}
	}
	cookies := map[access.Role]*http.Cookie{}
	for _, role := range []access.Role{access.RoleAdmin, access.RoleOperator, access.RoleAuditor} {
		_, cookies[role] = signInAs(t, handler, role)
		var list PreferenceListResponseDTO
		if err := json.Unmarshal(serveWith(router, cookies[role], http.MethodGet, "/api/v1/preferences", "").Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		want := 1
		if role == access.RoleAdmin {
			want = 3
		}
		if len(list.Preferences) != want || list.Preferences[repository.PreferenceTheme] == nil {
			t.Errorf("%s lists %v", role, list.Preferences)
		}
		if recorder := serveWith(router, cookies[role], http.MethodGet, "/api/v1/preferences/playground_session", ""); isRoleForbidden(recorder) != (role != access.RoleAdmin) {
			t.Errorf("%s reads the Playground: %d %s", role, recorder.Code, recorder.Body)
		}
	}
	for _, probe := range []struct {
		role      access.Role
		key, body string
		isAllowed bool
	}{
		{access.RoleOperator, repository.PreferenceTheme, `"dark"`, true},
		{access.RoleOperator, repository.PreferenceUpdateCheck, `{}`, false},
		{access.RoleAuditor, repository.PreferenceTheme, `"dark"`, false},
	} {
		recorder := serveWith(router, cookies[probe.role], http.MethodPut, "/api/v1/preferences/"+probe.key, probe.body)
		if (recorder.Code == http.StatusOK) != probe.isAllowed || isRoleForbidden(recorder) == probe.isAllowed {
			t.Errorf("%s writes %s: %d %s", probe.role, probe.key, recorder.Code, recorder.Body)
		}
	}
}

func TestQuotaPoliciesAreAudited(t *testing.T) {
	t.Parallel()
	handler := peopleHandler(t)
	router := handler.Router()
	_, operator := signInAs(t, handler, access.RoleOperator)
	put := func(key, body string) *httptest.ResponseRecorder {
		return serveWith(router, operator, http.MethodPut, "/api/v1/preferences/"+key, body)
	}
	const pause, refresh = `{"weekly_max_used_percent":90}`, `{"interval_minutes":60,"refresh_on_reset":true}`
	for key, body := range map[string]string{repository.PreferenceQuotaAutoPause: pause, repository.PreferenceQuotaAutoRefresh: refresh, repository.PreferenceUpdateDismissals: `{"omc":"v9.9.9"}`} {
		if recorder := put(key, body); recorder.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", key, recorder.Code, recorder.Body)
		}
		events, err := handler.repo.ListAuditEvents(t.Context(), 2)
		if err != nil || len(events) != 2 {
			t.Fatalf("events %+v, %v", events, err)
		}
		for index, result := range []string{"success", "attempt"} {
			event := events[index]
			if event.Action != "preference.update" || event.TargetID != key || event.Result != result || strings.Contains(fmt.Sprint(event.Details), "percent") {
				t.Errorf("event %d of %s: %+v", index, key, event)
			}
		}
	}
	_, admin := signInAs(t, handler, access.RoleAdmin)
	if recorder := serveWith(router, admin, http.MethodPut, "/api/v1/preferences/"+repository.PreferenceUpdateCheck, `{"interval_minutes":60,"auto_update_omc":true}`); recorder.Code != http.StatusOK {
		t.Fatalf("automatic updates: %d %s", recorder.Code, recorder.Body)
	}
	if events, err := handler.repo.ListAuditEvents(t.Context(), 1); err != nil || len(events) != 1 || events[0].TargetID != repository.PreferenceUpdateCheck ||
		events[0].Details["auto_update_omc"] != true || events[0].Details["auto_update_cpa"] != false {
		t.Fatalf("automatic updates recorded %+v, %v", events, err)
	}
	latest := func() repository.AuditEvent {
		t.Helper()
		events, err := handler.repo.ListAuditEvents(t.Context(), 1)
		if err != nil || len(events) != 1 {
			t.Fatalf("events %+v, %v", events, err)
		}
		return events[0]
	}
	before := latest()
	if recorder := put(repository.PreferenceTheme, `"dark"`); recorder.Code != http.StatusOK || latest().ID != before.ID {
		t.Fatalf("the theme: %d, recorded %+v", recorder.Code, latest())
	}
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `
		CREATE TRIGGER refuse_preferences BEFORE INSERT ON ui_preferences BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if recorder := put(repository.PreferenceQuotaAutoPause, `{}`); recorder.Code != http.StatusInternalServerError || latest().Result != "failure" {
		t.Fatalf("a failed write: %d, recorded %+v", recorder.Code, latest())
	}
	if !handler.quotaAutoPause.policyMu.TryLock() {
		t.Fatal("a failed write kept the policy locked")
	}
	handler.quotaAutoPause.policyMu.Unlock()
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `DROP TRIGGER refuse_preferences; DROP TABLE audit_events`); err != nil {
		t.Fatal(err)
	}
	if recorder := put(repository.PreferenceQuotaAutoPause, `{}`); recorder.Code != http.StatusInternalServerError {
		t.Fatalf("saved without a record: %d %s", recorder.Code, recorder.Body)
	}
	if stored, _, _ := handler.repo.GetPreference(t.Context(), repository.PreferenceQuotaAutoPause); stored != pause {
		t.Fatalf("stored %s", stored)
	}
}
