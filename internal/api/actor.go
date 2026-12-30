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
	if h.company == nil {
		return access.Actor{}, false // turning company sign-in off ends its sessions
	}
	return h.people.Actor(session.PersonID, session.StartedAt, h.company.Settings())
}

// signedInAs tells the browser who it belongs to. A person's email and subject stay here.
func signedInAs(actor access.Actor) AuthSessionResponseDTO {
	return AuthSessionResponseDTO{
		Authenticated: true,
		Role:          actor.Role,
		Name:          actor.Name,
		Identity:      cmp.Or(actor.ID, string(actor.Kind)),
	}
}
