package operations

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/capability"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

type UsageInput struct {
	FromMS       int64    `json:"from_ms,omitempty" jsonschema:"Inclusive epoch milliseconds; defaults to 24 hours before to_ms"`
	ToMS         int64    `json:"to_ms,omitempty" jsonschema:"Exclusive epoch milliseconds; defaults to current time"`
	Providers    []string `json:"providers,omitempty" jsonschema:"Exact provider keys"`
	Models       []string `json:"models,omitempty" jsonschema:"Exact model names; for a pattern use regex"`
	CallPoints   []string `json:"call_points,omitempty"`
	ClientKeys   []string `json:"client_keys,omitempty"`
	Credentials  []string `json:"credentials,omitempty"`
	ClientAgents []string `json:"client_agents,omitempty"`
	Status       string   `json:"status,omitempty" jsonschema:"success or failed; omit for both"`
	Search       string   `json:"search,omitempty" jsonschema:"Literal substring of request id, provider, model, endpoint or user agent"`
	RegexField   string   `json:"regex_field,omitempty" jsonschema:"model, model_alias, response_model, provider, endpoint, ua or request_id"`
	Regex        string   `json:"regex,omitempty" jsonschema:"RE2 pattern matched against regex_field, e.g. ^claude-.*-(opus|sonnet)"`
	MinLatency   int64    `json:"min_latency_ms,omitempty" jsonschema:"Slow requests only"`
	Limit        int      `json:"limit,omitempty"`
	Cursor       string   `json:"cursor,omitempty"`
}

func (input UsageInput) filter(ctx context.Context) (repository.UsageEventFilter, error) {
	if input.ToMS == 0 {
		input.ToMS = capability.AnchorMS(ctx)
	}
	if input.FromMS == 0 {
		input.FromMS = input.ToMS - int64(24*time.Hour/time.Millisecond)
	}
	if input.FromMS < 1 || input.ToMS <= input.FromMS || input.ToMS-input.FromMS > int64(365*24*time.Hour/time.Millisecond) || input.ToMS > time.Now().Add(time.Minute).UnixMilli() {
		return repository.UsageEventFilter{}, errors.New("invalid_window")
	}
	if input.Status != "" && input.Status != "success" && input.Status != "failed" {
		return repository.UsageEventFilter{}, errors.New("invalid_parameters")
	}
	// A pattern the repository would refuse is refused here by name, so the model
	// reads why its call failed instead of a generic storage error.
	if err := repository.ValidateUsageRegex(input.RegexField, input.Regex); err != nil {
		return repository.UsageEventFilter{}, errors.New("invalid_regex: " + strings.TrimPrefix(err.Error(), repository.ErrUsageFilterInvalid.Error()+": "))
	}
	if input.MinLatency < 0 || len(input.Search) > 256 {
		return repository.UsageEventFilter{}, errors.New("invalid_parameters")
	}
	for _, values := range [][]string{input.Providers, input.Models, input.CallPoints, input.ClientKeys, input.Credentials, input.ClientAgents} {
		if len(values) > 20 {
			return repository.UsageEventFilter{}, errors.New("invalid_parameters")
		}
	}
	limit := input.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	filter := repository.UsageEventFilter{InstanceID: "default", FromMS: input.FromMS, ToMS: input.ToMS - 1, Providers: input.Providers, Models: input.Models, ModelAliases: input.CallPoints, APIGroupKeys: input.ClientKeys, AuthIndexes: input.Credentials, ClientAgents: input.ClientAgents, Result: input.Status, Cursor: input.Cursor, Limit: limit}
	filter.Search, filter.RegexField, filter.RegexPattern = input.Search, input.RegexField, input.Regex
	if input.MinLatency > 0 {
		filter.MinLatencyMS = &input.MinLatency
	}
	return filter, nil
}

type RequestItem struct {
	AccountingStatus string                 `json:"accounting_status"`
	Accounting       *usage.TokenAccounting `json:"token_accounting,omitempty"`
	InputTokens      int64                  `json:"input_tokens"`
	OutputTokens     int64                  `json:"output_tokens"`
	ReasoningTokens  int64                  `json:"reasoning_tokens"`
	ID               int64                  `json:"id"`
	TimestampMS      int64                  `json:"timestamp_ms"`
	Provider         string                 `json:"provider"`
	Model            string                 `json:"model"`
	CallPoint        string                 `json:"call_point"`
	IsFailed         bool                   `json:"is_failed"`
	Tokens           int64                  `json:"tokens"`
	LatencyMS        int64                  `json:"latency_ms"`
	TTFTMS           *int64                 `json:"ttft_ms,omitempty"`
	CostUSD          *float64               `json:"cost_usd,omitempty"`
	// RequestID is CPA's id for the request, which is what an operator searches by.
	RequestID string `json:"request_id,omitempty"`
	// ServedModel is set only when the upstream served a different model than was requested.
	ServedModel string `json:"served_model,omitempty"`
	// UserAgent is the client product label, already redacted and shortened at ingestion.
	UserAgent string `json:"user_agent,omitempty"`
	// ReasoningEffort is the effort the upstream request ran at, as CPA recorded it after its
	// payload rules; AuthType names how the credential signs in (oauth, apikey), never the
	// credential. Fork addition: the console's request view already shows both.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	AuthType        string `json:"auth_type,omitempty"`
}

func ProjectRequest(row repository.UsageEventRow) RequestItem {
	return projectRequest(row)
}

func projectRequest(row repository.UsageEventRow) RequestItem {
	callPoint := row.Model
	if row.ModelAlias != nil && *row.ModelAlias != "" {
		callPoint = *row.ModelAlias
	}
	status := "legacy"
	if row.Accounting != nil {
		status = row.Accounting.Status
	}
	item := RequestItem{
		AccountingStatus: status, Accounting: row.Accounting,
		InputTokens: row.Tokens.InputTokens, OutputTokens: row.Tokens.OutputTokens, ReasoningTokens: row.Tokens.ReasoningTokens,
		ID: row.ID, TimestampMS: row.TimestampMS, Provider: safeLabel(row.Provider), Model: safeLabel(row.Model),
		CallPoint: safeLabel(callPoint), IsFailed: row.Failed, Tokens: row.Tokens.TotalTokens,
		LatencyMS: row.LatencyMS, TTFTMS: row.TTFTMS, CostUSD: row.CostUSD, RequestID: safeLabel(row.RequestID),
	}
	if row.ModelSubstituted {
		item.ServedModel = safeLabel(row.ResponseModel)
	}
	if row.UserAgent != nil {
		item.UserAgent = safeLabel(*row.UserAgent)
	}
	item.ReasoningEffort, item.AuthType = safeLabel(row.ReasoningEffort), safeLabel(row.AuthType)
	return item
}

// Full upstream evidence is detail-only; request pages remain bounded summaries.
type RequestDetail struct {
	RequestItem
	StructuredUsage   *usage.StructuredUsageDetails `json:"structured_usage,omitempty"`
	FailStatusCode    int                           `json:"fail_status_code,omitempty"`
	FailCode          usage.FailureCode             `json:"fail_code,omitempty"`
	UpstreamEndpoint  string                        `json:"upstream_endpoint,omitempty"`
	UpstreamOrigin    string                        `json:"upstream_origin,omitempty"`
	UpstreamTransport usage.UpstreamTransport       `json:"upstream_transport,omitempty"`
}

type RequestPage struct {
	Items      []RequestItem `json:"items"`
	NextCursor string        `json:"next_cursor,omitempty"`
	HasMore    bool          `json:"has_more"`
}
