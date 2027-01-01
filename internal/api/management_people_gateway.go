package api

import (
	"cmp"
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

// maxGatewayIdentityBytes leaves room above the 320 bytes of an email and the 255 of a subject.
const maxGatewayIdentityBytes = 1024

type GatewayIdentityRequestDTO struct {
	// Identity is the email, or `subject:` and the ID, that the provider gives the gateway.
	Identity string `json:"identity"`
	// IsMove takes the identity from the person it counts as now.
	IsMove bool `json:"is_move"`
}

// GatewayIdentityConflictDTO names the owner when the code is `gateway_identity_owned`.
type GatewayIdentityConflictDTO struct {
	Error   string `json:"error"`
	Code    string `json:"code"`
	OwnerID string `json:"owner_id,omitempty"`
}

// @Summary Link a gateway identity to a person
// @Description Count the requests of a Claude apps gateway identity, past ones included, as a person's. An identity of somebody else is refused unless is_move is set, and the earlier person then no longer sees those requests.
// @Tags People
// @Accept json
// @Produce json
// @Security CookieAuth
// @Param id path string true "Person ID"
// @Param body body GatewayIdentityRequestDTO true "The identity"
// @Success 200 {object} PersonDTO
// @Failure 400 {object} ErrorResponseDTO
// @Failure 401 {object} ErrorResponseDTO
// @Failure 404 {object} ErrorResponseDTO
// @Failure 409 {object} GatewayIdentityConflictDTO
// @Failure 500 {object} ErrorResponseDTO
// @Failure 503 {object} ErrorResponseDTO
// @Router /v1/management/people/{id}/gateway-identity [put]
func (h *Handler) linkGatewayIdentity(writer http.ResponseWriter, request *http.Request) {
	if !h.peopleReady(writer) {
		return
	}
	var input GatewayIdentityRequestDTO
	if err := decodeManagementJSON(writer, request, managementClientKeyBodyLimit, &input); err != nil {
		return
	}
	if name := usage.GatewayCallerName(input.Identity); name == "" || name == "subject:" {
		writeError(writer, http.StatusBadRequest, "identity must be an email, or subject: and an ID")
		return
	}
	if len(input.Identity) > maxGatewayIdentityBytes {
		writeError(writer, http.StatusBadRequest, "identity is too long")
		return
	}
	caller, err := h.operationsService().GatewayCallerID(input.Identity)
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	id := chi.URLParam(request, "id")
	details := map[string]any{"caller": caller}
	if owner, isOwned := h.people.OwnerOf(caller); isOwned && owner.ID != id {
		if !input.IsMove {
			writeJSON(writer, http.StatusConflict, GatewayIdentityConflictDTO{
				Error: "the identity belongs to " + cmp.Or(maskedPersonName(owner), owner.ID), Code: "gateway_identity_owned", OwnerID: owner.ID,
			})
			return
		}
		details["previous_person_id"] = owner.ID
	}
	if h.changeAudited(writer, request, "person.link_gateway", "person", id, details, func() error {
		// A closed browser must not stop a move between its two writes.
		err := h.people.LinkGateway(context.WithoutCancel(request.Context()), id, caller, input.IsMove)
		// A failed move can have taken the caller from its earlier owner.
		h.repo.CallerNamesChanged()
		return err
	}) {
		h.writePerson(writer, request, id)
	}
}
