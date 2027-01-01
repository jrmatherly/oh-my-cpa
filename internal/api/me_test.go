package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/domain"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

const ownFingerprint, otherFingerprint, unownedFingerprint = "hmac:own", "hmac:other", "hmac:unowned"

// seedOwnUsage stores three failed requests for each of three keys. Every value of a request
// carries the word of its key, "own", "other" or "unowned", except the shared provider.
func seedOwnUsage(t *testing.T, handler *Handler) {
	t.Helper()
	now := time.Now()
	var events []usage.Event
	for word, key := range map[string]string{"own": ownFingerprint, "other": otherFingerprint, "unowned": unownedFingerprint} {
		address := map[string]string{"own": "192.0.2.1", "other": "192.0.2.2", "unowned": "192.0.2.3"}[word]
		for index := range 3 {
			event := eventFor(fmt.Sprintf("%s-%d", word, index), now.Add(-time.Duration(index+1)*time.Hour), usage.TokenStats{InputTokens: 100, OutputTokens: 20, CachedTokens: 40, TotalTokens: 120}, true)
			event.APIGroupKey, event.Model, event.Provider = key, "model-"+word, "openai"
			event.APIKeyMask, event.AuthIndex, event.AccountID, event.Source = "mask-"+word, "auth-"+word, "account-"+word, "source-"+word
			event.ClientIP, event.FailStatusCode, event.FailBody = &address, 429, "error-text-"+word
			events = append(events, event)
		}
	}
	storeUsage(t, handler, events)
	// The newest request of each key succeeded and has a price of 0.25 USD.
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `DROP TRIGGER usage_cost_no_reprice; UPDATE usage_events SET failed = 0, cost_nanos = 250000000, pricing_status = 'priced' WHERE request_id LIKE '%-0'`); err != nil {
		t.Fatal(err)
	}
}

func storeUsage(t *testing.T, handler *Handler, events []usage.Event) {
	t.Helper()
	if err := handler.repo.UpsertInstance(t.Context(), domain.CPAInstance{ID: defaultInstanceID(), Name: "test", BaseURL: "http://cpa.example", ManagementKeyCiphertext: []byte{1}, ManagementKeyNonce: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := handler.repo.InsertUsageEvents(t.Context(), events); err != nil {
		t.Fatal(err)
	}
}

func TestOwnUsage(t *testing.T) {
	t.Parallel()
	handler := peopleHandler(t)
	seedOwnUsage(t, handler)
	router := handler.Router()
	ownID, own := signInAs(t, handler, access.RoleUser)
	otherID, other := signInAs(t, handler, access.RoleOperator)
	_, keyless := signInAs(t, handler, access.RoleAuditor)
	for id, key := range map[string]string{ownID: ownFingerprint, otherID: otherFingerprint} {
		if err := handler.people.AddCaller(t.Context(), id, key); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := handler.repo.SetClientKeyAlias(t.Context(), defaultInstanceID(), ownFingerprint, "Laptop", 0); err != nil {
		t.Fatal(err)
	}
	get := func(cookie *http.Cookie, path string, want int) string {
		t.Helper()
		reply := serveWith(router, cookie, http.MethodGet, "/api/v1/me/"+path, "")
		if reply.Code != want || reply.Header().Get("Cache-Control") != "no-store" && want == http.StatusOK {
			t.Fatalf("%s = %d %s %v, want %d", path, reply.Code, reply.Body, reply.Header(), want)
		}
		return reply.Body.String()
	}
	hidden := regexp.MustCompile(`other|unowned|192\.0\.2|error-text|auth-|account|source-|mask-`)

	usageReply := get(own, "usage?preset=24h", http.StatusOK)
	var decoded OwnUsageResponseDTO
	if err := json.Unmarshal([]byte(usageReply), &decoded); err != nil {
		t.Fatal(err)
	}
	want := OwnUsageNumbersDTO{Requests: 3, Failed: 2, InputTokens: 300, OutputTokens: 60, CachedTokens: 120, TotalTokens: 360, CostUSD: 0.25, UnpricedRequests: 2}
	if decoded.Totals != want || hidden.MatchString(usageReply) {
		t.Errorf("usage = %s", usageReply)
	}
	if len(decoded.Models) != 1 || decoded.Models[0] != (OwnModelUsageDTO{Model: "model-own", OwnUsageNumbersDTO: want}) ||
		len(decoded.Keys) != 1 || decoded.Keys[0] != (OwnKeyUsageDTO{ID: ownFingerprint, OwnUsageNumbersDTO: want}) {
		t.Errorf("models %+v, keys %+v", decoded.Models, decoded.Keys)
	}
	var inBuckets int64
	for index, bucket := range decoded.Buckets {
		inBuckets += bucket.Requests
		if index > 0 && bucket.StartMS <= decoded.Buckets[index-1].StartMS {
			t.Errorf("the buckets are out of order: %+v", decoded.Buckets)
		}
	}
	if inBuckets != 3 || decoded.BucketMS <= 0 || decoded.Window.ToMS <= decoded.Window.FromMS {
		t.Errorf("buckets %+v of %d ms in %+v", decoded.Buckets, decoded.BucketMS, decoded.Window)
	}

	requestsReply := get(own, "requests?preset=24h", http.StatusOK)
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(requestsReply), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 3 || hidden.MatchString(requestsReply) {
		t.Fatalf("requests = %s", requestsReply)
	}
	fields := slices.Sorted(maps.Keys(page.Items[0]))
	if want := []string{"cached_tokens", "cost_usd", "fail_status_code", "failed", "input_tokens", "is_gateway", "key_id", "key_name", "latency_ms", "model", "output_tokens", "request_id", "timestamp_ms", "total_tokens"}; !slices.Equal(fields, want) {
		t.Errorf("fields %v, want %v", fields, want)
	}
	if item := page.Items[0]; item["key_name"] != "Laptop" || item["key_id"] != ownFingerprint || item["cost_usd"] != 0.25 || item["failed"] != false || item["latency_ms"] != 250.0 || item["total_tokens"] != 120.0 {
		t.Errorf("item %v", item)
	}
	if item := page.Items[1]; item["cost_usd"] != nil || item["failed"] != true || item["fail_status_code"] != 429.0 {
		t.Errorf("a failed request without a price: %v", item)
	}

	// Without a key there is nothing to filter by, and an empty filter would match everybody.
	empty := get(keyless, "usage?preset=30d", http.StatusOK)
	if !strings.Contains(empty, `"totals":{"requests":0,`) || !strings.Contains(empty, `"buckets":[],"models":[],"keys":[]`) || hidden.MatchString(empty) || strings.Contains(empty, "own") {
		t.Errorf("usage without a key = %s", empty)
	}
	if reply := get(keyless, "requests?preset=30d", http.StatusOK); !strings.Contains(reply, `"items":[]`) {
		t.Errorf("requests without a key = %s", reply)
	}

	for _, parameter := range []string{"api_group_key", "api_group_keys", "key", "person_id", "id", "search"} {
		for _, value := range []string{otherFingerprint, otherID, "model-other"} {
			query := "?preset=24h&" + parameter + "=" + url.QueryEscape(value)
			if reply := get(own, "requests"+query, http.StatusOK); reply != requestsReply {
				t.Errorf("%s changed the requests: %s", query, reply)
			}
			if reply := get(own, "usage"+query, http.StatusOK); hidden.MatchString(reply) || !strings.Contains(reply, `"totals":{"requests":3,`) {
				t.Errorf("%s changed the usage: %s", query, reply)
			}
		}
	}

	filter := repository.NewUsageEventFilter(defaultInstanceID(), 24*time.Hour)
	filter.APIGroupKeys, filter.Limit = []string{otherFingerprint}, 1
	foreign, err := handler.repo.ListUsageEvents(t.Context(), filter)
	if err != nil || foreign.NextCursor == "" {
		t.Fatalf("no cursor: %+v, %v", foreign, err)
	}
	if reply := get(own, "requests?preset=24h&cursor="+url.QueryEscape(foreign.NextCursor), http.StatusOK); hidden.MatchString(reply) || !strings.Contains(reply, "model-own") {
		t.Errorf("with somebody else's cursor = %s", reply)
	}
	get(own, "requests?preset=24h&cursor=%21", http.StatusBadRequest)
	for _, preset := range []string{"", "1h", "90d", "all"} {
		get(own, "usage?preset="+preset, http.StatusBadRequest)
		get(own, "requests?preset="+preset, http.StatusBadRequest)
	}
	if reply := get(other, "requests?preset=24h", http.StatusOK); !strings.Contains(reply, "model-other") || strings.Contains(reply, "model-own") {
		t.Errorf("the other person reads %s", reply)
	}

	key := serveWith(router, nil, http.MethodPost, "/api/auth/login", `{"password":"demo-fixture-management-key"}`).Result().Cookies()[0]
	for _, path := range []string{"usage?preset=24h", "requests?preset=24h"} {
		if reply := get(key, path, http.StatusForbidden); !strings.Contains(reply, `"code":"person_required"`) {
			t.Errorf("the management key gets %s", reply)
		}
		get(nil, path, http.StatusUnauthorized)
	}
	if _, err := handler.people.SetDisabled(t.Context(), ownID, true); err != nil {
		t.Fatal(err)
	}
	get(own, "usage?preset=24h", http.StatusUnauthorized)
	get(own, "requests?preset=24h", http.StatusUnauthorized)
}

func TestOwnRequestsPages(t *testing.T) {
	t.Parallel()
	handler := peopleHandler(t)
	router := handler.Router()
	id, cookie := signInAs(t, handler, access.RoleUser)
	if err := handler.people.AddCaller(t.Context(), id, ownFingerprint); err != nil {
		t.Fatal(err)
	}
	var events []usage.Event
	for index := range 60 {
		event := eventFor(fmt.Sprintf("r-%d", index), time.Now().Add(-time.Duration(index+1)*time.Minute), usage.TokenStats{TotalTokens: 1}, false)
		event.APIGroupKey = ownFingerprint
		events = append(events, event)
	}
	storeUsage(t, handler, events)
	seen := map[string]bool{}
	cursor := ""
	for _, want := range []int{50, 10} {
		var page OwnRequestsResponseDTO
		reply := serveWith(router, cookie, http.MethodGet, "/api/v1/me/requests?preset=24h&cursor="+url.QueryEscape(cursor), "")
		if err := json.Unmarshal(reply.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Items) != want || page.HasMore != (want == 50) {
			t.Fatalf("%d items, more: %t; want %d", len(page.Items), page.HasMore, want)
		}
		for _, item := range page.Items {
			seen[item.RequestID] = true
		}
		cursor = page.NextCursor
	}
	if len(seen) != 60 {
		t.Errorf("%d different requests, want 60", len(seen))
	}
}

func TestAUserReadsNothingOfAnotherPerson(t *testing.T) {
	t.Parallel()
	handler := peopleHandler(t)
	router := handler.Router()
	_, user := signInAs(t, handler, access.RoleUser)
	parameter := regexp.MustCompile(`\{[^}]*\}|\*`)
	refused := 0
	for route, roles := range rolePolicy {
		method, pattern, _ := strings.Cut(route, " ")
		isOwn := strings.HasPrefix(pattern, "/api/v1/me/")
		// serveMCP admits only the management key. TestPreferencesOfAUser covers the shared reads.
		if isOwn || pattern == "/api/mcp" || slices.Contains([]string{"GET /api/v1/preferences", "GET /api/v1/preferences/{key}", "GET /api/v1/exchange-rates"}, route) {
			continue
		}
		if len(roles) == 0 {
			if strings.HasPrefix(pattern, "/api/v1/") {
				t.Errorf("%s is public", route)
			}
			continue
		}
		path := parameter.ReplaceAllString(strings.ReplaceAll(pattern, "{workspace:agent|playground}", "agent"), "x")
		if reply := serveWith(router, user, method, path, "{}"); !isRoleForbidden(reply) && (method != http.MethodHead || reply.Code != http.StatusForbidden) {
			t.Errorf("%s = %d %s", route, reply.Code, reply.Body)
		}
		refused++
	}
	if refused < 200 {
		t.Errorf("only %d routes were checked", refused)
	}
}

func TestPreferencesOfAUser(t *testing.T) {
	t.Parallel()
	handler := peopleHandler(t)
	router := handler.Router()
	_, user := signInAs(t, handler, access.RoleUser)
	for key := range knownPreferences {
		// Written past the validation that some keys have. UTC is a value the timezone can be read as.
		if _, err := handler.repo.SQL().ExecContext(t.Context(), `INSERT INTO ui_preferences (pref_key, pref_value, updated_at_ms) VALUES (?, '"UTC"', 1)
			ON CONFLICT(pref_key) DO UPDATE SET pref_value = excluded.pref_value`, key); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"omc_display_currency", "omc_reduced_motion", "omc_theme", "omc_timezone", "omc_token_style"}

	reply := serveWith(router, user, http.MethodGet, "/api/v1/preferences", "")
	var listed PreferenceListResponseDTO
	if err := json.Unmarshal(reply.Body.Bytes(), &listed); err != nil || reply.Code != http.StatusOK {
		t.Fatalf("%d %s", reply.Code, reply.Body)
	}
	if got := slices.Sorted(maps.Keys(listed.Preferences)); !slices.Equal(got, want) {
		t.Errorf("a User reads %v", got)
	}
	for key := range knownPreferences {
		read := serveWith(router, user, http.MethodGet, "/api/v1/preferences/"+key, "")
		if isAllowed := read.Code == http.StatusOK; isAllowed != slices.Contains(want, key) || (!isAllowed && !isRoleForbidden(read)) {
			t.Errorf("GET %s = %d %s", key, read.Code, read.Body)
		}
		if write := serveWith(router, user, http.MethodPut, "/api/v1/preferences/"+key, `"other"`); !isRoleForbidden(write) {
			t.Errorf("PUT %s = %d %s", key, write.Code, write.Body)
		}
	}
	if rates := serveWith(router, user, http.MethodGet, "/api/v1/exchange-rates", ""); rates.Code != http.StatusOK {
		t.Errorf("exchange rates = %d %s", rates.Code, rates.Body)
	}
}
