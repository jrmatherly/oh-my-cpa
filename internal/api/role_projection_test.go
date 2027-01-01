package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
	"github.com/oh-my-cpa/oh-my-cpa/internal/ranking"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
	"github.com/oh-my-cpa/oh-my-cpa/internal/statecoord"
	"github.com/oh-my-cpa/oh-my-cpa/internal/updater"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage/ingest"
)

// One word for each part that some role must not see. They stay clear of what a mask keeps
// and of what the redaction of secrets removes.
const (
	clientKeyWord    = "clientkeyword"
	providerKeyWord  = "providerkeyword"
	pluginFieldWord  = "pluginfieldword"
	rankingLinkWord  = "rankinglinkword"
	failBodyWord     = "failbodyword"
	relatedBodyWord  = "relatedbodyword"
	authStatusWord   = "authstatusword"
	statusWord       = "statusmessageword"
	auditAnswerWord  = "auditanswerword"
	conversationWord = "conversationword"
	quotaErrorWord   = "quotaerrorword"
	redeemWord       = "redeemword"
	collectorWord    = "collectorword"
	gapWord          = "gapword"
	refusalWord      = "refusalword"
	snapshotWord     = "snapshotword"
	managementKey    = "management-secret-value" // of setupPerfOMCServer
)

type failingCollector struct{ usagePipeline }

func (failingCollector) Status(context.Context) (ingest.PipelineStatus, error) {
	return ingest.PipelineStatus{Collector: ingest.Status{LastError: "poll: CPA returned HTTP 500: " + collectorWord},
		RecentGaps: []repository.IngestGap{{Summary: "poll: CPA returned HTTP 500: " + gapWord}}}, nil
}

// These stay open for minutes. The events have their own tests, and the other two send no data.
var liveRoutes = []string{"/api/events", "/api/v1/events", "/api/v1/usage/live", "/api/v1/management/system/live"}

type refusingTransport struct{}

func (refusingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("the test reaches nothing outside")
}

// newRoleFixture is a console whose CPA and database hold every word above. It returns the ID
// of a failed request.
func newRoleFixture(t *testing.T) (*Handler, int64) {
	t.Helper()
	cpa := newFakeCPA(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		body := `{}`
		switch request.URL.Path {
		case "/v8/management/config":
			body = `{"access":{"api-keys":["sk-abcdefgh-` + clientKeyWord + `-0001"]},"api-keys":{"codex":[{"name":"line","base-url":"https://api.example.test/v1","keys":[{"api-key":"sk-abcdefgh-` + providerKeyWord + `-0001","auth_index":"key-1"}]}]}}`
		case "/v8/management/credentials":
			body = `{"files":[{"id":"a","name":"a.json","auth_index":"idx-1","type":"claude","provider":"claude","status":"error","status_message":"upstream said ` + statusWord + `"}]}`
		case "/v8/management/plugins":
			body = `{"plugins_enabled":true,"plugins":[{"id":"logger","configured":true,"registered":true,"enabled":true,"effective_enabled":true,"supports_oauth":true,"oauth_provider":"logger","config_fields":[{"name":"` + pluginFieldWord + `","type":"string"}],"metadata":{"name":"Logger"}}]}`
		}
		_, _ = writer.Write([]byte(body))
	}))
	t.Cleanup(cpa.Close)
	handler, _, _, repo := setupPerfOMCServer(t, &perfCPAGateway{server: cpa}, nil)
	handler.SetOutboundTransport(refusingTransport{})

	ctx := t.Context()
	leaderboard := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(leaderboard.Close)
	service, err := ranking.NewService(ranking.Options{Repo: repo, Cipher: handler.cipher, ServiceURL: leaderboard.URL})
	if err != nil {
		t.Fatal(err)
	}
	handler.SetRanking(service)
	pending := repository.DefaultRankingConfig()
	pending.ServiceURL, pending.ParticipationState = leaderboard.URL, repository.RankingStatePendingOAuth
	pending.PendingRequestID, pending.PendingAuthorizeURL = "request", "https://github.example/"+rankingLinkWord
	if _, err := repo.UpsertRankingConfig(ctx, pending); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Add(-time.Minute).UnixMilli()
	if _, err := repo.InsertUsageEvents(ctx, []usage.Event{{
		InstanceID: "default", EventKey: "e-1", RequestID: "r-1", Provider: "claude", Model: "m", Endpoint: "POST /v1/messages",
		AuthIndex: "idx-1", TimestampMS: now, Generate: true, Failed: true, FailStatusCode: 400, FailBody: "upstream said " + failBodyWord,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.InsertErrorEvent(ctx, usage.ErrorEvent{
		InstanceID: "default", EventKey: "x-1", Provider: "claude", Model: "m", AuthIndex: "idx-1", StatusCode: 400,
		Body: "upstream said " + relatedBodyWord, AuthStatus: "upstream said " + authStatusWord, TimestampMS: now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.RecordAuditEvent(ctx, repository.AuditEvent{
		Action: "plugin.config", TargetType: "plugin", TargetID: "logger", Result: "failure",
		Details: map[string]any{"error": "save: CPA returned HTTP 500: line one\n" + auditAnswerWord},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.RecordAuditEvent(ctx, repository.AuditEvent{
		Action: "quota.redeem_credit", TargetType: "quota", TargetID: "idx-1", Result: "failure",
		Details: map[string]any{"error": "HTTP 400: " + redeemWord},
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveQuotaRefreshAttempt(ctx, repository.QuotaRefreshAttemptRecord{
		AuthIndex: "idx-1", AttemptedAtMS: now, Outcome: repository.QuotaRefreshAttemptFailed, Error: "HTTP 400: " + quotaErrorWord + " CPA returned HTTP 422: {\"error\":\"" + refusalWord + "\"}",
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveQuotaSnapshot(ctx, repository.QuotaSnapshotRecord{
		ID: "s-1", AuthIndex: "idx-1", Provider: "claude", Status: "ok", WindowsJSON: "[]", ObservedAtMS: now, CreatedAtMS: now,
		ResetCreditsJSON: `{"error":"HTTP 400: ` + snapshotWord + `"}`,
	}); err != nil {
		t.Fatal(err)
	}
	handler.SetUsagePipeline(failingCollector{})
	if err := repo.PutPreference(ctx, repository.PreferencePlaygroundSession, `"`+conversationWord+`"`); err != nil {
		t.Fatal(err)
	}
	var eventID int64
	if err := repo.SQL().QueryRowContext(ctx, `SELECT id FROM usage_events`).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	return handler, eventID
}

func signInAll(t *testing.T, handler *Handler) map[access.Role]*http.Cookie {
	t.Helper()
	cookies := map[access.Role]*http.Cookie{}
	for _, role := range []access.Role{access.RoleAdmin, access.RoleOperator, access.RoleAuditor} {
		_, cookies[role] = signInAs(t, handler, role)
	}
	return cookies
}

func TestRepliesFollowTheRole(t *testing.T) {
	t.Parallel()
	handler, eventID := newRoleFixture(t)
	router := handler.Router()
	cookies := signInAll(t, handler)
	forAdmins := []access.Role{access.RoleAdmin}
	forOperators := []access.Role{access.RoleAdmin, access.RoleOperator}
	event := fmt.Sprintf("/api/v1/usage/events/%d", eventID)

	for _, probe := range []struct {
		path, word string
		readers    []access.Role
	}{
		{"/api/v1/management/api-keys?include_keys=true", clientKeyWord, forAdmins},
		{"/api/v1/management/providers?include_keys=true", providerKeyWord, forAdmins},
		{"/api/v1/management/identity-directory", pluginFieldWord, forAdmins},
		{"/api/v1/management/ranking/status", rankingLinkWord, forAdmins},
		{"/api/v1/management/audit/events", auditAnswerWord, forAdmins},
		{"/api/v1/management/audit/export", auditAnswerWord, forAdmins},
		{"/api/v1/management/audit/events", redeemWord, forOperators},
		{"/api/v1/usage/ingest-status", collectorWord, forAdmins},
		{"/api/v1/usage/ingest-status", gapWord, forAdmins},
		{"/api/v1/management/quota", quotaErrorWord, forOperators},
		{"/api/v1/management/quota/idx-1", quotaErrorWord, forOperators},
		{"/api/v1/management/quota/idx-1", snapshotWord, forOperators},
		{"/api/v1/preferences", conversationWord, forAdmins},
		{event, failBodyWord, forOperators},
		{event, relatedBodyWord, forOperators},
		{event, authStatusWord, forOperators},
		{"/api/v1/management/auth-files", statusWord, forOperators},
	} {
		// The Admin comes first and fills the caches that the others then read.
		for _, role := range []access.Role{access.RoleAdmin, access.RoleOperator, access.RoleAuditor, access.RoleAdmin} {
			recorder := serveWith(router, cookies[role], http.MethodGet, "/omc"+probe.path, "")
			isRefused := role == access.RoleOperator && strings.HasSuffix(probe.path, "/export")
			if (recorder.Code == http.StatusOK) == isRefused {
				t.Errorf("%s %s = %d %s", role, probe.path, recorder.Code, recorder.Body)
			}
			if got, want := strings.Contains(recorder.Body.String(), probe.word), slices.Contains(probe.readers, role); got != want {
				t.Errorf("%s %s holds %s: %t, want %t\n%s", role, probe.path, probe.word, got, want, recorder.Body)
			}
		}
	}

	// What is left still says what happened.
	auditor := cookies[access.RoleAuditor]
	for path, want := range map[string]string{
		"/api/v1/management/audit/events":       `"error":"save: CPA returned HTTP 500"`,
		event:                                   `"fail_status_code":400`,
		"/api/v1/management/auth-files":         `"status":"error"`,
		"/api/v1/management/quota":              `"error":"HTTP 400"`,
		"/api/v1/management/identity-directory": `"oauth_provider":"logger"`,
	} {
		if body := serveWith(router, auditor, http.MethodGet, "/omc"+path, "").Body.String(); !strings.Contains(body, want) {
			t.Errorf("%s lost %s:\n%s", path, want, body)
		}
	}

	// A directory that could not be read whole takes another way out.
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `DROP TABLE archived_providers`); err != nil {
		t.Fatal(err)
	}
	for role, cookie := range cookies {
		body := serveWith(router, cookie, http.MethodGet, "/omc/api/v1/management/identity-directory", "").Body.String()
		if strings.Contains(body, pluginFieldWord) != (role == access.RoleAdmin) {
			t.Errorf("the incomplete directory of the %s: %s", role, body)
		}
		if !strings.Contains(body, `"metadata":{"name":"Logger"}`) {
			t.Errorf("the %s does not get the plugin's name: %s", role, body)
		}
	}

	events, err := handler.repo.ListAuditEvents(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if actor, _ := event.Details["actor"].(map[string]any); strings.Contains(event.Action, "reveal") && actor["role"] != string(access.RoleAdmin) {
			t.Errorf("a reveal was recorded for %v", actor)
		}
	}
}

func TestReadingErrorsAreCutInACopy(t *testing.T) {
	t.Parallel()
	credits := &quota.CodexResetCreditsInfo{Error: "HTTP 400: word"}
	attempt := &QuotaRefreshAttemptDTO{Error: "HTTP 400: word"}
	items := []QuotaItemDTO{{NormalizedQuota: quota.NormalizedQuota{Error: "HTTP 400: word", ResetCredits: credits}, LastRefresh: attempt}}
	reduced := withoutQuotaErrors(items)[0]
	if reduced.Error != "HTTP 400" || reduced.ResetCredits.Error != "HTTP 400" || reduced.LastRefresh.Error != "HTTP 400" {
		t.Errorf("reduced: %q %q %q", reduced.Error, reduced.ResetCredits.Error, reduced.LastRefresh.Error)
	}
	if items[0].Error != "HTTP 400: word" || credits.Error != "HTTP 400: word" || attempt.Error != "HTTP 400: word" {
		t.Error("the shared reading was changed")
	}
}

// Catches a reply that nobody thought of, now or after a sync with upstream.
func TestNoOtherReplyHoldsWhatARoleMayNotSee(t *testing.T) {
	t.Parallel()
	handler, _ := newRoleFixture(t)
	router := handler.Router()
	cookies := signInAll(t, handler)
	forAdmins := []string{clientKeyWord, providerKeyWord, pluginFieldWord, rankingLinkWord, auditAnswerWord, conversationWord, collectorWord, gapWord, refusalWord, managementKey}
	hidden := map[access.Role][]string{
		access.RoleOperator: forAdmins,
		access.RoleAuditor:  append([]string{failBodyWord, relatedBodyWord, authStatusWord, statusWord, quotaErrorWord, redeemWord, snapshotWord}, forAdmins...),
	}
	answered := 0
	for route, roles := range rolePolicy {
		method, path, _ := strings.Cut(route, " ")
		path = strings.ReplaceAll(path, "{authIndex}", "idx-1")
		if method != http.MethodGet || !slices.Contains(roles, access.RoleAuditor) || strings.ContainsAny(path, "{*") || slices.Contains(liveRoutes, path) {
			continue
		}
		for role, words := range hidden {
			if !slices.Contains(roles, role) {
				continue
			}
			recorder := serveWith(router, cookies[role], http.MethodGet, "/omc"+path+"?include_keys=true", "")
			if recorder.Code == http.StatusOK {
				answered++
			}
			for _, word := range words {
				if strings.Contains(recorder.Body.String(), word) {
					t.Errorf("%s %s holds %s", role, path, word)
				}
			}
		}
	}
	if answered < 90 {
		t.Errorf("only %d replies were checked", answered)
	}
}

func enableStateCoordinator(t *testing.T, handler *Handler) {
	t.Helper()
	if err := handler.EnableStateCoordinator(context.Background(), StateCoordinatorOptions{DebounceWindow: 10 * time.Millisecond, MaxBatchWait: time.Second}); err != nil {
		t.Fatal(err)
	}
}

func TestPageSourceFollowsTheRole(t *testing.T) {
	t.Parallel()
	handler, _ := newRoleFixture(t)
	enableStateCoordinator(t, handler)
	router := handler.Router()
	cookies := signInAll(t, handler)
	page := func(role access.Role) string {
		body := ""
		// The page reads only warm caches, which live for two seconds, and waits a few
		// milliseconds for them. A busy machine can miss either. An Admin fills them each time.
		for range 20 {
			for _, path := range []string{"plugins", "identity-directory", "quota"} {
				if recorder := serveWith(router, cookies[access.RoleAdmin], http.MethodGet, "/omc/api/v1/management/"+path, ""); recorder.Code != http.StatusOK {
					t.Fatalf("%s: %d %s", path, recorder.Code, recorder.Body)
				}
			}
			body = serveWith(router, cookies[role], http.MethodGet, "/omc/dashboard", "").Body.String()
			if strings.Contains(body, `"preferences"`) && strings.Contains(body, `"identity_directory"`) && strings.Contains(body, `"quota"`) {
				break
			}
		}
		return body
	}
	wantComplete := func() {
		t.Helper()
		body := page(access.RoleAdmin)
		if strings.Count(body, pluginFieldWord) != 2 || !strings.Contains(body, `"plugins_enabled"`) {
			t.Fatalf("the page of an Admin lacks plugins:\n%s", body)
		}
	}
	wantComplete()
	for _, role := range []access.Role{access.RoleOperator, access.RoleAuditor} {
		body := page(role)
		if !strings.Contains(body, `"authenticated":true`) || !strings.Contains(body, `"identity_directory"`) {
			t.Errorf("the page of the %s has no snapshot:\n%s", role, body)
		}
		for _, word := range []string{clientKeyWord, providerKeyWord, pluginFieldWord, rankingLinkWord, conversationWord, auditAnswerWord, statusWord, failBodyWord, `"plugins_enabled"`} {
			if strings.Contains(body, word) {
				t.Errorf("the page of the %s holds %s", role, word)
			}
		}
	}
	if strings.Contains(page(access.RoleOperator), refusalWord) {
		t.Error("the page of an Operator quotes CPA")
	}
	if !strings.Contains(page(access.RoleOperator), quotaErrorWord) || strings.Contains(page(access.RoleAuditor), quotaErrorWord) {
		t.Error("the page follows another rule than the quota reply")
	}
	wantComplete() // no shared copy was changed

	if err := handler.repo.PutPreference(t.Context(), repository.PreferenceTheme, `"dark"`); err != nil {
		t.Fatal(err)
	}
	_, user := signInAs(t, handler, access.RoleUser)
	snapshot := map[string]json.RawMessage{}
	for range 20 { // the page waits a few milliseconds for the preferences, too
		body := serveWith(router, user, http.MethodGet, "/omc/my-usage", "").Body.String()
		_, rest, _ := strings.Cut(body, "window.__OMCPA_BOOTSTRAP__ = ")
		encoded, _, _ := strings.Cut(rest, ";</script>")
		if err := json.Unmarshal([]byte(encoded), &snapshot); err != nil {
			t.Fatalf("the page of a User has no snapshot: %v\n%s", err, body)
		}
		if snapshot["preferences"] != nil {
			break
		}
	}
	if got := slices.Sorted(maps.Keys(snapshot)); !slices.Equal(got, []string{"authenticated", "identity", "name", "preferences", "role"}) {
		t.Errorf("the snapshot of a User holds %v", got)
	}
	var preferences PreferenceListResponseDTO
	if err := json.Unmarshal(snapshot["preferences"], &preferences); err != nil || len(preferences.Preferences) != 1 || preferences.Preferences[repository.PreferenceTheme] != "dark" {
		t.Errorf("the preferences of a User = %s, %v", snapshot["preferences"], err)
	}
}

func TestLiveEventsHideTheConfiguration(t *testing.T) {
	t.Parallel()
	handler, _ := newRoleFixture(t)
	enableStateCoordinator(t, handler)
	server := httptest.NewServer(handler.Router())
	t.Cleanup(server.Close)
	cookies := signInAll(t, handler)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	var ready, done sync.WaitGroup
	for role, cookie := range cookies {
		ready.Add(1)
		done.Go(func() {
			isReady := sync.OnceFunc(ready.Done)
			defer isReady()
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/omc/api/v1/events", nil)
			if err != nil {
				t.Error(err)
				return
			}
			request.AddCookie(cookie)
			response, err := server.Client().Do(request)
			if err != nil {
				t.Error(err)
				return
			}
			defer response.Body.Close()
			for lines := bufio.NewScanner(response.Body); lines.Scan(); {
				line := lines.Text()
				if strings.HasPrefix(line, "event: ready") {
					isReady()
				}
				if strings.Contains(line, `"code":"test_code"`) {
					if got := strings.Contains(line, "configurationword"); got != (role == access.RoleAdmin) {
						t.Errorf("%s: %s", role, line)
					}
					return
				}
			}
			t.Errorf("%s got no event: status %d", role, response.StatusCode)
		})
	}
	ready.Wait()
	handler.stateCoord.Broker().Publish(statecoord.Event{Type: statecoord.EventSyncError, Code: "test_code", Error: "CPA rejected the configuration: configurationword", Data: "configurationword"})
	done.Wait()
}

func TestLosingTheRightToAStreamEndsIt(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*testing.T, *Handler, string){
		"disabled": func(t *testing.T, handler *Handler, id string) {
			if _, err := handler.people.SetDisabled(t.Context(), id, true); err != nil {
				t.Fatal(err)
			}
		},
		"now a User": func(t *testing.T, handler *Handler, id string) {
			person, _ := handler.people.Person(id)
			person.Role = access.RoleUser
			if _, err := handler.people.SignIn(t.Context(), person, "", nil); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) { testStreamEnds(t, change) })
	}
}

func testStreamEnds(t *testing.T, change func(*testing.T, *Handler, string)) {
	t.Parallel()
	handler, _ := newRoleFixture(t)
	enableStateCoordinator(t, handler)
	server := httptest.NewServer(handler.Router())
	t.Cleanup(server.Close)
	id, cookie := signInAs(t, handler, access.RoleAdmin)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/omc/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(cookie)
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	lines := bufio.NewScanner(response.Body)
	isReady := false
	for !isReady && lines.Scan() {
		isReady = strings.HasPrefix(lines.Text(), "event: ready")
	}
	if !isReady {
		t.Fatalf("no stream: status %d", response.StatusCode)
	}
	change(t, handler, id)
	handler.stateCoord.Broker().Publish(statecoord.Event{Type: statecoord.EventSyncError, Code: "test_code", Data: "configurationword"})
	for lines.Scan() {
		if strings.Contains(lines.Text(), "test_code") {
			t.Fatalf("they received %s", lines.Text())
		}
	}
	if ctx.Err() != nil {
		t.Fatal("the stream stayed open")
	}
}

// A CPA that refuses everything, and quotes a plugin's setting each time.
func TestFailuresDoNotQuoteCPA(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]string{
		"config_rejected":      `{"error":"invalid_config","message":"plugins.logger.x: answerword"}`,
		"cpa_rejected_request": `{"error":"plugins.logger.x: answerword"}`,
	} {
		t.Run(name, func(t *testing.T) {
			cpa := newFakeCPA(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = writer.Write([]byte(answer))
			}))
			t.Cleanup(cpa.Close)
			handler, _, _, _ := setupPerfOMCServer(t, &perfCPAGateway{server: cpa}, nil)
			handler.SetOutboundTransport(refusingTransport{})
			router := handler.Router()
			cookies := signInAll(t, handler)
			quoted := 0
			for route, roles := range rolePolicy {
				method, path, _ := strings.Cut(route, " ")
				if method != http.MethodGet || !slices.Contains(roles, access.RoleAuditor) || strings.ContainsAny(path, "{*") || slices.Contains(liveRoutes, path) {
					continue
				}
				path = "/omc" + path + "?name=a.json&auth_index=idx-1&provider=claude&channel=claude"
				for role, cookie := range cookies {
					if !slices.Contains(roles, role) || !strings.Contains(serveWith(router, cookie, method, path, "").Body.String(), "answerword") {
						continue
					}
					if role == access.RoleAdmin {
						quoted++
					} else {
						t.Errorf("%s %s quotes CPA", role, path)
					}
				}
			}
			if quoted == 0 {
				t.Error("an Admin no longer reads why CPA refused")
			}
		})
	}
}

// The native updater repeats what a new CPA binary said of the configuration (native_cpa.go).
func TestUpdaterErrorsDoNotQuoteCPA(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{updater.PreflightFailure, updater.RestartFailure} {
		got := string(withoutCPAAnswer([]byte(`{"error":"` + failure + `: exit status 1: ` + refusalWord + `","stage":"failed"}`)))
		if got != `{"error":"`+failure+`","stage":"failed"}` {
			t.Errorf("reduced to %s", got)
		}
	}
}

// The routes that change something, where CPA lists the credential and refuses the step after it.
func TestRefusedChangesDoNotQuoteCPA(t *testing.T) {
	t.Parallel()
	const refresh, redeem, discover = "/api/v1/management/quota/refresh", "/api/v1/management/quota/redeem-credit", "/api/v1/instances/default/discover"
	cpa := newFakeCPA(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		body, _ := io.ReadAll(request.Body)
		switch {
		case request.URL.Path == "/v8/management/credentials":
			_, _ = writer.Write([]byte(`{"files":[{"id":"a","name":"a.json","auth_index":"idx-1","type":"codex","provider":"codex","status":"active","id_token":{"chatgpt_account_id":"acc"}}]}`))
		case strings.Contains(string(body), "reset-credits") && !strings.Contains(string(body), "redeem_request_id"):
			_, _ = writer.Write([]byte(`{"status_code":200,"body":"{\"available_count\":1,\"credits\":[{\"id\":\"c1\",\"status\":\"available\"}]}"}`))
		default:
			writer.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = writer.Write([]byte(`{"error":"plugins.logger.x: ` + refusalWord + `"}`))
		}
	}))
	t.Cleanup(cpa.Close)
	handler, _, _, _ := setupPerfOMCServer(t, &perfCPAGateway{server: cpa}, nil)
	handler.SetOutboundTransport(refusingTransport{})
	router := handler.Router()
	cookies := signInAll(t, handler)
	for _, probe := range []struct{ method, path, body, accept string }{
		{http.MethodPost, discover, "", ""},
		{http.MethodPost, refresh, `{"auth_index":"idx-1"}`, ""},
		{http.MethodPost, refresh, `{"auth_indexes":["idx-1"]}`, ""},
		{http.MethodPost, refresh, `{"auth_indexes":["idx-1"]}`, "text/event-stream"},
		{http.MethodGet, "/api/v1/management/quota", "", ""},
		{http.MethodGet, "/api/v1/management/quota/idx-1", "", ""},
		{http.MethodPost, redeem, `{"auth_index":"idx-1"}`, ""},
	} {
		for _, role := range []access.Role{access.RoleAdmin, access.RoleOperator} {
			request := httptest.NewRequest(probe.method, "/omc"+probe.path, strings.NewReader(probe.body))
			request.Header.Set("Accept", probe.accept)
			request.AddCookie(cookies[role])
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)
			body := recorder.Body.String()
			if quotes := strings.Contains(body, refusalWord); quotes != (role == access.RoleAdmin) {
				t.Errorf("%s %s %s %s quotes CPA: %t\n%d %s", role, probe.path, probe.body, probe.accept, quotes, recorder.Code, body)
			}
			if !strings.Contains(body, "CPA returned HTTP 422") {
				t.Errorf("%s %s lost the status: %s", role, probe.path, body)
			}
			if strings.HasPrefix(recorder.Header().Get("Content-Type"), "application/json") && !json.Valid(recorder.Body.Bytes()) {
				t.Errorf("%s %s is not JSON any more: %s", role, probe.path, body)
			}
		}
	}
}
