package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/operations"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

// linkGatewayCaller signs somebody in who sent a request through the gateway an hour ago, and
// returns their ID and that request.
func linkGatewayCaller(t *testing.T, handler *Handler, identity, name, email string) (string, usage.Event) {
	t.Helper()
	event := gatewayEvent(t, handler, fmt.Sprintf("request-%d", len(handler.people.List())), identity+gatewayEnding)
	person, err := handler.people.SignIn(t.Context(), access.Person{
		Issuer: "https://id.example", Subject: identity, Email: email, Name: name, Role: access.RoleUser,
	}, event.APIGroupKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	return person.ID, event
}

// aliasesIn finds the name that a reply gives each caller, wherever it stands. It fails for a caller
// with two names.
func aliasesIn(t *testing.T, body []byte) map[string]string {
	t.Helper()
	var reply any
	if err := json.Unmarshal(body, &reply); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	found := map[string]string{}
	var walk func(any)
	walk = func(node any) {
		switch node := node.(type) {
		case []any:
			for _, child := range node {
				walk(child)
			}
		case map[string]any:
			for _, field := range []string{"api_group_key", "value", "id"} {
				id, _ := node[field].(string)
				if !strings.HasPrefix(id, "hmac:") {
					continue
				}
				alias, _ := node["alias"].(string)
				if name, ok := node["api_key_alias"].(string); ok {
					alias = name
				}
				if known, isKnown := found[id]; isKnown && known != alias {
					t.Errorf("%s is %q and %q in %s", id, known, alias, body)
				}
				found[id] = alias
			}
			for _, child := range node {
				walk(child)
			}
		}
	}
	walk(reply)
	return found
}

func TestCallerNames(t *testing.T) {
	t.Parallel()
	handler := peopleHandler(t)
	janeID, jane := linkGatewayCaller(t, handler, "jane.doe@example.com", "Jane Doe", "jane.doe@example.com")
	_, mia := linkGatewayCaller(t, handler, "mia.lang@example.com", "mia.lang@example.com", "mia.lang@example.com")
	_, ned := linkGatewayCaller(t, handler, "ned.noname@example.com", "", "ned.noname@example.com")
	_, zofia := linkGatewayCaller(t, handler, "żółć@example.com", "", "żółć@example.com")
	_, blank := linkGatewayCaller(t, handler, "subject:blank", "", "")
	_, aliased := linkGatewayCaller(t, handler, "al.ias@example.com", "Al Ias", "al.ias@example.com")
	stranger := gatewayEvent(t, handler, "of-stranger", "stranger@example.com")
	key := gatewayEvent(t, handler, "of-key", "unused")
	key.APIGroupKey, key.APIKeyMask = ownFingerprint, "sk-j••••key1"
	if err := handler.people.AddCaller(t.Context(), janeID, ownFingerprint); err != nil {
		t.Fatal(err)
	}
	events := []usage.Event{jane, mia, ned, zofia, blank, aliased, stranger, key}
	storeUsage(t, handler, events)
	if _, err := handler.repo.SetClientKeyAlias(t.Context(), defaultInstanceID(), aliased.APIGroupKey, "Build server", 0); err != nil {
		t.Fatal(err)
	}

	aliases := map[string]string{}
	for _, event := range events {
		aliases[event.APIGroupKey] = ""
	}
	aliases[aliased.APIGroupKey] = "Build server"
	named := map[string]string{}
	for id, alias := range aliases {
		named[id] = alias
	}
	named[jane.APIGroupKey] = "Jane Doe"
	named[mia.APIGroupKey] = "mi•••g@example.com"
	named[ned.APIGroupKey] = "ne•••e@example.com"
	named[zofia.APIGroupKey] = "żó•••ć@example.com"

	router := handler.Router()
	const window = "?preset=24h"
	for _, role := range []access.Role{access.RoleAdmin, access.RoleAuditor, access.RoleOperator} {
		_, cookie := signInAs(t, handler, role)
		read := func(path string) []byte {
			recorder := serveWith(router, cookie, http.MethodGet, path, "")
			if recorder.Code != http.StatusOK {
				t.Fatalf("%s as %s = %d %s", path, role, recorder.Code, recorder.Body)
			}
			return recorder.Body.Bytes()
		}
		want := named
		if role == access.RoleOperator {
			want = aliases
		}
		list := read("/api/v1/usage/events" + window)
		replies := map[string][]byte{
			"list":     list,
			"facets":   read("/api/v1/usage/facets" + window),
			"usage":    read("/api/v1/management/trends/usage" + window + "&group_by=key&top=10"),
			"insights": read("/api/v1/management/insights/cube" + window),
		}
		for view, body := range replies {
			if got := aliasesIn(t, body); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("%s as %s names\n%v, want\n%v", view, role, got, want)
			}
			if !strings.Contains(string(body), jane.APIKeyMask) {
				t.Errorf("%s as %s lacks the mask %s", view, role, jane.APIKeyMask)
			}
			if role == access.RoleOperator && (strings.Contains(string(body), "Jane") || strings.Contains(string(body), "example.com")) {
				t.Errorf("%s names somebody to an Operator: %s", view, body)
			}
		}

		var page UsageEventListResponseDTO
		if err := json.Unmarshal(list, &page); err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			detail := aliasesIn(t, read(fmt.Sprintf("/api/v1/usage/events/%d", item.ID)))
			if detail[item.APIGroupKey] != want[item.APIGroupKey] {
				t.Errorf("the detail as %s names %q, want %q", role, detail[item.APIGroupKey], want[item.APIGroupKey])
			}
		}

		var cube struct {
			Dims struct {
				Keys []struct {
					ID       string `json:"id"`
					IsPerson bool   `json:"is_person"`
				} `json:"keys"`
			} `json:"dims"`
		}
		if err := json.Unmarshal(replies["insights"], &cube); err != nil {
			t.Fatal(err)
		}
		for _, item := range cube.Dims.Keys {
			if isPerson := want[item.ID] != aliases[item.ID]; item.IsPerson != isPerson {
				t.Errorf("as %s %q has is_person %t", role, want[item.ID], item.IsPerson)
			}
		}
	}

	// The people could not be loaded.
	handler.people = nil
	names, err := handler.callerNames(access.WithActor(t.Context(), access.ManagementKey), []string{jane.APIGroupKey, aliased.APIGroupKey})
	if err != nil || len(names) != 1 || names[aliased.APIGroupKey] != "Build server" {
		t.Errorf("without people the names are %v, %v", names, err)
	}
}

// The live routing view holds only requests of the last minutes.
func TestRoutingNamesFollowTheRole(t *testing.T) {
	t.Parallel()
	handler := peopleHandler(t)
	_, event := linkGatewayCaller(t, handler, "jane.doe@example.com", "Jane Doe", "jane.doe@example.com")
	event.TimestampMS = time.Now().Add(-time.Second).UnixMilli()
	storeUsage(t, handler, []usage.Event{event})
	router := handler.Router()
	for role, want := range map[access.Role]string{access.RoleAdmin: "Jane Doe", access.RoleAuditor: "Jane Doe", access.RoleOperator: ""} {
		_, cookie := signInAs(t, handler, role)
		reply := serveWith(router, cookie, http.MethodGet, "/api/v1/usage/routing", "")
		if name, isListed := aliasesIn(t, reply.Body.Bytes())[event.APIGroupKey]; !isListed || name != want {
			t.Errorf("as %s the name is %q: %s", role, name, reply.Body)
		}
	}
}

// closedInsights is a window that has ended, whose reply the server keeps.
func closedInsights() string {
	now := time.Now()
	return fmt.Sprintf("/omc/api/v1/management/insights/cube?from=%d&to=%d", now.Add(-3*time.Hour).UnixMilli(), now.Add(-time.Minute).UnixMilli())
}

func TestCallerNamesFollowTheLink(t *testing.T) {
	t.Parallel()
	handler, router, provider, _ := companyConsole(t)
	event := gatewayEvent(t, handler, "of-jane", "jane.doe@example.com"+gatewayEnding)
	storeUsage(t, handler, []usage.Event{event})
	provider.Says(map[string]any{"sub": "admin-1", "groups": "admins", "name": "Ann", "email": "ann@example.com"})
	admin := newTestBrowser(router)
	admin.signIn(t, provider, "/omc/")
	window := closedInsights()
	name := func() string {
		t.Helper()
		reply := admin.do(http.MethodGet, window)
		names := aliasesIn(t, reply.Body.Bytes())
		if _, isListed := names[event.APIGroupKey]; !isListed {
			t.Fatalf("insights = %d %s", reply.Code, reply.Body)
		}
		return names[event.APIGroupKey]
	}
	name()
	hits := handler.AnalyticsCacheStats().SealedHits
	if got := name(); got != "" || handler.AnalyticsCacheStats().SealedHits != hits+1 {
		t.Fatalf("before the sign-in the name is %q, sealed hits %d after %d", got, handler.AnalyticsCacheStats().SealedHits, hits)
	}

	jane := newTestBrowser(router)
	signIn := func() {
		t.Helper()
		provider.Says(map[string]any{"sub": "jane-1", "groups": "ops", "name": "Jane Doe", "email": "jane.doe@example.com"})
		jane.signIn(t, provider, "/omc/")
	}
	signIn()
	if got := name(); got != "Jane Doe" {
		t.Errorf("after the sign-in the name is %q", got)
	}
	revision := handler.repo.AnalyticsMetaRevision()
	signIn()
	if handler.repo.AnalyticsMetaRevision() != revision {
		t.Error("a sign-in that linked nothing emptied the caches of everybody")
	}

	people := handler.people.List()
	person := people[slices.IndexFunc(people, func(person access.Person) bool { return person.Name == "Jane Doe" })]
	if reply := admin.do(http.MethodDelete, "/omc/api/v1/management/people/"+person.ID); reply.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", reply.Code, reply.Body)
	}
	if got := name(); got != "" {
		t.Errorf("after the delete the name is %q", got)
	}
}

func TestCachedNamesFollowTheRole(t *testing.T) {
	t.Parallel()
	handler, router, provider, _ := companyConsole(t)
	_, event := linkGatewayCaller(t, handler, "jane.doe@example.com", "Jane Doe", "jane.doe@example.com")
	storeUsage(t, handler, []usage.Event{event})
	signIn := func(group string) *testBrowser {
		t.Helper()
		provider.Says(map[string]any{"sub": "ann-1", "groups": group, "name": "Ann"})
		browser := newTestBrowser(router)
		browser.signIn(t, provider, "/omc/")
		return browser
	}
	first := signIn("admins")
	windows := []string{
		closedInsights(),
		"/omc/api/v1/management/insights/cube?preset=24h",
		"/omc/api/v1/management/trends/usage?preset=24h&group_by=key",
		"/omc/api/v1/usage/facets?preset=24h",
	}
	for _, window := range windows {
		for range 2 {
			if reply := first.do(http.MethodGet, window); aliasesIn(t, reply.Body.Bytes())[event.APIGroupKey] != "Jane Doe" {
				t.Fatalf("%s as an Admin = %s", window, reply.Body)
			}
		}
	}
	signIn("ops")
	for _, window := range windows {
		reply := first.do(http.MethodGet, window)
		if reply.Code != http.StatusOK || strings.Contains(reply.Body.String(), "Jane") || !strings.Contains(reply.Body.String(), event.APIKeyMask) {
			t.Errorf("%s with the cookie of an earlier Admin = %d %s", window, reply.Code, reply.Body)
		}
	}
}

func TestAgentUsageNamesNobody(t *testing.T) {
	t.Parallel()
	handler := peopleHandler(t)
	_, event := linkGatewayCaller(t, handler, "jane.doe@example.com", "Jane Doe", "jane.doe@example.com")
	event.InputTokens, event.TotalTokens = 500, 500 // enough to count as rising
	storeUsage(t, handler, []usage.Event{event})
	admin := access.WithActor(t.Context(), access.Actor{Kind: access.KindPerson, ID: "ann", Role: access.RoleAdmin, Name: "Ann"})
	for _, input := range []operations.UsageAnalyzeInput{
		{View: "breakdown"}, {View: "breakdown", SortBy: "latency_p95"}, {View: "telemetry"}, {View: "anomalies"}, {View: "compare"},
	} {
		input.Preset, input.GroupBy = "24h", "client_key"
		output, err := handler.operationsService().AnalyzeUsageAdvanced(admin, input)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(output)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), "Jane") || strings.Contains(string(encoded), "example.com") || !strings.Contains(string(encoded), event.APIKeyMask) {
			t.Errorf("%+v answers %s", input, encoded)
		}
	}
}
