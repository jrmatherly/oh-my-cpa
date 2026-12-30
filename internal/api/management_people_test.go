package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
)

func TestPeopleRoutes(t *testing.T) {
	t.Parallel()
	handler := peopleHandler(t)
	router := handler.Router()
	const people = "/api/v1/management/people"
	_, admin := signInAs(t, handler, access.RoleAdmin)
	id, operator := signInAs(t, handler, access.RoleOperator)
	_, auditor := signInAs(t, handler, access.RoleAuditor)
	call := func(cookie *http.Cookie, method, path, body string, want int) string {
		t.Helper()
		reply := serveWith(router, cookie, method, people+path, body)
		if reply.Code != want {
			t.Fatalf("%s %s %s = %d %s, want %d", method, path, body, reply.Code, reply.Body, want)
		}
		return reply.Body.String()
	}

	call(operator, http.MethodGet, "", "", http.StatusForbidden)
	list := call(auditor, http.MethodGet, "", "", http.StatusOK)
	if !strings.Contains(list, `"email":"operator@example.test"`) || strings.Contains(list, "id.example") || strings.Contains(list, t.Name()) {
		t.Errorf("list = %s", list)
	}
	call(auditor, http.MethodPut, "/"+id+"/status", `{"is_disabled":true}`, http.StatusForbidden)
	call(auditor, http.MethodDelete, "/"+id, "", http.StatusForbidden)

	call(admin, http.MethodPut, "/"+id+"/status", `{}`, http.StatusBadRequest)
	call(admin, http.MethodPut, "/unknown/status", `{"is_disabled":true}`, http.StatusNotFound)
	first := call(admin, http.MethodPut, "/"+id+"/status", `{"is_disabled":true}`, http.StatusOK)
	if second := call(admin, http.MethodPut, "/"+id+"/status", `{"is_disabled":true}`, http.StatusOK); first != second || !strings.Contains(first, `"is_disabled":true`) {
		t.Errorf("replies = %s then %s", first, second)
	}
	call(operator, http.MethodGet, "", "", http.StatusUnauthorized)
	call(admin, http.MethodPut, "/"+id+"/status", `{"is_disabled":false}`, http.StatusOK)
	call(admin, http.MethodDelete, "/"+id, "", http.StatusNoContent)
	call(admin, http.MethodDelete, "/"+id, "", http.StatusNoContent)

	events, err := handler.repo.ListAuditEvents(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, event := range events {
		if event.TargetID == id {
			seen[event.Action+" "+event.Result] = true
		}
	}
	for _, action := range []string{"person.disable", "person.enable", "person.delete"} {
		if !seen[action+" attempt"] || !seen[action+" success"] {
			t.Errorf("%s was not recorded: %v", action, seen)
		}
	}

	id, _ = signInAs(t, handler, access.RoleOperator)
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `DROP TABLE audit_events`); err != nil {
		t.Fatal(err)
	}
	call(admin, http.MethodPut, "/"+id+"/status", `{"is_disabled":true}`, http.StatusInternalServerError)
	call(admin, http.MethodDelete, "/"+id, "", http.StatusInternalServerError)
	if _, isActive := handler.people.Actor(id, 1<<62, handler.company.Settings()); !isActive {
		t.Error("a change happened without its audit event")
	}

	handler.people = nil
	key := serveWith(router, nil, http.MethodPost, "/api/auth/login", `{"password":"demo-fixture-management-key"}`).Result().Cookies()[0]
	call(key, http.MethodGet, "", "", http.StatusServiceUnavailable)
	call(key, http.MethodPut, "/"+id+"/status", `{"is_disabled":true}`, http.StatusServiceUnavailable)
	call(key, http.MethodDelete, "/"+id, "", http.StatusServiceUnavailable)
}
