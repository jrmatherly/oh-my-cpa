package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

// ownKeysServer is a console with a fake CPA that holds two client keys without an owner.
type ownKeysServer struct {
	t       *testing.T
	fixture providerTestFixture
	router  http.Handler
}

func newOwnKeysServer(t *testing.T) *ownKeysServer {
	t.Helper()
	fixture := newProviderTestFixture(t)
	return &ownKeysServer{t: t, fixture: fixture, router: fixture.handler.Router()}
}

func (s *ownKeysServer) call(cookie *http.Cookie, method, path, body string, want int) string {
	s.t.Helper()
	reply := serveWith(s.router, cookie, method, "/omc/api/v1"+path, body)
	if reply.Code != want {
		s.t.Fatalf("%s %s = %d %s, want %d", method, path, reply.Code, reply.Body, want)
	}
	if want != http.StatusUnauthorized && strings.HasPrefix(path, "/me/") && reply.Header().Get("Cache-Control") != "no-store" {
		s.t.Errorf("%s %s may be stored", method, path)
	}
	return reply.Body.String()
}

func (s *ownKeysServer) create(cookie *http.Cookie, name string) OwnKeyCreatedResponseDTO {
	s.t.Helper()
	var created OwnKeyCreatedResponseDTO
	if err := json.Unmarshal([]byte(s.call(cookie, http.MethodPost, "/me/keys", `{"name":"`+name+`"}`, http.StatusCreated)), &created); err != nil {
		s.t.Fatal(err)
	}
	return created
}

func (s *ownKeysServer) stored() []string {
	s.fixture.state.mu.Lock()
	defer s.fixture.state.mu.Unlock()
	return slices.Clone(s.fixture.state.clientKeys)
}

func keyPath(id string) string { return "/me/keys/" + url.PathEscape(id) }

func TestOwnKeyRoutes(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	_, ana := signInAs(t, handler, access.RoleUser)
	_, ben := signInAs(t, handler, access.RoleOperator)

	if empty := server.call(ana, http.MethodGet, "/me/keys", "", http.StatusOK); strings.TrimSpace(empty) != `{"keys":[],"limit":10}` {
		t.Errorf("without keys: %s", empty)
	}
	for _, body := range []string{`{}`, `{"name":" "}`, `{"name":"a\nb"}`, `{"name":"a","person_id":"x"}`} {
		server.call(ana, http.MethodPost, "/me/keys", body, http.StatusBadRequest)
	}
	created := server.create(ana, "Laptop")
	foreign := server.create(ben, "Server")
	if stored := server.stored(); len(stored) != 4 || stored[2] != created.Secret || stored[3] != foreign.Secret {
		t.Fatalf("CPA holds %v", stored)
	}
	list := server.call(ana, http.MethodGet, "/me/keys", "", http.StatusOK)
	if !strings.Contains(list, `"name":"Laptop"`) || !strings.Contains(list, created.Key.ID) || strings.Contains(list, foreign.Key.ID) || strings.Contains(list, created.Secret) {
		t.Errorf("list = %s", list)
	}

	unowned, _ := handler.repo.UsageClientKeyFingerprint("sk-original-key-1")
	missing := server.call(ana, http.MethodDelete, keyPath("hmac:made-up"), "", http.StatusNotFound)
	for _, id := range []string{foreign.Key.ID, unowned} {
		if reply := server.call(ana, http.MethodDelete, keyPath(id), "", http.StatusNotFound); reply != missing {
			t.Errorf("a key of somebody else answers %s, an unknown one %s", reply, missing)
		}
	}
	server.call(ana, http.MethodDelete, keyPath(created.Key.ID), "", http.StatusNoContent)
	server.call(ana, http.MethodDelete, keyPath(created.Key.ID), "", http.StatusNotFound)
	if stored := server.stored(); len(stored) != 3 || slices.Contains(stored, created.Secret) {
		t.Errorf("after the revoke CPA holds %v", stored)
	}

	events, err := handler.repo.ListAuditEvents(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, event := range events {
		if strings.Contains(fmt.Sprint(event), created.Secret) {
			t.Errorf("an audit event holds the key: %+v", event)
		}
		if event.TargetID == created.Key.ID && event.Details["own"] == true {
			seen[event.Action+" "+event.Result] = true
		}
	}
	for _, want := range []string{"api_key.create attempt", "api_key.create success", "api_key.delete attempt", "api_key.delete success"} {
		if !seen[want] {
			t.Errorf("%s was not recorded: %v", want, seen)
		}
	}

	for index := range 9 {
		server.create(ben, fmt.Sprint(index))
	}
	if reply := server.call(ben, http.MethodPost, "/me/keys", `{"name":"11"}`, http.StatusConflict); !strings.Contains(reply, `"code":"own_key_limit"`) {
		t.Errorf("the eleventh key: %s", reply)
	}

	key := serveWith(server.router, nil, http.MethodPost, "/omc/api/auth/login", `{"password":"management-secret-value"}`).Result().Cookies()[0]
	server.call(key, http.MethodGet, "/me/keys", "", http.StatusForbidden)
	server.call(key, http.MethodPost, "/me/keys", `{"name":"a"}`, http.StatusForbidden)
	server.call(key, http.MethodDelete, keyPath(foreign.Key.ID), "", http.StatusForbidden)
}

func TestOwnKeyChangesNeedTheGateAndTheAuditLog(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	handler.providerWrites.acquireTimeout = 20 * time.Millisecond
	id, ana := signInAs(t, handler, access.RoleUser)
	created := server.create(ana, "Laptop")
	before := server.stored()

	if err := handler.providerWrites.acquire(t.Context()); err != nil {
		t.Fatal(err)
	}
	for method, path := range map[string]string{http.MethodPost: "/me/keys", http.MethodDelete: keyPath(created.Key.ID)} {
		if reply := server.call(ana, method, path, `{"name":"b"}`, http.StatusServiceUnavailable); !strings.Contains(reply, `"code":"write_busy"`) {
			t.Errorf("%s while another write runs: %s", method, reply)
		}
	}
	handler.providerWrites.release()

	server.fixture.state.mu.Lock()
	server.fixture.state.patchStatusOverride = http.StatusBadRequest
	server.fixture.state.mu.Unlock()
	server.call(ana, http.MethodPost, "/me/keys", `{"name":"b"}`, http.StatusBadGateway)
	server.call(ana, http.MethodDelete, keyPath(created.Key.ID), "", http.StatusBadGateway)
	server.fixture.state.mu.Lock()
	server.fixture.state.patchStatusOverride = 0
	server.fixture.state.mu.Unlock()

	if _, err := handler.repo.SQL().ExecContext(t.Context(), `DROP TABLE audit_events`); err != nil {
		t.Fatal(err)
	}
	server.call(ana, http.MethodPost, "/me/keys", `{"name":"b"}`, http.StatusInternalServerError)
	server.call(ana, http.MethodDelete, keyPath(created.Key.ID), "", http.StatusInternalServerError)
	if after := server.stored(); !slices.Equal(after, before) {
		t.Errorf("CPA went from %v to %v", before, after)
	}
	if person, _ := handler.people.Person(id); len(person.Callers) != 1 {
		t.Errorf("the person has %+v", person.Callers)
	}
}

// A full disk is not an outage of CPA, and a missing name does not hide a working key.
func TestLocalFailuresAreNotBlamedOnCPA(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	_, admin := signInAs(t, handler, access.RoleAdmin)
	anaID, ana := signInAs(t, handler, access.RoleUser)
	server.create(ana, "Laptop")
	before := server.stored()
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `CREATE TRIGGER full BEFORE UPDATE ON ui_preferences BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if reply := server.call(ana, http.MethodPost, "/me/keys", `{"name":"b"}`, http.StatusInternalServerError); strings.Contains(reply, "cpa") || !slices.Equal(server.stored(), before) {
		t.Errorf("reply %s, CPA holds %v", reply, server.stored())
	}
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `DROP TABLE client_key_aliases`); err != nil {
		t.Fatal(err)
	}
	if keys := server.people(admin)[anaID].Keys; len(keys) != 1 || keys[0].Mask == "" {
		t.Errorf("without names the keys are %+v", keys)
	}
}

func TestOwnKeysShowAtOnceWithTheCoordinator(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	if err := handler.EnableStateCoordinator(t.Context(), StateCoordinatorOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { handler.CloseStateCoordinator(context.Background()) })
	_, admin := signInAs(t, handler, access.RoleAdmin)
	const keyPage = "/management/api-keys?include_keys=true"
	server.call(admin, http.MethodGet, keyPage, "", http.StatusOK)
	created := server.create(admin, "Laptop")
	for path, want := range map[string]string{"/me/keys": created.Key.ID, keyPage: created.Secret} {
		if reply := server.call(admin, http.MethodGet, path, "", http.StatusOK); !strings.Contains(reply, want) {
			t.Errorf("%s lacks the new key: %s", path, reply)
		}
	}
	anaID, ana := signInAs(t, handler, access.RoleUser)
	server.create(ana, "Desktop")
	server.call(admin, http.MethodGet, keyPage, "", http.StatusOK)
	if person := decodePerson(t, server.call(admin, http.MethodPut, "/management/people/"+anaID+"/status", `{"is_disabled":true}`, http.StatusOK)); person.Keys == nil || len(person.Keys) != 0 {
		t.Errorf("a disabled person still shows %+v", person.Keys)
	}
	server.call(admin, http.MethodDelete, keyPath(created.Key.ID), "", http.StatusNoContent)
	for path, gone := range map[string]string{"/me/keys": created.Key.ID, keyPage: created.Secret} {
		if reply := server.call(admin, http.MethodGet, path, "", http.StatusOK); strings.Contains(reply, gone) {
			t.Errorf("%s still has the revoked key: %s", path, reply)
		}
	}
}

// A request that an Admin sends with a person's key would count as that person's.
func TestAPersonsKeyServesNobodyElse(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	ownerID, owner := signInAs(t, handler, access.RoleAdmin)
	unowned, _ := handler.repo.UsageClientKeyFingerprint("sk-original-key-1")
	if _, err := handler.inferenceClient(t.Context(), unowned); err != nil { // fills the agent's cache of keys
		t.Fatal(err)
	}
	created := server.create(owner, "Laptop")
	key := serveWith(server.router, nil, http.MethodPost, "/omc/api/auth/login", `{"password":"management-secret-value"}`).Result().Cookies()[0]
	models := func(cookie *http.Cookie, id string) string {
		return serveWith(server.router, cookie, http.MethodGet, "/omc/api/v1/playground/models?client_key_fingerprint="+url.QueryEscape(id), "").Body.String()
	}
	if reply := models(key, created.Key.ID); !strings.Contains(reply, "client_key_missing") {
		t.Errorf("the management key uses a person's key: %s", reply)
	}
	for name, reply := range map[string]string{"their own": models(owner, created.Key.ID), "a shared": models(owner, unowned), "a shared, by the management key,": models(key, unowned)} {
		if strings.Contains(reply, "client_key_missing") {
			t.Errorf("%s key is missing: %s", name, reply)
		}
	}

	actors := map[string]access.Actor{
		"owner":          {Kind: access.KindPerson, ID: ownerID, Role: access.RoleAdmin},
		"other":          {Kind: access.KindPerson, ID: "other", Role: access.RoleAdmin},
		"management key": access.ManagementKey,
	}
	// The owner comes first and fills the cache that the others then read.
	for _, name := range []string{"owner", "other", "management key", "owner"} {
		_, err := handler.inferenceClient(access.WithActor(t.Context(), actors[name]), created.Key.ID)
		if isMissing := err != nil && err.Error() == "resource_missing"; isMissing == (name == "owner") {
			t.Errorf("the agent of the %s gets %v", name, err)
		}
	}
}

func (s *ownKeysServer) people(cookie *http.Cookie) map[string]PersonDTO {
	s.t.Helper()
	var reply PeopleResponseDTO
	if err := json.Unmarshal([]byte(s.call(cookie, http.MethodGet, "/management/people", "", http.StatusOK)), &reply); err != nil {
		s.t.Fatal(err)
	}
	byID := map[string]PersonDTO{}
	for _, person := range reply.People {
		byID[person.ID] = person
	}
	return byID
}

func (s *ownKeysServer) failWrites(status int) {
	s.fixture.state.mu.Lock()
	defer s.fixture.state.mu.Unlock()
	s.fixture.state.patchStatusOverride = status
}

func decodePerson(t *testing.T, body string) PersonDTO {
	t.Helper()
	var person PersonDTO
	if err := json.Unmarshal([]byte(body), &person); err != nil {
		t.Fatal(err)
	}
	return person
}

func TestKeysEndWithThePerson(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	_, admin := signInAs(t, handler, access.RoleAdmin)
	anaID, ana := signInAs(t, handler, access.RoleUser)
	benID, ben := signInAs(t, handler, access.RoleOperator)
	laptop, desktop, foreign := server.create(ana, "Laptop"), server.create(ana, "Desktop"), server.create(ben, "Server")
	status := "/management/people/" + anaID + "/status"

	if people := server.people(admin); len(people[anaID].Keys) != 2 || people[anaID].Keys[0].Name != "Laptop" || len(people[benID].Keys) != 1 {
		t.Fatalf("people = %+v", people)
	}

	// CPA refuses the write: the person is out all the same, and the reply says what still works.
	server.failWrites(http.StatusBadRequest)
	person := decodePerson(t, server.call(admin, http.MethodPut, status, `{"is_disabled":true}`, http.StatusOK))
	if !person.IsDisabled || len(person.Keys) != 2 {
		t.Errorf("disabled without CPA: %+v", person)
	}
	server.call(ana, http.MethodGet, "/me/keys", "", http.StatusUnauthorized)
	server.call(admin, http.MethodPost, "/management/people/"+anaID+"/revoke-keys", "", http.StatusBadGateway)
	server.call(admin, http.MethodDelete, "/management/people/"+anaID, "", http.StatusBadGateway)
	if people := server.people(admin); !people[anaID].IsDisabled || len(people[anaID].Keys) != 2 {
		t.Errorf("after a failed delete: %+v", people[anaID])
	}
	server.call(admin, http.MethodDelete, "/management/people/"+benID, "", http.StatusBadGateway)
	if ben := server.people(admin)[benID]; !ben.IsDisabled || len(ben.Keys) != 1 {
		t.Errorf("a failed delete left an active person as they were: %+v", ben)
	}
	server.failWrites(0)

	person = decodePerson(t, server.call(admin, http.MethodPost, "/management/people/"+anaID+"/revoke-keys", "", http.StatusOK))
	if person.Keys == nil || len(person.Keys) != 0 {
		t.Errorf("after revoke-keys: %+v", person)
	}
	if stored := server.stored(); slices.Contains(stored, laptop.Secret) || slices.Contains(stored, desktop.Secret) || !slices.Contains(stored, foreign.Secret) || len(stored) != 3 {
		t.Errorf("CPA holds %v", stored)
	}
	person = decodePerson(t, server.call(admin, http.MethodPut, status, `{"is_disabled":false}`, http.StatusOK))
	if person.IsDisabled || len(person.Keys) != 0 {
		t.Errorf("enabling brought keys back: %+v", person)
	}

	_, ana = signInAs(t, handler, access.RoleUser)
	server.create(ana, "New")
	server.call(admin, http.MethodPut, status, `{"is_disabled":true}`, http.StatusOK)
	if stored := server.stored(); len(stored) != 3 {
		t.Errorf("after a disable CPA holds %v", stored)
	}
	server.call(admin, http.MethodDelete, "/management/people/"+benID, "", http.StatusNoContent)
	if stored := server.stored(); len(stored) != 2 || slices.Contains(stored, foreign.Secret) {
		t.Errorf("after a delete CPA holds %v", stored)
	}
	server.call(admin, http.MethodPost, "/management/people/unknown/revoke-keys", "", http.StatusNotFound)

	events, err := handler.repo.ListAuditEvents(t.Context(), 200)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, event := range events {
		seen[fmt.Sprintf("%s %s %s %v", event.Action, event.Result, event.TargetID, event.Details["revoked_keys"])] = true
		if reason, _ := event.Details["error"].(string); event.Result == "failure" && reason == "" {
			t.Errorf("%s failed without a reason: %+v", event.Action, event)
		}
		if event.Action == "person.delete" && event.Result == "failure" && event.Details["is_disabled"] != true {
			t.Errorf("a failed delete does not say that it disabled the person: %+v", event)
		}
	}
	for _, want := range []string{
		"person.disable success " + anaID + " 0", "person.revoke_keys failure " + anaID + " <nil>",
		"person.revoke_keys success " + anaID + " 2", "person.disable success " + anaID + " 1",
		"person.delete failure " + anaID + " <nil>", "person.delete success " + benID + " 1",
	} {
		if !seen[want] {
			t.Errorf("not recorded: %s in %v", want, seen)
		}
	}
}

// The person is out before their keys are touched, and a closed tab does not stop the revoke.
func TestDisablingEndsTheAccessFirst(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	_, admin := signInAs(t, handler, access.RoleAdmin)
	anaID, ana := signInAs(t, handler, access.RoleUser)
	created := server.create(ana, "Laptop")
	ctx, closeTab := context.WithCancel(t.Context())
	defer closeTab()
	var wasDisabled bool
	handler.providerWrites.beforeAcquire = func() {
		person, _ := handler.people.Person(anaID)
		wasDisabled = person.IsDisabled
		closeTab()
	}
	request := httptest.NewRequest(http.MethodPut, "/omc/api/v1/management/people/"+anaID+"/status", strings.NewReader(`{"is_disabled":true}`)).WithContext(ctx)
	request.AddCookie(admin)
	server.router.ServeHTTP(httptest.NewRecorder(), request)
	if !wasDisabled {
		t.Error("the keys were revoked before the person was disabled")
	}
	if slices.Contains(server.stored(), created.Secret) {
		t.Error("the key still works after the tab was closed")
	}
}

func TestPeopleWithoutCPA(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	_, admin := signInAs(t, handler, access.RoleAdmin)
	anaID, ana := signInAs(t, handler, access.RoleUser)
	server.create(ana, "Laptop")
	jane, err := handler.people.SignIn(t.Context(), access.Person{Issuer: "https://id.example", Subject: "jane", Role: access.RoleUser}, "hmac:gateway:jane", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `UPDATE cpa_instances SET base_url = 'http://127.0.0.1:1'`); err != nil {
		t.Fatal(err)
	}
	people := server.people(admin)
	if people[anaID].Keys != nil {
		t.Errorf("keys that nobody could read: %+v", people[anaID])
	}
	for id, person := range people {
		if id != anaID && (person.Keys == nil || len(person.Keys) != 0) {
			t.Errorf("a person without keys: %+v", person)
		}
	}
	person := decodePerson(t, server.call(admin, http.MethodPut, "/management/people/"+anaID+"/status", `{"is_disabled":true}`, http.StatusOK))
	if !person.IsDisabled || person.Keys != nil {
		t.Errorf("disabled = %+v", person)
	}
	// Somebody who only comes through the gateway has no key that CPA would have to end.
	server.call(admin, http.MethodDelete, "/management/people/"+jane.ID, "", http.StatusNoContent)
}

func TestClientKeyOwners(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	adminID, admin := signInAs(t, handler, access.RoleAdmin)
	anaID, ana := signInAs(t, handler, access.RoleUser)
	_, operator := signInAs(t, handler, access.RoleOperator)
	_, auditor := signInAs(t, handler, access.RoleAuditor)
	key := serveWith(server.router, nil, http.MethodPost, "/omc/api/auth/login", `{"password":"management-secret-value"}`).Result().Cookies()[0]
	shared, _ := handler.repo.UsageClientKeyFingerprint("sk-original-key-1")
	other, _ := handler.repo.UsageClientKeyFingerprint("sk-original-key-2")
	event := eventFor("past", time.Now().Add(-time.Hour), usage.TokenStats{TotalTokens: 1}, false)
	event.APIGroupKey = shared
	if _, err := handler.repo.InsertUsageEvents(t.Context(), []usage.Event{event}); err != nil {
		t.Fatal(err)
	}
	const owners = "/management/client-key-owners"
	assign := func(cookie *http.Cookie, keyID, personID string, want int) {
		t.Helper()
		server.call(cookie, http.MethodPut, owners, fmt.Sprintf(`{"key_fingerprint":%q,"person_id":%q}`, keyID, personID), want)
	}
	if reply := server.call(ana, http.MethodGet, "/me/requests?preset=24h", "", http.StatusOK); strings.Contains(reply, "past") {
		t.Fatalf("before the assignment: %s", reply)
	}
	assign(admin, shared, "unknown", http.StatusNotFound)
	assign(admin, "hmac:made-up", anaID, http.StatusConflict)
	assign(admin, shared, anaID, http.StatusNoContent)
	assign(admin, shared, adminID, http.StatusConflict)
	if reply := server.call(ana, http.MethodGet, "/me/requests?preset=24h", "", http.StatusOK); !strings.Contains(reply, "past") {
		t.Errorf("the past requests of an assigned key: %s", reply)
	}
	assign(admin, other, adminID, http.StatusNoContent)

	list := func(cookie *http.Cookie) map[string]ClientAPIKeyItemDTO {
		t.Helper()
		var reply ClientAPIKeyListResponseDTO
		if err := json.Unmarshal([]byte(server.call(cookie, http.MethodGet, "/management/api-keys", "", http.StatusOK)), &reply); err != nil {
			t.Fatal(err)
		}
		byID := map[string]ClientAPIKeyItemDTO{}
		for _, item := range reply.Keys {
			byID[item.UsageFingerprint] = item
		}
		return byID
	}
	for name, probe := range map[string]struct {
		cookie                  *http.Cookie
		sharedByOther, ownOther bool
	}{"Admin": {admin, true, false}, "Auditor": {auditor, true, true}, "management key": {key, true, true}} {
		items := list(probe.cookie)
		if items[shared].OwnerID != anaID || items[shared].OwnerName != "Ana" || items[shared].IsOwnedByOther != probe.sharedByOther || items[other].IsOwnedByOther != probe.ownOther {
			t.Errorf("%s reads %+v", name, items)
		}
	}
	if reply := server.call(operator, http.MethodGet, "/management/api-keys", "", http.StatusOK); strings.Contains(reply, "owner") || strings.Contains(reply, "owned") {
		t.Errorf("an Operator reads owners: %s", reply)
	}

	// The new text of a key is another key, and it has no owner.
	server.call(admin, http.MethodPut, "/management/api-keys/1", `{"key":"sk-replaced"}`, http.StatusOK)
	replaced, _ := handler.repo.UsageClientKeyFingerprint("sk-replaced")
	if item, ok := list(admin)[replaced]; !ok || item.OwnerID != "" || item.IsOwnedByOther {
		t.Errorf("the replaced key: %+v", item)
	}

	// The text of this key is the fingerprint of an owned one. It is another key all the same.
	server.fixture.state.mu.Lock()
	server.fixture.state.clientKeys = []string{shared}
	server.fixture.state.mu.Unlock()
	if item := list(admin)[shared]; item.UsageFingerprint != shared || item.OwnerID != "" {
		t.Errorf("a key passes for somebody's own: %+v", item)
	}
	server.fixture.state.mu.Lock()
	server.fixture.state.clientKeys = []string{"sk-original-key-1", "sk-replaced"}
	server.fixture.state.mu.Unlock()

	assign(admin, shared, "", http.StatusNoContent)
	if item := list(admin)[shared]; item.OwnerID != "" {
		t.Errorf("after the owner was taken away: %+v", item)
	}
	if _, err := handler.people.SetDisabled(t.Context(), anaID, true); err != nil {
		t.Fatal(err)
	}
	assign(admin, shared, anaID, http.StatusConflict)

	for _, cookie := range []*http.Cookie{operator, auditor} {
		assign(cookie, shared, adminID, http.StatusForbidden)
		server.call(cookie, http.MethodPost, "/management/people/"+anaID+"/revoke-keys", "", http.StatusForbidden)
		server.call(cookie, http.MethodPut, "/management/people/"+anaID+"/status", `{"is_disabled":true}`, http.StatusForbidden)
		server.call(cookie, http.MethodDelete, "/management/people/"+anaID, "", http.StatusForbidden)
	}
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `DROP TABLE audit_events`); err != nil {
		t.Fatal(err)
	}
	assign(admin, shared, adminID, http.StatusInternalServerError)
	if _, isOwned := handler.people.OwnerOf(shared); isOwned {
		t.Error("a key was assigned without its audit event")
	}
}
