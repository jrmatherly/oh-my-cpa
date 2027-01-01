package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/auth"
	"github.com/oh-my-cpa/oh-my-cpa/internal/auth/oidctest"
	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

// companyConsole is a console with company sign-in, the provider behind it and what it logged.
func companyConsole(t *testing.T) (*Handler, http.Handler, *oidctest.Provider, *bytes.Buffer) {
	t.Helper()
	provider := oidctest.New(t)
	handler := peopleHandler(t)
	log := &bytes.Buffer{}
	handler.logger = slog.New(slog.NewTextHandler(log, nil))
	handler.cfg.BasePath, handler.cfg.PublicURL = "/omc", "https://omc.example.test"
	handler.cfg.Company = &config.CompanyConfig{
		Issuer: provider.URL, ClientID: oidctest.ClientID, ClientSecret: oidctest.ClientSecret, Scopes: []string{"openid"},
		GroupsClaim: "groups", EmailClaim: "email", AdminGroups: []string{"admins"}, OperatorGroups: []string{"ops"},
	}
	manager, err := auth.New("management-key", handler.cfg.BasePath, handler.cfg.PublicURL)
	if err != nil {
		t.Fatal(err)
	}
	handler.auth = manager
	handler.setUpCompanySignIn()
	return handler, handler.Router(), provider, log
}

// testBrowser keeps cookies by path, as a browser does.
type testBrowser struct {
	router  http.Handler
	cookies map[string]*http.Cookie
}

func newTestBrowser(router http.Handler) *testBrowser {
	return &testBrowser{router: router, cookies: map[string]*http.Cookie{}}
}

func (b *testBrowser) do(method, target string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, nil)
	request.Host = "attacker.example.test" // nothing may be built from it
	if method != http.MethodGet {
		request.Header.Set("Origin", "http://"+request.Host)
	}
	for _, cookie := range b.cookies {
		if strings.HasPrefix(request.URL.Path, cookie.Path) {
			request.AddCookie(cookie)
		}
	}
	recorder := httptest.NewRecorder()
	b.router.ServeHTTP(recorder, request)
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.MaxAge < 0 || cookie.Value == "" {
			delete(b.cookies, cookie.Name)
		} else {
			b.cookies[cookie.Name] = cookie
		}
	}
	return recorder
}

const companyStart, companyCallback = "/omc/api/auth/oidc/start", "/omc/api/auth/oidc/callback"

func (b *testBrowser) start(t *testing.T, returnTo string) string {
	t.Helper()
	reply := b.do(http.MethodGet, companyStart+"?return_to="+url.QueryEscape(returnTo))
	if reply.Code != http.StatusFound {
		t.Fatalf("start = %d %s", reply.Code, reply.Body)
	}
	return reply.Header().Get("Location")
}

func (b *testBrowser) signIn(t *testing.T, provider *oidctest.Provider, returnTo string) *httptest.ResponseRecorder {
	t.Helper()
	return b.do(http.MethodGet, companyCallback+"?"+provider.Authorize(t, b.start(t, returnTo)).Encode())
}

func (b *testBrowser) session() string {
	return b.do(http.MethodGet, "/omc/api/auth/session").Body.String()
}

func TestCompanySignInRoutes(t *testing.T) {
	t.Parallel()
	_, router, provider, log := companyConsole(t)
	provider.Says(map[string]any{"groups": "ops", "name": "Ana", "email": "ana@example.test"})
	browser := newTestBrowser(router)

	location, _ := url.Parse(browser.start(t, "/omc/usage/events?a=1#x"))
	if got := location.Query().Get("redirect_uri"); got != "https://omc.example.test"+companyCallback {
		t.Errorf("redirect address = %q", got)
	}
	attempt := browser.cookies[signInCookie]
	if attempt.SameSite != http.SameSiteLaxMode || !attempt.HttpOnly || !attempt.Secure || attempt.Path != "/omc/api/auth/oidc/" {
		t.Errorf("attempt cookie = %+v", attempt)
	}

	page := browser.signIn(t, provider, `/omc/usage/events?a="><script>#x`)
	body := page.Body.String()
	if page.Code != http.StatusOK || page.Header().Get("Cache-Control") != "no-store" || !strings.Contains(body, `<meta http-equiv="refresh" content="0;url=/omc/usage/events?a=&#34;&gt;&lt;script&gt;#x">`) || strings.Contains(body, "<script>") {
		t.Errorf("page = %d %v\n%s", page.Code, page.Header(), body)
	}
	if session := browser.cookies["omc_session"]; session == nil || session.SameSite != http.SameSiteStrictMode {
		t.Errorf("session cookie = %+v", session)
	}
	if browser.cookies[signInCookie] != nil {
		t.Error("the attempt outlived its callback")
	}
	if session := browser.session(); !strings.Contains(session, `"role":"operator"`) || !strings.Contains(session, `"name":"Ana"`) {
		t.Errorf("session = %s", session)
	}
	if strings.Contains(log.String(), "ana@example.test") {
		t.Errorf("the log names the person:\n%s", log)
	}
	if got := publicConsoleURL(config.Config{PublicURL: "https://omc.example.test/"}, companyCallbackPath); got != "https://omc.example.test/api/auth/oidc/callback" {
		t.Errorf("redirect address without a base path = %q", got)
	}
}

func TestCompanySignInReturnsOnlyToTheConsole(t *testing.T) {
	for value, want := range map[string]string{
		"/omc/dashboard":                     "/omc/dashboard",
		"/omc/usage/events?a=..#b":           "/omc/usage/events?a=..#b",
		"/omc":                               "/omc",
		"":                                   "/omc/",
		"/other":                             "/omc/",
		"/omcx":                              "/omc/",
		"//evil.example":                     "/omc/",
		`/\evil.example`:                     "/omc/",
		"/\t/evil.example":                   "/omc/",
		"https://evil.example":               "/omc/",
		"/omc/../other":                      "/omc/",
		"https://evil.example/omc/x":         "/omc/",
		"//evil.example/omc/x":               "/omc/",
		"/omc/./api/v1/x":                    "/omc/",
		"/omc/%2e/api/v1/x":                  "/omc/",
		"/omc/%2e%2e/other":                  "/omc/",
		"/omc/api/v1/management/config":      "/omc/",
		"/omc/api":                           "/omc/",
		"/omc/" + strings.Repeat("a", 1_024): "/omc/",
	} {
		if got := consoleReturnPath("/omc", value); got != want {
			t.Errorf("%q leads to %q, want %q", value, got, want)
		}
	}
	for value, want := range map[string]string{"/dashboard": "/dashboard", "//evil.example": "/", "/api/v1/x": "/"} {
		if got := consoleReturnPath("", value); got != want {
			t.Errorf("without a base path %q leads to %q, want %q", value, got, want)
		}
	}
}

// tooManyGroups is how Entra ID says that a person's groups do not fit into the token.
var tooManyGroups = map[string]any{
	"_claim_names": map[string]string{"groups": "src1"}, "_claim_sources": map[string]any{"src1": map[string]string{"endpoint": "https://graph.example.test"}},
}

func TestCompanySignInRefusals(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		says      map[string]any
		prepare   func(t *testing.T, handler *Handler, provider *oidctest.Provider)
		code      string
		groups    string // in the session reply
		isAudited bool
	}{
		"no role":          {says: map[string]any{"groups": []string{"sales"}, "name": "Ana Example", "email": "ana@example.test"}, code: "no_role", groups: `"groups":["sales"]`, isAudited: true},
		"too many groups":  {says: tooManyGroups, code: "groups_overage", isAudited: true},
		"no groups":        {code: "groups_missing", isAudited: true},
		"token for others": {says: map[string]any{"aud": "other"}, code: "token_invalid"},
		"disabled": {says: map[string]any{"groups": "ops"}, code: "person_disabled", isAudited: true, prepare: func(t *testing.T, handler *Handler, provider *oidctest.Provider) {
			person, err := handler.people.SignIn(t.Context(), access.Person{Issuer: provider.URL, Subject: "subject-1", Role: access.RoleOperator}, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := handler.people.SetDisabled(t.Context(), person.ID, true); err != nil {
				t.Fatal(err)
			}
		}},
		"people not loaded": {says: map[string]any{"groups": "ops"}, code: "internal", prepare: func(_ *testing.T, handler *Handler, _ *oidctest.Provider) {
			handler.people = nil
		}},
	} {
		t.Run(name, func(t *testing.T) {
			handler, router, provider, log := companyConsole(t)
			provider.Says(test.says)
			if test.prepare != nil {
				test.prepare(t, handler, provider)
			}
			browser := newTestBrowser(router)
			reply := browser.signIn(t, provider, "/omc/trends")
			if reply.Code != http.StatusSeeOther || reply.Header().Get("Location") != "/omc/trends" || browser.cookies["omc_session"] != nil {
				t.Errorf("reply = %d %v", reply.Code, reply.Header())
			}
			first, second := browser.session(), browser.session()
			if !strings.Contains(first, `"code":"`+test.code+`"`) || !strings.Contains(first, test.groups) || strings.Contains(second, "sign_in_error") {
				t.Errorf("session replies = %s then %s", first, second)
			}
			for _, private := range []string{"sales", "Ana Example", "ana@example.test", "subject-1"} {
				if strings.Contains(log.String(), private) {
					t.Errorf("the log holds %q:\n%s", private, log)
				}
			}
			events, err := handler.repo.ListAuditEvents(t.Context(), 10)
			if err != nil {
				t.Fatal(err)
			}
			if test.isAudited != (len(events) == 1) {
				t.Fatalf("events = %+v", events)
			}
			if test.isAudited {
				if event := events[0]; event.Action != "auth.login" || event.Result != "failure" || event.Details["code"] != test.code || event.Details["actor"] != nil || strings.Contains(fmt.Sprint(event.Details), "ana@example.test") {
					t.Errorf("event = %+v", event)
				}
			}
		})
	}
}

func TestCompanySignInErrorFitsACookie(t *testing.T) {
	t.Parallel()
	_, router, provider, _ := companyConsole(t)
	var groups []string
	for i := range 40 {
		groups = append(groups, fmt.Sprint(i, strings.Repeat("\u754c", 100)))
	}
	provider.Says(map[string]any{"groups": groups})
	browser := newTestBrowser(router)
	browser.signIn(t, provider, "/omc/")
	if size := len(browser.cookies[signInErrorCookie].Value); size == 0 || size > 3_500 {
		t.Errorf("the cookie has %d bytes", size)
	}
	if session := browser.session(); !strings.Contains(session, "0\u754c") || strings.Contains(session, strings.Repeat("\u754c", 65)) {
		t.Errorf("session = %s", session)
	}
}

func TestTwoCompanySignInsInOneBrowser(t *testing.T) {
	t.Parallel()
	_, router, provider, _ := companyConsole(t)
	provider.Says(map[string]any{"groups": "ops"})
	browser := newTestBrowser(router)
	first := provider.Authorize(t, browser.start(t, "/omc/"))
	second := provider.Authorize(t, browser.start(t, "/omc/"))
	browser.do(http.MethodGet, companyCallback+"?"+first.Encode())
	if session := browser.session(); !strings.Contains(session, `"code":"sign_in_expired"`) {
		t.Errorf("the older sign-in: %s", session)
	}
	for _, want := range []string{`"authenticated":true`, `"authenticated":true`} {
		browser.do(http.MethodGet, companyCallback+"?"+second.Encode())
		if session := browser.session(); !strings.Contains(session, want) {
			t.Errorf("the newer sign-in: %s", session)
		}
	}
	if provider.Hits("/token") != 1 {
		t.Errorf("the provider was asked for %d tokens", provider.Hits("/token"))
	}
}

func TestCompanySignInNeedsItsAuditEvent(t *testing.T) {
	t.Parallel()
	handler, router, provider, _ := companyConsole(t)
	provider.Says(map[string]any{"groups": "admins", "name": "Ana"})
	browser := newTestBrowser(router)
	browser.signIn(t, provider, "/omc/")
	events, err := handler.repo.ListAuditEvents(t.Context(), 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %v, %v", events, err)
	}
	actor, _ := events[0].Details["actor"].(map[string]any)
	if events[0].Result != "success" || events[0].Details["method"] != "company" || actor["name"] != "Ana" || actor["role"] != "admin" {
		t.Errorf("event = %+v", events[0])
	}

	provider.Says(map[string]any{"groups": "ops"})
	browser.signIn(t, provider, "/omc/")
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `DROP TABLE audit_events`); err != nil {
		t.Fatal(err)
	}
	provider.Says(map[string]any{"groups": "admins"})
	other := newTestBrowser(router)
	other.signIn(t, provider, "/omc/")
	if session := other.session(); other.cookies["omc_session"] != nil || !strings.Contains(session, `"code":"internal"`) {
		t.Errorf("a sign-in without its audit event: %s", session)
	}
	if session := browser.session(); !strings.Contains(session, `"role":"operator"`) {
		t.Errorf("an open session got a role that no audit event names: %s", session)
	}
}

func TestFailedCompanySignInsAreBounded(t *testing.T) {
	t.Parallel()
	handler, router, provider, _ := companyConsole(t)
	provider.Says(map[string]any{"groups": "sales"})
	browser := newTestBrowser(router)
	var last string
	for range 10 {
		browser.signIn(t, provider, "/omc/")
		last = browser.session()
	}
	if !strings.Contains(last, `"code":"too_many_attempts"`) {
		t.Errorf("session = %s", last)
	}
	events, err := handler.repo.ListAuditEvents(t.Context(), 100)
	if err != nil || len(events) != 5 {
		t.Errorf("%d audit events, %v", len(events), err)
	}
	if handler.limiter.isLocked("192.0.2.1") {
		t.Error("failed company sign-ins locked the management key")
	}
	// Somebody who has a role by now gets in at once.
	provider.Says(map[string]any{"groups": "ops"})
	browser.signIn(t, provider, "/omc/")
	if session := browser.session(); !strings.Contains(session, `"authenticated":true`) {
		t.Errorf("session = %s", session)
	}
}

func TestLosingEveryGroupEndsOpenSessions(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		says     map[string]any
		failures int // failed sign-ins before it, which lock the person
		isOpen   bool
	}{
		"an empty list":                 {says: map[string]any{"groups": []string{}}},
		"no groups claim":               {},
		"a person who failed too often": {says: map[string]any{"groups": []string{}}, failures: 5},
		"too many groups say nothing":   {says: tooManyGroups, isOpen: true},
	} {
		_, router, provider, _ := companyConsole(t)
		provider.Says(map[string]any{"groups": "ops"})
		old := newTestBrowser(router)
		old.signIn(t, provider, "/omc/")
		provider.Says(tooManyGroups)
		for range test.failures {
			newTestBrowser(router).signIn(t, provider, "/omc/")
		}
		provider.Says(test.says)
		newTestBrowser(router).signIn(t, provider, "/omc/")
		if session := old.session(); strings.Contains(session, `"authenticated":true`) != test.isOpen {
			t.Errorf("%s: %s", name, session)
		}
	}
}

func TestCompanySignInsWaitForASlot(t *testing.T) {
	t.Parallel()
	handler, router, provider, _ := companyConsole(t)
	provider.Says(map[string]any{"groups": "ops"})
	browser := newTestBrowser(router)
	callback := provider.Authorize(t, browser.start(t, "/omc/"))
	for range cap(handler.companySlots) {
		handler.companySlots <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	request := httptest.NewRequestWithContext(ctx, http.MethodGet, companyCallback+"?"+callback.Encode(), nil)
	request.AddCookie(browser.cookies[signInCookie])
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusSeeOther || provider.Hits("/token") != 0 {
		t.Errorf("reply = %d after %d token requests", recorder.Code, provider.Hits("/token"))
	}
}

func TestAVisitorCannotFillTheLog(t *testing.T) {
	t.Parallel()
	_, router, _, log := companyConsole(t)
	browser := newTestBrowser(router)
	location, _ := url.Parse(browser.start(t, "/omc/"))
	attempt := browser.cookies[signInCookie]
	for range 50 {
		browser.cookies[signInCookie] = attempt
		browser.do(http.MethodGet, companyCallback+"?error=access_denied&state="+url.QueryEscape(location.Query().Get("state")))
	}
	if lines := strings.Count(log.String(), "company sign-in failed"); lines != 1 {
		t.Errorf("%d log lines", lines)
	}
}

func TestSigningOutEndsEverySessionOfThePerson(t *testing.T) {
	t.Parallel()
	_, router, provider, _ := companyConsole(t)
	provider.Says(map[string]any{"groups": "ops"})
	here, elsewhere := newTestBrowser(router), newTestBrowser(router)
	here.signIn(t, provider, "/omc/")
	elsewhere.signIn(t, provider, "/omc/")
	if reply := here.do(http.MethodPost, "/omc/api/auth/logout"); reply.Code != http.StatusOK || here.cookies["omc_session"] != nil {
		t.Fatalf("logout = %d %s", reply.Code, reply.Body)
	}
	if session := elsewhere.session(); !strings.Contains(session, `"authenticated":false`) {
		t.Errorf("the other browser: %s", session)
	}
}

func TestAFailedSignOutCanBeRepeated(t *testing.T) {
	t.Parallel()
	handler, router, provider, _ := companyConsole(t)
	provider.Says(map[string]any{"groups": "ops"})
	here, elsewhere := newTestBrowser(router), newTestBrowser(router)
	here.signIn(t, provider, "/omc/")
	elsewhere.signIn(t, provider, "/omc/")
	if _, err := handler.repo.SQL().Exec(`CREATE TRIGGER reject_sign_out BEFORE UPDATE ON ui_preferences BEGIN SELECT RAISE(FAIL, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	// While the other sessions are open, no reply may say that the person is signed out.
	for range 2 {
		if reply := here.do(http.MethodPost, "/omc/api/auth/logout"); reply.Code != http.StatusInternalServerError {
			t.Errorf("logout = %d %s", reply.Code, reply.Body)
		}
	}
	if _, err := handler.repo.SQL().Exec(`DROP TRIGGER reject_sign_out`); err != nil {
		t.Fatal(err)
	}
	if reply := here.do(http.MethodPost, "/omc/api/auth/logout"); reply.Code != http.StatusOK {
		t.Errorf("logout = %d %s", reply.Code, reply.Body)
	}
	if session := elsewhere.session(); !strings.Contains(session, `"authenticated":false`) {
		t.Errorf("the other browser: %s", session)
	}
}

func TestWithoutCompanySignIn(t *testing.T) {
	t.Parallel()
	handler, router, provider, _ := companyConsole(t)
	provider.Says(map[string]any{"groups": "ops"})
	browser := newTestBrowser(router)
	browser.signIn(t, provider, "/omc/")
	if page := browser.do(http.MethodGet, "/omc/").Body.String(); !strings.Contains(page, `"companySignIn":"https://omc.example.test/omc/api/auth/oidc/start"`) {
		t.Error("the page does not name the start of a company sign-in")
	}

	handler.cfg.Company, handler.company = nil, nil
	if session := browser.session(); !strings.Contains(session, `"authenticated":false`) {
		t.Errorf("a company session outlived the setting: %s", session)
	}
	for _, path := range []string{companyStart, companyCallback} {
		if reply := browser.do(http.MethodGet, path); reply.Code != http.StatusNotFound {
			t.Errorf("%s = %d", path, reply.Code)
		}
	}
	if page := browser.do(http.MethodGet, "/omc/").Body.String(); !strings.Contains(page, `"companySignIn":""`) {
		t.Error("the page still offers a company sign-in")
	}
}

func TestChangedSettingsEndCompanySessions(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		change func(company *config.CompanyConfig)
		isOpen bool
	}{
		"nothing, after a restart": {change: func(*config.CompanyConfig) {}, isOpen: true},
		"a new client secret":      {change: func(company *config.CompanyConfig) { company.ClientSecret = "other" }, isOpen: true},
		"a group lost its role":    {change: func(company *config.CompanyConfig) { company.AdminGroups = []string{"owners"} }},
		"another claim":            {change: func(company *config.CompanyConfig) { company.GroupsClaim = "roles" }},
		"another client":           {change: func(company *config.CompanyConfig) { company.ClientID = "other" }},
		"another provider":         {change: func(company *config.CompanyConfig) { company.Issuer = "https://id.example.test" }},
	} {
		handler, router, provider, _ := companyConsole(t)
		provider.Says(map[string]any{"groups": "admins"})
		browser := newTestBrowser(router)
		browser.signIn(t, provider, "/omc/")
		test.change(handler.cfg.Company)
		handler.setUpCompanySignIn()
		if session := browser.session(); strings.Contains(session, `"authenticated":true`) != test.isOpen {
			t.Errorf("%s: %s", name, session)
		}
	}

	// Signing in under the new settings must not revive a session from before them.
	handler, router, provider, _ := companyConsole(t)
	provider.Says(map[string]any{"groups": []string{"admins", "ops"}})
	old, renewed := newTestBrowser(router), newTestBrowser(router)
	old.signIn(t, provider, "/omc/")
	handler.cfg.Company.AdminGroups = []string{"owners"}
	handler.setUpCompanySignIn()
	time.Sleep(2 * time.Millisecond) // sessions start on whole milliseconds
	renewed.signIn(t, provider, "/omc/")
	if session := renewed.session(); !strings.Contains(session, `"role":"operator"`) {
		t.Errorf("the new session: %s", session)
	}
	if session := old.session(); !strings.Contains(session, `"authenticated":false`) {
		t.Errorf("the session from before: %s", session)
	}
}

func TestTheManagementKeyWorksWithoutTheProvider(t *testing.T) {
	t.Parallel()
	handler, _, provider, _ := companyConsole(t)
	provider.Intercept(func(w http.ResponseWriter, _ *http.Request) bool {
		http.Error(w, "down", http.StatusBadGateway)
		return true
	})
	router := handler.Router()
	browser := newTestBrowser(router)
	if reply := browser.do(http.MethodGet, companyStart); reply.Code != http.StatusSeeOther || reply.Header().Get("Location") != "/omc/" {
		t.Errorf("start = %d", reply.Code)
	}
	if session := browser.session(); !strings.Contains(session, `"code":"provider_unavailable"`) {
		t.Errorf("session = %s", session)
	}
	recorder := httptest.NewRecorder()
	if err := handler.auth.Issue(recorder, auth.SessionLifetime); err != nil {
		t.Fatal(err)
	}
	browser.cookies["omc_session"] = recorder.Result().Cookies()[0]
	if session := browser.session(); !strings.Contains(session, `"identity":"management-key"`) {
		t.Errorf("session = %s", session)
	}
}

// gatewayEvent decodes a request as CPA publishes it for the gateway plugin, an hour ago.
func gatewayEvent(t *testing.T, handler *Handler, id, caller string) usage.Event {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"request_id": id, "timestamp": time.Now().Add(-time.Hour), "model": "claude-x", "endpoint": "POST /v1/messages",
		"api_key": caller, "access_provider": "plugin:gateway-identity:gateway", "tokens": map[string]int{"total_tokens": 5},
	})
	if err != nil {
		t.Fatal(err)
	}
	event, err := usage.DecodeEventWithFingerprinter(string(raw), defaultInstanceID(), time.Now(), handler.cipher)
	if err != nil {
		t.Fatal(err)
	}
	return event
}

const gatewayEnding = "#0123456789abcdef0123456789abcdef"

func TestGatewayRequestsCountForThePerson(t *testing.T) {
	t.Parallel()
	handler, router, provider, log := companyConsole(t)
	storeUsage(t, handler, []usage.Event{
		gatewayEvent(t, handler, "of-jane", "jane.doe@example.com"+gatewayEnding),
		gatewayEvent(t, handler, "of-john", "john.roe@example.com"+gatewayEnding),
	})
	browser := newTestBrowser(router)
	for range 2 {
		provider.Says(map[string]any{"groups": "ops", "name": "Jane Doe", "email": " Jane.Doe@Example.com "})
		browser.signIn(t, provider, "/omc/")
	}
	if reply := browser.do(http.MethodGet, "/omc/api/v1/me/usage?preset=24h").Body.String(); !strings.Contains(reply, `"totals":{"requests":1,`) {
		t.Errorf("usage = %s", reply)
	}
	requests := browser.do(http.MethodGet, "/omc/api/v1/me/requests?preset=24h").Body.String()
	if !strings.Contains(requests, `"request_id":"of-jane"`) || strings.Contains(requests, "of-john") || !strings.Contains(requests, `"is_gateway":true`) {
		t.Errorf("requests = %s", requests)
	}

	// A new address adds to the old one. The provider marks the last one as unverified.
	for _, says := range []map[string]any{{"email": "jane.new@example.com"}, {"email": "jane.false@example.com", "email_verified": false}} {
		says["groups"] = "ops"
		provider.Says(says)
		browser.signIn(t, provider, "/omc/")
	}
	restarted, err := access.NewPeople(t.Context(), handler.repo)
	if err != nil {
		t.Fatal(err)
	}
	person := restarted.List()[0]
	if len(person.Callers) != 2 || len(person.KeyCallers()) != 0 || person.Callers[0].Key != gatewayEvent(t, handler, "x", "jane.doe@example.com").APIGroupKey || person.Callers[1].Key != gatewayEvent(t, handler, "x", "jane.new@example.com").APIGroupKey {
		t.Errorf("after a restart the callers are %+v", person.Callers)
	}

	events, err := handler.repo.ListAuditEvents(t.Context(), 10)
	if err != nil {
		t.Fatal(err)
	}
	var linked []any // the newest event comes first
	for _, event := range events {
		linked = append(linked, event.Details["gateway_linked"])
	}
	if !slices.Equal(linked, []any{nil, true, nil, true}) {
		t.Errorf("gateway_linked = %v", linked)
	}
	if kept := strings.ToLower(log.String() + fmt.Sprint(events)); strings.Contains(kept, "example.com") {
		t.Errorf("the log or an audit event holds the email:\n%s", kept)
	}
}

// Somebody can know a shared key and set their own email claim. The key must not become theirs.
func TestAnEmailThatIsAClientKeyDoesNotClaimIt(t *testing.T) {
	t.Parallel()
	handler, router, provider, _ := companyConsole(t)
	raw := `{"request_id":"of-team","model":"claude-x","api_key":"sk-shared-key-1","access_provider":"config-inline"}`
	event, err := usage.DecodeEventWithFingerprinter(raw, defaultInstanceID(), time.Now(), handler.cipher)
	if err != nil {
		t.Fatal(err)
	}
	provider.Says(map[string]any{"groups": "ops", "email": "sk-shared-key-1"})
	newTestBrowser(router).signIn(t, provider, "/omc/")
	if owner, isOwned := handler.people.OwnerOf(event.APIGroupKey); isOwned {
		t.Errorf("the key belongs to %+v", owner)
	}
}

// Such an email would name the caller of somebody who has none.
func TestAnEmailThatNamesASubjectLinksNothing(t *testing.T) {
	t.Parallel()
	handler, router, provider, _ := companyConsole(t)
	for _, email := range []string{"subject:AbC", " SUBJECT:AbC ", "Subject: 1@example.com", ""} {
		provider.Says(map[string]any{"groups": "ops", "email": email})
		browser := newTestBrowser(router)
		browser.signIn(t, provider, "/omc/")
		if person := handler.people.List()[0]; browser.cookies["omc_session"] == nil || len(person.Callers) != 0 {
			t.Errorf("%q linked %+v", email, person.Callers)
		}
	}
}

func TestSigningInWorksWithoutTheGatewayLink(t *testing.T) {
	t.Parallel()
	handler, router, provider, log := companyConsole(t)
	handler.cipher = nil
	provider.Says(map[string]any{"groups": "ops", "email": "jane.doe@example.com"})
	browser := newTestBrowser(router)
	browser.signIn(t, provider, "/omc/")
	if person := handler.people.List()[0]; browser.cookies["omc_session"] == nil || len(person.Callers) != 0 {
		t.Errorf("callers %+v, session %v", person.Callers, browser.cookies["omc_session"])
	}
	if text := log.String(); !strings.Contains(text, "gateway") || strings.Contains(text, "jane.doe") {
		t.Errorf("log = %s", text)
	}
}
