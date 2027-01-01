package api

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/operations"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
)

// The routes under /api/v1/me serve what belongs to the person who is signed in. None takes a
// parameter that names a person, and their replies have types of their own, so that a field that
// somebody adds to a request record does not reach them.

// OwnUsageNumbersDTO counts requests the way Insights does: input includes what came from the cache.
type OwnUsageNumbersDTO struct {
	Requests     int64 `json:"requests"`
	Failed       int64 `json:"failed"`
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	CachedTokens int64 `json:"cached_tokens"`
	TotalTokens  int64 `json:"total_tokens"`
	// CostUSD follows list prices. It leaves out the unpriced requests.
	CostUSD          float64 `json:"cost_usd"`
	UnpricedRequests int64   `json:"unpriced_requests"`
}

type OwnUsageBucketDTO struct {
	StartMS int64 `json:"start_ms"`
	OwnUsageNumbersDTO
}

type OwnModelUsageDTO struct {
	Model string `json:"model"`
	OwnUsageNumbersDTO
}

type OwnKeyUsageDTO struct {
	ID string `json:"id"`
	OwnUsageNumbersDTO
}

type OwnUsageWindowDTO struct {
	Preset string `json:"preset"`
	FromMS int64  `json:"from"`
	ToMS   int64  `json:"to"`
}

// OwnUsageResponseDTO holds only the buckets, models and keys that have requests.
type OwnUsageResponseDTO struct {
	Window   OwnUsageWindowDTO   `json:"window"`
	BucketMS int64               `json:"bucket_ms"`
	Totals   OwnUsageNumbersDTO  `json:"totals"`
	Buckets  []OwnUsageBucketDTO `json:"buckets"`
	Models   []OwnModelUsageDTO  `json:"models"`
	Keys     []OwnKeyUsageDTO    `json:"keys"`
}

type OwnRequestDTO struct {
	RequestID      string `json:"request_id"`
	TimestampMS    int64  `json:"timestamp_ms"`
	Model          string `json:"model"`
	Failed         bool   `json:"failed"`
	FailStatusCode int    `json:"fail_status_code"`
	InputTokens    int64  `json:"input_tokens"`
	OutputTokens   int64  `json:"output_tokens"`
	CachedTokens   int64  `json:"cached_tokens"`
	TotalTokens    int64  `json:"total_tokens"`
	// CostUSD is null for a request without a known price.
	CostUSD   *float64 `json:"cost_usd"`
	LatencyMS int64    `json:"latency_ms"`
	KeyID     string   `json:"key_id"`
	KeyName   string   `json:"key_name"`
	// IsGateway marks a request through the Claude apps gateway, which used no key of the person.
	IsGateway bool `json:"is_gateway"`
}

type OwnRequestsResponseDTO struct {
	Items      []OwnRequestDTO `json:"items"`
	NextCursor string          `json:"next_cursor"`
	HasMore    bool            `json:"has_more"`
}

const ownRequestsPageSize = 50

// ownPerson returns who is signed in, or answers for the management key, which names nobody.
func (h *Handler) ownPerson(writer http.ResponseWriter, request *http.Request) (access.Person, bool) {
	if !h.peopleReady(writer) {
		return access.Person{}, false
	}
	person, ok := h.people.Person(access.ActorFrom(request.Context()).ID)
	if !ok {
		writeErrorCode(writer, http.StatusForbidden, "person_required", "sign in with a company account to see your own usage and keys")
	}
	return person, ok
}

// ownWindow reads the preset, the only choice a person has about the window.
func ownWindow(writer http.ResponseWriter, request *http.Request) (OwnUsageWindowDTO, bool) {
	preset := request.URL.Query().Get("preset")
	if !slices.Contains([]string{"24h", "7d", "30d"}, preset) {
		writeError(writer, http.StatusBadRequest, "preset must be one of 24h, 7d, 30d")
		return OwnUsageWindowDTO{}, false
	}
	nowMS := time.Now().UnixMilli()
	return OwnUsageWindowDTO{Preset: preset, FromMS: nowMS - dashboardPresets[preset].Milliseconds(), ToMS: nowMS}, true
}

func (n *OwnUsageNumbersDTO) add(row repository.UsageMeasures) {
	n.Requests += row.Requests
	n.Failed += row.Failures
	n.InputTokens += row.Accounting.PromptTokens
	n.OutputTokens += row.Accounting.CompletionTokens
	n.CachedTokens += row.Accounting.EffectiveCacheReadTokens
	n.TotalTokens += row.Accounting.EffectiveTotalTokens
	n.CostUSD += float64(row.CostNanos) / 1e9
	n.UnpricedRequests += row.Requests - row.CostedRequests
}

// @Summary Show my usage
// @Description Totals, a time series, models and keys of the signed-in person's own requests. The cost is an estimate from list prices.
// @Tags Me
// @Produce json
// @Security CookieAuth
// @Param preset query string true "The window" Enums(24h, 7d, 30d)
// @Success 200 {object} OwnUsageResponseDTO
// @Failure 400 {object} ErrorResponseDTO
// @Failure 401 {object} ErrorResponseDTO
// @Failure 403 {object} ErrorResponseDTO
// @Failure 500 {object} ErrorResponseDTO
// @Failure 503 {object} ErrorResponseDTO
// @Router /v1/me/usage [get]
func (h *Handler) getOwnUsage(writer http.ResponseWriter, request *http.Request) {
	person, ok := h.ownPerson(writer, request)
	if !ok {
		return
	}
	window, ok := ownWindow(writer, request)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), h.queryTimeout())
	defer cancel()
	facts, err := h.repo.QueryUsageFacts(ctx, repository.UsageFactQuery{
		InstanceID: defaultInstanceID(), FromMS: window.FromMS, ToMS: window.ToMS,
		BucketMS:   dashboardBucketWidth(dashboardPresets[window.Preset]).Milliseconds(),
		Dimensions: []repository.UsageDimension{repository.UsageDimensionModel, repository.UsageDimensionKey},
		Filters:    map[repository.UsageDimension][]string{repository.UsageDimensionKey: person.CallerKeys()},
	})
	if err != nil {
		h.writeUsageQueryError(writer, err)
		return
	}
	window.FromMS, window.ToMS = facts.FromMS, facts.ToMS
	reply := OwnUsageResponseDTO{
		Window: window, BucketMS: facts.BucketMS,
		Buckets: []OwnUsageBucketDTO{}, Models: []OwnModelUsageDTO{}, Keys: []OwnKeyUsageDTO{},
	}
	buckets, models, keys := map[int64]OwnUsageNumbersDTO{}, map[string]OwnUsageNumbersDTO{}, map[string]OwnUsageNumbersDTO{}
	for _, row := range facts.Rows {
		reply.Totals.add(row.UsageMeasures)
		addOwnUsage(buckets, row.StartMS, row.UsageMeasures)
		addOwnUsage(models, row.Keys[0], row.UsageMeasures)
		addOwnUsage(keys, row.Keys[1], row.UsageMeasures)
	}
	for _, start := range slices.Sorted(maps.Keys(buckets)) {
		reply.Buckets = append(reply.Buckets, OwnUsageBucketDTO{start, buckets[start]})
	}
	for _, model := range byTokens(models) {
		reply.Models = append(reply.Models, OwnModelUsageDTO{model, models[model]})
	}
	for _, key := range byTokens(keys) {
		reply.Keys = append(reply.Keys, OwnKeyUsageDTO{key, keys[key]})
	}
	writeJSON(writer, http.StatusOK, reply)
}

func addOwnUsage[K comparable](groups map[K]OwnUsageNumbersDTO, key K, row repository.UsageMeasures) {
	numbers := groups[key]
	numbers.add(row)
	groups[key] = numbers
}

// byTokens lists the group with the most tokens first.
func byTokens(groups map[string]OwnUsageNumbersDTO) []string {
	return slices.SortedFunc(maps.Keys(groups), func(a, b string) int {
		return cmp.Or(cmp.Compare(groups[b].TotalTokens, groups[a].TotalTokens), cmp.Compare(a, b))
	})
}

// @Summary List my requests
// @Description The signed-in person's own requests, newest first, 50 at a time.
// @Tags Me
// @Produce json
// @Security CookieAuth
// @Param preset query string true "The window" Enums(24h, 7d, 30d)
// @Param cursor query string false "next_cursor of the previous page"
// @Success 200 {object} OwnRequestsResponseDTO
// @Failure 400 {object} ErrorResponseDTO
// @Failure 401 {object} ErrorResponseDTO
// @Failure 403 {object} ErrorResponseDTO
// @Failure 409 {object} ErrorResponseDTO
// @Failure 500 {object} ErrorResponseDTO
// @Failure 503 {object} ErrorResponseDTO
// @Router /v1/me/requests [get]
func (h *Handler) listOwnRequests(writer http.ResponseWriter, request *http.Request) {
	person, ok := h.ownPerson(writer, request)
	if !ok {
		return
	}
	window, ok := ownWindow(writer, request)
	if !ok {
		return
	}
	cursor := request.URL.Query().Get("cursor")
	if err := repository.ValidUsageCursor(cursor); err != nil {
		writeError(writer, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), h.queryTimeout())
	defer cancel()
	page, err := h.repo.ListUsageEvents(ctx, repository.UsageEventFilter{
		InstanceID: defaultInstanceID(), FromMS: window.FromMS, ToMS: window.ToMS,
		APIGroupKeys: person.CallerKeys(), Cursor: cursor, Limit: ownRequestsPageSize,
	})
	if errors.Is(err, repository.ErrUsageCursorStale) {
		writeErrorCode(writer, http.StatusConflict, "cursor_stale", "the pagination cursor is no longer valid; reload the first page")
		return
	}
	if err != nil {
		h.writeUsageQueryError(writer, err)
		return
	}
	// A name is only a label, so the requests are served without it when it cannot be read.
	names, _ := h.repo.ClientKeyAliasesFor(ctx, defaultInstanceID(), person.CallerKeys())
	reply := OwnRequestsResponseDTO{Items: []OwnRequestDTO{}, NextCursor: page.NextCursor, HasMore: page.HasMore}
	for _, row := range page.Items {
		item := OwnRequestDTO{
			RequestID: row.RequestID, TimestampMS: row.TimestampMS, Model: row.Model,
			Failed: row.Failed, FailStatusCode: row.FailStatusCode, CostUSD: row.CostUSD, LatencyMS: row.LatencyMS,
			KeyID: row.APIGroupKey, KeyName: names[row.APIGroupKey],
			IsGateway: slices.ContainsFunc(person.Callers, func(caller access.Caller) bool {
				return caller.IsGateway && caller.Key == row.APIGroupKey
			}),
		}
		item.InputTokens, item.OutputTokens, item.CachedTokens, item.TotalTokens = repository.NormalizeEventPartition(repository.EventPartitionInput{
			IsCanonical: row.Accounting != nil && row.Accounting.Status == "complete",
			Provider:    row.Provider, ExecutorType: row.ExecutorType, Endpoint: row.Endpoint,
			InputTokens: row.Tokens.InputTokens, OutputTokens: row.Tokens.OutputTokens, ReasoningTokens: row.Tokens.ReasoningTokens,
			CachedTokens: row.Tokens.CachedTokens, CacheReadTokens: row.Tokens.CacheReadTokens,
			CacheCreationTokens: row.Tokens.CacheCreationTokens, TotalTokens: row.Tokens.TotalTokens,
		})
		reply.Items = append(reply.Items, item)
	}
	writeJSON(writer, http.StatusOK, reply)
}

type OwnKeysResponseDTO struct {
	Keys []operations.OwnKey `json:"keys"`
	// Limit is how many working keys stop the person from creating another.
	Limit int `json:"limit"`
}

type OwnKeyCreateRequestDTO struct {
	Name string `json:"name"`
}

type OwnKeyCreatedResponseDTO struct {
	// Secret is the key itself. No other reply holds it.
	Secret string            `json:"secret"`
	Key    operations.OwnKey `json:"key"`
}

// @Summary List my keys
// @Description The signed-in person's working keys, the oldest first, as masks.
// @Tags Me
// @Produce json
// @Security CookieAuth
// @Success 200 {object} OwnKeysResponseDTO
// @Failure 401 {object} ErrorResponseDTO
// @Failure 403 {object} ErrorResponseDTO
// @Failure 502 {object} ErrorResponseDTO
// @Failure 503 {object} ErrorResponseDTO
// @Router /v1/me/keys [get]
func (h *Handler) listOwnKeys(writer http.ResponseWriter, request *http.Request) {
	person, ok := h.ownPerson(writer, request)
	if !ok {
		return
	}
	keys, err := h.operationsService().OwnKeys(request.Context(), person)
	if err != nil {
		writeCPAFacadeError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, OwnKeysResponseDTO{Keys: keys, Limit: operations.MaxOwnKeys})
}

// @Summary Create a key of my own
// @Description Create a CPA key that belongs to the signed-in person. The reply holds the key once, after CPA has stored it. Refused while 10 of the person's keys work.
// @Tags Me
// @Accept json
// @Produce json
// @Security CookieAuth
// @Param body body OwnKeyCreateRequestDTO true "The name of the key"
// @Success 201 {object} OwnKeyCreatedResponseDTO
// @Failure 400 {object} ErrorResponseDTO
// @Failure 401 {object} ErrorResponseDTO
// @Failure 403 {object} ErrorResponseDTO
// @Failure 409 {object} ErrorResponseDTO
// @Failure 500 {object} ErrorResponseDTO
// @Failure 502 {object} ErrorResponseDTO
// @Failure 503 {object} ErrorResponseDTO
// @Router /v1/me/keys [post]
func (h *Handler) createOwnKey(writer http.ResponseWriter, request *http.Request) {
	person, ok := h.ownPerson(writer, request)
	if !ok {
		return
	}
	var input OwnKeyCreateRequestDTO
	if err := decodeManagementJSON(writer, request, managementClientKeyBodyLimit, &input); err != nil {
		return
	}
	secret := operations.NewClientKey()
	id, err := h.repo.UsageClientKeyFingerprint(secret)
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	var key operations.OwnKey
	if h.changeOwnKey(writer, request, "api_key.create", id, func(service *operations.Service) (err error) {
		key, err = service.CreateOwnKey(request.Context(), h.people, person.ID, input.Name, secret)
		return err
	}) {
		writeJSON(writer, http.StatusCreated, OwnKeyCreatedResponseDTO{Secret: secret, Key: key})
	}
}

// @Summary Revoke a key of my own
// @Description End a key of the signed-in person. CPA refuses new requests with it. Its past usage stays theirs.
// @Tags Me
// @Security CookieAuth
// @Param id path string true "The ID of the key"
// @Success 204 "No Content"
// @Failure 401 {object} ErrorResponseDTO
// @Failure 403 {object} ErrorResponseDTO
// @Failure 404 {object} ErrorResponseDTO
// @Failure 409 {object} ErrorResponseDTO
// @Failure 500 {object} ErrorResponseDTO
// @Failure 502 {object} ErrorResponseDTO
// @Failure 503 {object} ErrorResponseDTO
// @Router /v1/me/keys/{id} [delete]
func (h *Handler) revokeOwnKey(writer http.ResponseWriter, request *http.Request) {
	person, ok := h.ownPerson(writer, request)
	if !ok {
		return
	}
	id, err := url.PathUnescape(chi.URLParam(request, "id"))
	if err != nil || !person.HasCaller(id) {
		writeOwnKeyError(writer, operations.ErrOwnKeyMissing)
		return
	}
	if h.changeOwnKey(writer, request, "api_key.delete", id, func(service *operations.Service) error {
		return service.RevokeOwnKey(request.Context(), h.people, person.ID, id)
	}) {
		writer.WriteHeader(http.StatusNoContent)
	}
}

// changeOwnKey is changeAudited for a change of the person's own keys.
func (h *Handler) changeOwnKey(writer http.ResponseWriter, request *http.Request, action, id string, change func(*operations.Service) error) bool {
	return h.changeAudited(writer, request, action, "client_api_key", id, map[string]any{"own": true}, func() error {
		err := change(h.operationsService())
		h.clientKeysChanged()
		if err != nil {
			return keyChangeError{err}
		}
		return nil
	})
}

// clientKeysChanged drops what the console remembers of CPA's client keys. A failed change counts
// too, because CPA may have taken it.
func (h *Handler) clientKeysChanged() {
	h.invalidateClientKeyCatalog()
	h.invalidateCoordinator("management-client-keys", "management-config")
}

func writeOwnKeyError(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, repository.ErrClientKeyAliasInvalid):
		writeError(writer, http.StatusBadRequest, "a name of 1 to 64 characters is required")
	case errors.Is(err, operations.ErrOwnKeyLimit):
		writeErrorCode(writer, http.StatusConflict, "own_key_limit", err.Error())
	case errors.Is(err, operations.ErrOwnKeyMissing):
		writeError(writer, http.StatusNotFound, "you have no such key")
	case errors.Is(err, access.ErrPersonDisabled), errors.Is(err, access.ErrPersonNotFound), errors.Is(err, access.ErrNoRole):
		writeRoleForbidden(writer) // the person lost access after this request came in
	case errors.Is(err, access.ErrStore):
		writeInternalError(writer, err)
	case err.Error() == providerWriteBusyCode:
		writeProviderWriteError(writer, errProviderWriteBusy)
	default:
		writeCPAFacadeError(writer, err)
	}
}

// isOwnedByOther says whether a key belongs to a person other than the actor. A request that is
// sent with it would count as that person's.
func (h *Handler) isOwnedByOther(ctx context.Context, keyID string) bool {
	if h.people == nil {
		return false
	}
	owner, isOwned := h.people.OwnerOf(keyID)
	return isOwned && owner.ID != access.ActorFrom(ctx).ID
}
