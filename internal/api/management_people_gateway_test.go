package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

func gatewayBody(identity string, isMove bool) string {
	body, _ := json.Marshal(GatewayIdentityRequestDTO{Identity: identity, IsMove: isMove})
	return string(body)
}

func TestLinkGatewayIdentity(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	_, admin := signInAs(t, handler, access.RoleAdmin)
	_, auditor := signInAs(t, handler, access.RoleAuditor)
	janeID, jane := linkGatewayCaller(t, handler, "jane.doe@example.com", "Jane Doe", "jane.doe@example.com")
	anaID, ana := signInAs(t, handler, access.RoleUser)
	link := func(id, identity string, isMove bool, want int) string {
		t.Helper()
		return server.call(admin, http.MethodPut, "/management/people/"+id+"/gateway-identity", gatewayBody(identity, isMove), want)
	}
	changes := func(change func()) bool {
		before := handler.repo.AnalyticsMetaRevision()
		change()
		return handler.repo.AnalyticsMetaRevision() != before
	}

	old := gatewayEvent(t, handler, "of-old", "ana.old@example.com"+gatewayEnding)
	subject := gatewayEvent(t, handler, "of-subject", "subject:Person-1"+gatewayEnding)
	key := old
	key.EventKey, key.RequestID, key.APIGroupKey = "of-key", "of-key", ownFingerprint
	storeUsage(t, handler, []usage.Event{key})
	if err := handler.people.AddCaller(t.Context(), anaID, ownFingerprint); err != nil {
		t.Fatal(err)
	}
	if list := server.call(admin, http.MethodGet, "/management/people", "", http.StatusOK); !strings.Contains(list, `"has_gateway":false`) || strings.Contains(list, "gateway_email_owner_id") {
		t.Errorf("before a gateway request the people are %s", list)
	}
	storeUsage(t, handler, []usage.Event{old, subject, jane})
	for _, identity := range []string{"  Ana.Old@Example.com ", "subject: Person-1", "ana.user"} {
		if !changes(func() { link(anaID, identity, false, http.StatusOK) }) {
			t.Errorf("the names of callers stay as they were after %q", identity)
		}
	}
	if person := decodePerson(t, link(anaID, "ana.old@example.com", false, http.StatusOK)); person.GatewayIdentities != 3 || len(person.Keys) != 0 {
		t.Errorf("person = %+v", person)
	}
	requests := server.call(ana, http.MethodGet, "/me/requests?preset=24h", "", http.StatusOK)
	if !strings.Contains(requests, "of-old") || !strings.Contains(requests, "of-subject") || strings.Contains(requests, jane.RequestID) {
		t.Errorf("requests = %s", requests)
	}

	refusal := link(anaID, "Jane.Doe@example.com", false, http.StatusConflict)
	if !strings.Contains(refusal, `"code":"gateway_identity_owned"`) || !strings.Contains(refusal, "belongs to Jane Doe") || !strings.Contains(refusal, `"owner_id":"`+janeID+`"`) {
		t.Errorf("refusal = %s", refusal)
	}
	if !changes(func() { link(anaID, "jane.doe@example.com", true, http.StatusOK) }) {
		t.Error("the names of callers stay as they were after a move")
	}
	if owner, _ := handler.people.OwnerOf(jane.APIGroupKey); owner.ID != anaID {
		t.Errorf("after the move the owner is %+v", owner)
	}

	// Jane's own email now belongs to Ana, which an Auditor reads too.
	for _, cookie := range []*http.Cookie{admin, auditor} {
		people := server.people(cookie)
		if people[janeID].GatewayEmailOwnerID != anaID || people[janeID].GatewayIdentities != 0 || people[anaID].GatewayEmailOwnerID != "" || people[anaID].GatewayIdentities != 4 {
			t.Errorf("people = %+v", people)
		}
	}
	if list := server.call(auditor, http.MethodGet, "/management/people", "", http.StatusOK); strings.Contains(list, "hmac:") {
		t.Errorf("the list holds a fingerprint: %s", list)
	}

	for _, identity := range []string{"", "  ", "subject:", " subject: ", "SUBJECT:", "Subject:AbC"} {
		link(anaID, identity, false, http.StatusBadRequest)
	}
	link("unknown", "x@example.com", false, http.StatusNotFound)
	if _, err := handler.people.SetDisabled(t.Context(), janeID, true); err != nil {
		t.Fatal(err)
	}
	for _, isMove := range []bool{false, true} {
		identity := map[bool]string{false: "new@example.com", true: "jane.doe@example.com"}[isMove]
		if reply := link(janeID, identity, isMove, http.StatusConflict); !strings.Contains(reply, `"code":"person_inactive"`) {
			t.Errorf("to somebody disabled: %s", reply)
		}
	}
	if owner, _ := handler.people.OwnerOf(jane.APIGroupKey); owner.ID != anaID {
		t.Errorf("after a refused move the owner is %+v", owner)
	}

	// The event names the person, so its caller would undo the mask of an Operator.
	_, operator := signInAs(t, handler, access.RoleOperator)
	for cookie, want := range map[*http.Cookie]bool{operator: false, auditor: true} {
		events := server.call(cookie, http.MethodGet, "/management/audit/events", "", http.StatusOK)
		if !strings.Contains(events, "person.link_gateway") || strings.Contains(events, jane.APIGroupKey) != want {
			t.Errorf("the audit log with the caller %t = %s", want, events)
		}
	}
	if list := server.call(admin, http.MethodGet, "/management/people", "", http.StatusOK); !strings.Contains(list, `"has_gateway":true`) {
		t.Errorf("people = %s", list)
	}

	rows, err := handler.repo.SQL().QueryContext(t.Context(), `SELECT action || ' ' || target_id || ' ' || result || ' ' || details_json || ' ' || source_summary || ' ' || request_id FROM audit_events`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var log strings.Builder
	moved := 0
	for rows.Next() {
		var event string
		if err := rows.Scan(&event); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(event, "person.link_gateway "+anaID) && strings.Contains(event, `"caller":"`+jane.APIGroupKey+`"`) && strings.Contains(event, `"previous_person_id":"`+janeID+`"`) {
			moved++
		}
		log.WriteString(event + "\n")
	}
	if err := rows.Err(); err != nil || moved != 2 {
		t.Errorf("%d events of the move, %v, in\n%s", moved, err, log.String())
	}
	for _, identity := range []string{"example.com", "person-1", "ana.user"} {
		if strings.Contains(strings.ToLower(log.String()), identity) {
			t.Errorf("the audit log holds %q:\n%s", identity, log.String())
		}
	}
}

func TestLinkGatewayIdentityNeedsItsAuditEvent(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	_, admin := signInAs(t, handler, access.RoleAdmin)
	anaID, _ := signInAs(t, handler, access.RoleUser)
	path := "/management/people/" + anaID + "/gateway-identity"
	for _, role := range []access.Role{access.RoleOperator, access.RoleAuditor, access.RoleUser} {
		_, cookie := signInAs(t, handler, role)
		server.call(cookie, http.MethodPut, path, gatewayBody("x@example.com", false), http.StatusForbidden)
	}
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `DROP TABLE audit_events`); err != nil {
		t.Fatal(err)
	}
	server.call(admin, http.MethodPut, path, gatewayBody("x@example.com", false), http.StatusInternalServerError)
	if person, _ := handler.people.Person(anaID); len(person.Callers) != 0 {
		t.Errorf("linked without an audit event: %+v", person.Callers)
	}
}

// The reader of a name must not see the earlier owner after a move that stopped halfway.
func TestAHalfMoveIsRepairedByTheSameRequest(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	_, admin := signInAs(t, handler, access.RoleAdmin)
	anaID, _ := signInAs(t, handler, access.RoleUser)
	_, jane := linkGatewayCaller(t, handler, "jane.doe@example.com", "Jane Doe", "jane.doe@example.com")
	move := func(want int) {
		t.Helper()
		server.call(admin, http.MethodPut, "/management/people/"+anaID+"/gateway-identity", gatewayBody("jane.doe@example.com", true), want)
	}
	if _, err := handler.repo.SQL().ExecContext(t.Context(), fmt.Sprintf(`CREATE TRIGGER full BEFORE UPDATE ON ui_preferences WHEN NEW.pref_key LIKE '%%%s' BEGIN SELECT RAISE(ABORT, 'disk full'); END`, anaID)); err != nil {
		t.Fatal(err)
	}
	before := handler.repo.AnalyticsMetaRevision()
	move(http.StatusInternalServerError)
	if owner, isOwned := handler.people.OwnerOf(jane.APIGroupKey); isOwned || handler.repo.AnalyticsMetaRevision() == before {
		t.Errorf("after a failed second write the owner is %+v, and the names changed: %t", owner, handler.repo.AnalyticsMetaRevision() != before)
	}
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `DROP TRIGGER full`); err != nil {
		t.Fatal(err)
	}
	move(http.StatusOK)
	if owner, _ := handler.people.OwnerOf(jane.APIGroupKey); owner.ID != anaID {
		t.Errorf("after the repeat the owner is %+v", owner)
	}
}

// Such an email names nobody, so it cannot belong to somebody else.
func TestAnEmailThatNamesASubjectHasNoOwner(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	_, admin := signInAs(t, handler, access.RoleAdmin)
	linkGatewayCaller(t, handler, "subject:abc", "Jane Doe", "")
	for index, email := range []string{"subject:abc", "SUBJECT:abc", ""} {
		person, err := handler.people.SignIn(t.Context(), access.Person{Issuer: "https://id.example", Subject: fmt.Sprint(index), Email: email, Role: access.RoleUser}, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if owner := server.people(admin)[person.ID].GatewayEmailOwnerID; owner != "" {
			t.Errorf("%q belongs to %s", email, owner)
		}
	}
}

func TestAGatewayCallerIsNoClientKey(t *testing.T) {
	t.Parallel()
	server := newOwnKeysServer(t)
	handler := server.fixture.handler
	_, admin := signInAs(t, handler, access.RoleAdmin)
	janeID, jane := linkGatewayCaller(t, handler, "jane.doe@example.com", "Jane Doe", "jane.doe@example.com")
	reply := server.call(admin, http.MethodPut, "/management/client-key-owners", fmt.Sprintf(`{"key_fingerprint":%q,"person_id":""}`, jane.APIGroupKey), http.StatusConflict)
	if owner, _ := handler.people.OwnerOf(jane.APIGroupKey); owner.ID != janeID || !strings.Contains(reply, `"code":"key_missing"`) {
		t.Errorf("the owner is %+v after %s", owner, reply)
	}
	// An event would show an Operator whose caller it is.
	events, err := handler.repo.ListAuditEvents(t.Context(), 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Action == "client_key.assign" {
			t.Errorf("the refusal left %+v", event)
		}
	}
}
