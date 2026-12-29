package api

import (
	"net/http"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
)

// actorOf names who holds the session of a request, or reports that nobody does. A person's
// row is read on every request, so disabling somebody counts at once.
func (h *Handler) actorOf(request *http.Request) (access.Actor, bool) {
	session, ok := h.auth.Session(request)
	if !ok {
		return access.Actor{}, false
	}
	if session.PersonID == "" {
		return access.ManagementKey, true
	}
	return h.people.Actor(session.PersonID, session.StartedAt)
}
