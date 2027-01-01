package api

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/operations"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

// PersonDTO is somebody who signed in with a company account. The issuer and the subject stay here.
type PersonDTO struct {
	ID           string      `json:"id"`
	Name         string      `json:"name,omitempty"`
	Email        string      `json:"email,omitempty"`
	Role         access.Role `json:"role,omitempty"`
	IsDisabled   bool        `json:"is_disabled"`
	LastSignInMS int64       `json:"last_sign_in_ms"`
	// Keys are the person's working keys, or null when CPA's list could not be read.
	Keys []PersonKeyDTO `json:"keys"`
	// GatewayIdentities is how many identities of the Claude apps gateway count as the person's.
	GatewayIdentities int `json:"gateway_identities"`
	// GatewayEmailOwnerID is somebody else whose requests those with this person's email count as.
	GatewayEmailOwnerID string `json:"gateway_email_owner_id,omitempty"`
}

type PersonKeyDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Mask string `json:"mask"`
}

type PeopleResponseDTO struct {
	People []PersonDTO `json:"people"`
	// HasGateway says that the kept request records hold one through the Claude apps gateway. Every
	// email counts as an identity, so without this a console that has no gateway would speak of one.
	HasGateway bool `json:"has_gateway"`
}

type ClientKeyOwnerRequestDTO struct {
	KeyFingerprint string `json:"key_fingerprint"`
	// PersonID is empty to take the owner away.
	PersonID string `json:"person_id"`
}

type PersonStatusRequestDTO struct {
	IsDisabled *bool `json:"is_disabled"`
}

// peopleDTOs adds the working keys of each person. Without CPA, somebody who ever had a key gets
// null, because their keys may still work.
func (h *Handler) peopleDTOs(ctx context.Context, people ...access.Person) []PersonDTO {
	keys, err := h.operationsService().KeysOfPeople(ctx, people)
	if err != nil {
		slog.Warn("the working keys of people could not be read", "error", err)
	}
	reply := make([]PersonDTO, 0, len(people))
	for _, person := range people {
		dto := PersonDTO{
			ID: person.ID, Name: person.Name, Email: person.Email, Role: person.Role,
			IsDisabled: person.IsDisabled, LastSignInMS: person.LastSignInMS,
			GatewayIdentities: len(person.Callers) - len(person.KeyCallers()),
		}
		if owner, isOwned := h.people.OwnerOf(h.gatewayCaller(person.Email)); isOwned && owner.ID != person.ID {
			dto.GatewayEmailOwnerID = owner.ID
		}
		if err == nil || len(person.KeyCallers()) == 0 {
			dto.Keys = []PersonKeyDTO{}
		}
		for _, key := range keys[person.ID] {
			dto.Keys = append(dto.Keys, PersonKeyDTO{ID: key.ID, Name: key.Name, Mask: key.Mask})
		}
		reply = append(reply, dto)
	}
	return reply
}

func (h *Handler) peopleReady(writer http.ResponseWriter) bool {
	writer.Header().Set("Cache-Control", "no-store")
	if h.people == nil {
		writeError(writer, http.StatusServiceUnavailable, "the people could not be loaded; see the console's log")
		return false
	}
	return true
}

// @Summary List people
// @Description List everybody who signed in with a company account, with the masks of their working keys.
// @Tags People
// @Produce json
// @Security CookieAuth
// @Success 200 {object} PeopleResponseDTO
// @Failure 401 {object} ErrorResponseDTO
// @Failure 500 {object} ErrorResponseDTO
// @Failure 503 {object} ErrorResponseDTO
// @Router /v1/management/people [get]
func (h *Handler) listPeople(writer http.ResponseWriter, request *http.Request) {
	if !h.peopleReady(writer) {
		return
	}
	hasGateway, err := h.repo.HasGatewayRequests(request.Context())
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, PeopleResponseDTO{People: h.peopleDTOs(request.Context(), h.people.List()...), HasGateway: hasGateway})
}

// @Summary Disable or enable a person
// @Description Disabling ends every session of the person, refuses their next sign-in and revokes their keys. If CPA cannot be changed, the person is disabled all the same, and the reply lists the keys that still work.
// @Tags People
// @Accept json
// @Produce json
// @Security CookieAuth
// @Param id path string true "Person ID"
// @Param body body PersonStatusRequestDTO true "The new state"
// @Success 200 {object} PersonDTO
// @Failure 400 {object} ErrorResponseDTO
// @Failure 401 {object} ErrorResponseDTO
// @Failure 404 {object} ErrorResponseDTO
// @Failure 500 {object} ErrorResponseDTO
// @Failure 503 {object} ErrorResponseDTO
// @Router /v1/management/people/{id}/status [put]
func (h *Handler) putPersonStatus(writer http.ResponseWriter, request *http.Request) {
	if !h.peopleReady(writer) {
		return
	}
	var input PersonStatusRequestDTO
	if !readAgentInput(writer, request, &input) {
		return
	}
	if input.IsDisabled == nil {
		writeError(writer, http.StatusBadRequest, "is_disabled is required")
		return
	}
	id := chi.URLParam(request, "id")
	action := "person.enable"
	if *input.IsDisabled {
		action = "person.disable"
	}
	if h.changePerson(writer, request, action, id, func(details map[string]any) error {
		if _, err := h.people.SetDisabled(request.Context(), id, *input.IsDisabled); err != nil {
			return err
		}
		if !*input.IsDisabled {
			return nil
		}
		count, err := h.revokeKeysOf(request, id)
		details["revoked_keys"] = count
		if err != nil {
			// The person is out. That their keys still work is an event of its own.
			_ = h.recordAudit(request, "person.revoke_keys", "person", id, "failure", map[string]any{"error": err.Error()})
		}
		return nil
	}) {
		h.writePerson(writer, request, id)
	}
}

func (h *Handler) writePerson(writer http.ResponseWriter, request *http.Request, id string) {
	person, ok := h.people.Person(id)
	if !ok {
		writeError(writer, http.StatusNotFound, "the person is not known")
		return
	}
	writeJSON(writer, http.StatusOK, h.peopleDTOs(request.Context(), person)[0])
}

// revokeKeysOf goes on when the browser leaves, because the person may be out already.
func (h *Handler) revokeKeysOf(request *http.Request, id string) (int, error) {
	count, err := h.operationsService().RevokeKeysOf(context.WithoutCancel(request.Context()), h.people, id)
	h.clientKeysChanged()
	if err != nil {
		return 0, err
	}
	return count, nil
}

// @Summary Delete a person
// @Description Remove a person, end their sessions and revoke their keys. They can sign in again while a group gives them a role. If CPA cannot be changed, the person stays and is disabled.
// @Tags People
// @Security CookieAuth
// @Param id path string true "Person ID"
// @Success 204 "No Content"
// @Failure 401 {object} ErrorResponseDTO
// @Failure 409 {object} ErrorResponseDTO
// @Failure 500 {object} ErrorResponseDTO
// @Failure 502 {object} ErrorResponseDTO
// @Failure 503 {object} ErrorResponseDTO
// @Router /v1/management/people/{id} [delete]
func (h *Handler) deletePerson(writer http.ResponseWriter, request *http.Request) {
	if !h.peopleReady(writer) {
		return
	}
	id := chi.URLParam(request, "id")
	if h.changePerson(writer, request, "person.delete", id, func(details map[string]any) error {
		// Disabled first, so that no key can appear between the revoke and the delete.
		if _, err := h.people.SetDisabled(request.Context(), id, true); err != nil && !errors.Is(err, access.ErrPersonNotFound) {
			return err
		}
		details["is_disabled"] = true // it stays so when the rest fails
		count, err := h.revokeKeysOf(request, id)
		if err != nil {
			return keyChangeError{err}
		}
		details["revoked_keys"] = count
		return h.people.Delete(request.Context(), id)
	}) {
		h.repo.CallerNamesChanged()
		writer.WriteHeader(http.StatusNoContent)
	}
}

// @Summary Revoke a person's keys
// @Description End every working key of a person. Their sessions and their role stay as they are.
// @Tags People
// @Produce json
// @Security CookieAuth
// @Param id path string true "Person ID"
// @Success 200 {object} PersonDTO
// @Failure 401 {object} ErrorResponseDTO
// @Failure 404 {object} ErrorResponseDTO
// @Failure 409 {object} ErrorResponseDTO
// @Failure 500 {object} ErrorResponseDTO
// @Failure 502 {object} ErrorResponseDTO
// @Failure 503 {object} ErrorResponseDTO
// @Router /v1/management/people/{id}/revoke-keys [post]
func (h *Handler) revokePersonKeys(writer http.ResponseWriter, request *http.Request) {
	if !h.peopleReady(writer) {
		return
	}
	id := chi.URLParam(request, "id")
	if h.changePerson(writer, request, "person.revoke_keys", id, func(details map[string]any) error {
		if _, ok := h.people.Person(id); !ok {
			return access.ErrPersonNotFound
		}
		count, err := h.revokeKeysOf(request, id)
		if err != nil {
			return keyChangeError{err}
		}
		details["revoked_keys"] = count
		return nil
	}) {
		h.writePerson(writer, request, id)
	}
}

// @Summary Set the owner of a client key
// @Description Give a working key without an owner to a person, who then sees all its past requests, or take the owner away. The key itself does not change.
// @Tags People
// @Accept json
// @Security CookieAuth
// @Param body body ClientKeyOwnerRequestDTO true "The key's usage fingerprint and its owner"
// @Success 204 "No Content"
// @Failure 400 {object} ErrorResponseDTO
// @Failure 401 {object} ErrorResponseDTO
// @Failure 404 {object} ErrorResponseDTO
// @Failure 409 {object} ErrorResponseDTO
// @Failure 500 {object} ErrorResponseDTO
// @Failure 502 {object} ErrorResponseDTO
// @Failure 503 {object} ErrorResponseDTO
// @Router /v1/management/client-key-owners [put]
func (h *Handler) putClientKeyOwner(writer http.ResponseWriter, request *http.Request) {
	if !h.peopleReady(writer) {
		return
	}
	var input ClientKeyOwnerRequestDTO
	if err := decodeManagementJSON(writer, request, managementClientKeyBodyLimit, &input); err != nil {
		return
	}
	if input.KeyFingerprint == "" {
		writeError(writer, http.StatusBadRequest, "key_fingerprint is required")
		return
	}
	if usage.IsGatewayCaller(input.KeyFingerprint) {
		// Before the audit event, which would show an Operator whose caller it is.
		writeErrorCode(writer, http.StatusConflict, "key_missing", "CPA has no such key")
		return
	}
	details := map[string]any{"person_id": input.PersonID}
	if owner, isOwned := h.people.OwnerOf(input.KeyFingerprint); isOwned {
		details["previous_person_id"] = owner.ID
	}
	if h.changeAudited(writer, request, "client_key.assign", "client_api_key", input.KeyFingerprint, details, func() error {
		if input.PersonID == "" {
			return h.people.RemoveCaller(request.Context(), input.KeyFingerprint)
		}
		return h.operationsService().AssignKey(request.Context(), h.people, input.KeyFingerprint, input.PersonID)
	}) {
		h.clientKeysChanged()
		writer.WriteHeader(http.StatusNoContent)
	}
}

// keyChangeError marks a failure of CPA, which is answered as one and not as an internal error.
type keyChangeError struct{ error }

func (h *Handler) changePerson(writer http.ResponseWriter, request *http.Request, action, id string, change func(details map[string]any) error) bool {
	details := map[string]any{}
	return h.changeAudited(writer, request, action, "person", id, details, func() error { return change(details) })
}

// changeAudited changes nothing unless the audit log took the attempt. The change may add to the
// details of the event that ends it. It answers every failure itself.
func (h *Handler) changeAudited(writer http.ResponseWriter, request *http.Request, action, targetType, id string, details map[string]any, change func() error) bool {
	if err := h.recordAudit(request, action, targetType, id, "attempt", maps.Clone(details)); err != nil {
		writeAuditFailure(writer, "the change was not made, because it could not be recorded in the audit log")
		return false
	}
	err := change()
	result := "success"
	if err != nil {
		result = "failure"
		details["error"] = err.Error()
	}
	_ = h.recordAudit(request, action, targetType, id, result, details)
	var ofCPA keyChangeError
	switch {
	case err == nil:
	case errors.As(err, &ofCPA):
		writeOwnKeyError(writer, ofCPA.error)
	case errors.Is(err, operations.ErrKeysUnread):
		writeCPAFacadeError(writer, err)
	case errors.Is(err, access.ErrPersonNotFound):
		writeError(writer, http.StatusNotFound, "the person is not known")
	case errors.Is(err, access.ErrCallerOwned):
		writeErrorCode(writer, http.StatusConflict, "key_owned", "the key already belongs to somebody")
	case errors.Is(err, operations.ErrOwnKeyMissing):
		writeErrorCode(writer, http.StatusConflict, "key_missing", "CPA has no such key")
	case errors.Is(err, access.ErrPersonDisabled), errors.Is(err, access.ErrNoRole):
		writeErrorCode(writer, http.StatusConflict, "person_inactive", "the person is disabled or has no role")
	default:
		writeInternalError(writer, err)
	}
	return err == nil
}
