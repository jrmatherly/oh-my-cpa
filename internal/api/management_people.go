package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
)

// PersonDTO is somebody who signed in with a company account. The issuer and the subject stay here.
type PersonDTO struct {
	ID           string      `json:"id"`
	Name         string      `json:"name,omitempty"`
	Email        string      `json:"email,omitempty"`
	Role         access.Role `json:"role,omitempty"`
	IsDisabled   bool        `json:"is_disabled"`
	LastSignInMS int64       `json:"last_sign_in_ms"`
}

type PeopleResponseDTO struct {
	People []PersonDTO `json:"people"`
}

type PersonStatusRequestDTO struct {
	IsDisabled *bool `json:"is_disabled"`
}

func personDTO(person access.Person) PersonDTO {
	return PersonDTO{
		ID: person.ID, Name: person.Name, Email: person.Email, Role: person.Role,
		IsDisabled: person.IsDisabled, LastSignInMS: person.LastSignInMS,
	}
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
// @Description List everybody who signed in with a company account.
// @Tags People
// @Produce json
// @Security CookieAuth
// @Success 200 {object} PeopleResponseDTO
// @Failure 401 {object} ErrorResponseDTO
// @Failure 503 {object} ErrorResponseDTO
// @Router /v1/management/people [get]
func (h *Handler) listPeople(writer http.ResponseWriter, _ *http.Request) {
	if !h.peopleReady(writer) {
		return
	}
	reply := PeopleResponseDTO{People: []PersonDTO{}}
	for _, person := range h.people.List() {
		reply.People = append(reply.People, personDTO(person))
	}
	writeJSON(writer, http.StatusOK, reply)
}

// @Summary Disable or enable a person
// @Description Disabling ends every session of the person and refuses their next sign-in.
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
	var person access.Person
	if h.changePerson(writer, request, action, id, func() (err error) {
		person, err = h.people.SetDisabled(request.Context(), id, *input.IsDisabled)
		return err
	}) {
		writeJSON(writer, http.StatusOK, personDTO(person))
	}
}

// @Summary Delete a person
// @Description Remove a person and end their sessions. They can sign in again while a group gives them a role.
// @Tags People
// @Security CookieAuth
// @Param id path string true "Person ID"
// @Success 204 "No Content"
// @Failure 401 {object} ErrorResponseDTO
// @Failure 500 {object} ErrorResponseDTO
// @Failure 503 {object} ErrorResponseDTO
// @Router /v1/management/people/{id} [delete]
func (h *Handler) deletePerson(writer http.ResponseWriter, request *http.Request) {
	if !h.peopleReady(writer) {
		return
	}
	id := chi.URLParam(request, "id")
	if h.changePerson(writer, request, "person.delete", id, func() error { return h.people.Delete(request.Context(), id) }) {
		writer.WriteHeader(http.StatusNoContent)
	}
}

// changePerson changes nothing unless the audit log took the attempt. It answers every failure itself.
func (h *Handler) changePerson(writer http.ResponseWriter, request *http.Request, action, id string, change func() error) bool {
	if err := h.recordAudit(request, action, "person", id, "attempt", nil); err != nil {
		writeError(writer, http.StatusInternalServerError, "the change was not made, because it could not be recorded in the audit log")
		return false
	}
	err := change()
	result := "success"
	if err != nil {
		result = "failure"
	}
	_ = h.recordAudit(request, action, "person", id, result, nil)
	switch {
	case errors.Is(err, access.ErrPersonNotFound):
		writeError(writer, http.StatusNotFound, "the person is not known")
	case err != nil:
		writeInternalError(writer, err)
	}
	return err == nil
}
