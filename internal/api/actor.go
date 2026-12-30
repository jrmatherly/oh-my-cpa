package api

import (
	"cmp"
	"net/http"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
)

// actorOf names who holds the session of a request, or reports that nobody does. A person
// is looked up on every request, so disabling somebody counts at once.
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

// signedInAs tells the browser who it belongs to. A person's email, subject and groups stay here.
func signedInAs(actor access.Actor) AuthSessionResponseDTO {
	return AuthSessionResponseDTO{
		Authenticated: true,
		Role:          actor.Role,
		Name:          actor.Name,
		Identity:      cmp.Or(actor.ID, string(actor.Kind)),
	}
}
