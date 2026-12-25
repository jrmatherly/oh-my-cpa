package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil/promlint"

	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
	"github.com/oh-my-cpa/oh-my-cpa/internal/crypto"
	"github.com/oh-my-cpa/oh-my-cpa/internal/domain"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage/ingest"
)

// newMetricsTestHandler uses a database file, because an in-memory one has no separate
// read pool to close.
func newMetricsTestHandler(t *testing.T, cpa http.HandlerFunc) *Handler {
	t.Helper()
	cpaServer := newFakeCPA(cpa)
	t.Cleanup(cpaServer.Close)
	db, err := repository.Open(context.Background(), filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := repository.New(db)
	cipher, err := crypto.New("01234567890123456789012345678901")
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, nonce, err := cipher.Encrypt([]byte("management-secret-value"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := repo.UpsertInstance(context.Background(), domain.CPAInstance{
		ID: "default", Name: "Test CPA", BaseURL: cpaServer.URL,
		ManagementKeyCiphertext: ciphertext, ManagementKeyNonce: nonce,
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	return NewHandler(config.Config{Version: "test", RequestTimeout: 5 * time.Second}, repo, cipher, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
}

func insertUsage(t *testing.T, h *Handler, provider, model string, n int, ageMS int64) {
	t.Helper()
	for index := range n {
		if _, err := h.repo.SQL().Exec(`
			INSERT INTO usage_events (instance_id, event_key, api_group_key, provider, model, auth_index,
				timestamp_ms, latency_ms, cost_nanos, pricing_status, created_at_ms)
			VALUES ('default', ?, 'group', ?, ?, 'a1', ?, 1500, 2500000000, 'priced', 0)`,
			fmt.Sprintf("%s-%s-%d-%d", provider, model, ageMS, index), provider, model, time.Now().UnixMilli()-ageMS); err != nil {
			t.Fatal(err)
		}
	}
}

func scrapeMetrics(h http.Handler) (int, string) {
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return recorder.Code, recorder.Body.String()
}

func assertScrape(t *testing.T, h *Handler, lines ...string) string {
	t.Helper()
	code, body := scrapeMetrics(h.MetricsHandler())
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200:\n%s", code, body)
	}
	got := strings.Split(body, "\n")
	for _, line := range lines {
		if !slices.Contains(got, line) {
			t.Errorf("missing %s in:\n%s", line, body)
		}
	}
	return body
}

func TestMetricsUsageSurvivesFoldAndRetention(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList())
	const day = int64(86_400_000)
	insertUsage(t, h, "claude", "opus", 5, 1000)
	insertUsage(t, h, "claude", "opus", 5, 10*day)
	const requests = `omcpa_usage_requests_total{auth_index="a1",model="opus",provider="claude"} 10`
	assertScrape(t, h, requests,
		`omcpa_usage_cost_usd_total{auth_index="a1",model="opus",provider="claude"} 25`,
		`omcpa_usage_request_duration_seconds_sum{auth_index="a1",model="opus",provider="claude"} 15`,
		`omcpa_usage_request_duration_seconds_count{auth_index="a1",model="opus",provider="claude"} 10`)

	ctx := context.Background()
	if _, err := h.repo.AggregateUsageFacts(ctx, 1000); err != nil {
		t.Fatal(err)
	}
	assertScrape(t, h, requests)
	cutoffs := map[string]int64{repository.LifecycleUsageDetail: time.Now().UnixMilli() - 5*day}
	// The first pass publishes the horizon; the second deletes.
	for range 2 {
		if _, err := h.repo.RunLifecycle(ctx, cutoffs, 100); err != nil {
			t.Fatal(err)
		}
	}
	var left int
	if err := h.repo.SQL().QueryRow(`SELECT COUNT(*) FROM usage_events`).Scan(&left); err != nil || left != 5 {
		t.Fatalf("retention left %d records: %v", left, err)
	}
	assertScrape(t, h, requests)
}

func TestMetricsUsageValues(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList())
	if _, err := h.repo.SQL().Exec(`
		INSERT INTO usage_events (instance_id, event_key, api_group_key, provider, model, auth_index, timestamp_ms, created_at_ms,
			input_tokens, output_tokens, cache_read_tokens, latency_ms, ttft_ms, failed, cost_nanos, pricing_status)
		VALUES ('default', 'e1', 'g', 'claude', 'opus', 'a1', 1, 0, 100, 20, 7, 1500, 400, 0, 2500000000, 'priced'),
			('default', 'e2', 'g', 'claude', 'opus', 'a1', 1, 0, 100, 20, 7, 1500, NULL, 0, 2500000000, 'priced'),
			('default', 'e3', 'g', 'claude', 'opus', 'a1', 1, 0, 100, 20, 7, 1500, NULL, 1, NULL, 'unpriced')`); err != nil {
		t.Fatal(err)
	}
	const labels = `{auth_index="a1",model="opus",provider="claude"}`
	assertScrape(t, h, "omcpa_usage_requests_total"+labels+" 3",
		"omcpa_usage_failures_total"+labels+" 1",
		"omcpa_usage_priced_requests_total"+labels+" 2",
		"omcpa_usage_cost_usd_total"+labels+" 5",
		"omcpa_usage_cache_read_tokens_total"+labels+" 21",
		`omcpa_usage_tokens_total{auth_index="a1",model="opus",provider="claude",type="prompt"} 321`,
		`omcpa_usage_tokens_total{auth_index="a1",model="opus",provider="claude",type="completion"} 60`,
		"omcpa_usage_time_to_first_token_seconds_sum"+labels+" 0.4",
		"omcpa_usage_time_to_first_token_seconds_count"+labels+" 1")
}

func TestMetricsFailWhenUsageCannotBeRead(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList())
	_ = h.repo.ReadSQL().Close()
	code, body := scrapeMetrics(h.MetricsHandler())
	if code != http.StatusInternalServerError || !strings.Contains(body, "usage could not be read") || strings.Contains(body, "sql:") {
		t.Fatalf("want a 500 that hides the database error, got %d: %s", code, body)
	}
}

// metricsTestPipeline leaves every other method nil: Status counts whole tables on the write
// connection, so a scrape that called it would panic here.
type metricsTestPipeline struct {
	usagePipeline
	status    ingest.Status
	decoder   ingest.ProcessorStatus
	isHealthy bool
}

func (p metricsTestPipeline) CollectorStatus() (ingest.Status, bool) { return p.status, p.isHealthy }
func (p metricsTestPipeline) DecoderStatus() ingest.ProcessorStatus  { return p.decoder }

func TestMetricsCollectorHealth(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList())
	body := assertScrape(t, h, `omcpa_build_info{version="test"} 1`)
	for _, name := range []string{"omcpa_usage_collector_up", "omcpa_usage_last_capture_timestamp_seconds", "omcpa_usage_coverage_gaps_total", "omcpa_usage_undecodable_records_total"} {
		if strings.Contains(body, name) {
			t.Errorf("%s is exported although collection is off", name)
		}
	}
	captured := time.Unix(1_790_000_000, 0)
	h.SetUsagePipeline(metricsTestPipeline{isHealthy: true, status: ingest.Status{CoverageGaps: 2, LastCaptureAt: &captured}, decoder: ingest.ProcessorStatus{Discarded: 3}})
	assertScrape(t, h, "omcpa_usage_collector_up 1", "omcpa_usage_coverage_gaps_total 2",
		"omcpa_usage_undecodable_records_total 3",
		"omcpa_usage_last_capture_timestamp_seconds 1.79e+09")
	h.SetUsagePipeline(metricsTestPipeline{})
	assertNoSample(t, assertScrape(t, h, "omcpa_usage_collector_up 0", "omcpa_cpa_up 1"), "omcpa_usage_oldest_pending_")
	for _, second := range []int64{1_780_000_000, 1_790_000_000} {
		appendPendingUsage(t, h, time.Unix(second, 0))
	}
	assertScrape(t, h, "omcpa_usage_oldest_pending_timestamp_seconds 1.78e+09")
	if err := h.repo.MarkUsageInboxProcessed(context.Background(), 1, "done"); err != nil {
		t.Fatal(err)
	}
	assertScrape(t, h, "omcpa_usage_oldest_pending_timestamp_seconds 1.79e+09")
}

func appendPendingUsage(t *testing.T, h *Handler, capturedAt time.Time) {
	t.Helper()
	if _, err := h.repo.AppendUsageInbox(context.Background(), "default", "subscribe", []string{"{}"}, capturedAt); err != nil {
		t.Fatal(err)
	}
}

const (
	metricsTestLogin     = `{"auth_index":"a1","name":"person@example.com.json","email":"person@example.com","type":"claude","provider":"claude","disabled":false,"unavailable":true}`
	metricsTestLoginName = "person@example.com.json"
)

func credentialList(files ...string) http.HandlerFunc {
	return func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, `{"files":[`+strings.Join(files, ",")+`]}`)
	}
}

func saveMetricsSnapshot(t *testing.T, h *Handler, provider, windows string) {
	t.Helper()
	if err := h.repo.SaveQuotaSnapshot(context.Background(), repository.QuotaSnapshotRecord{
		AuthIndex: "a1", Provider: provider, Status: "healthy", WindowsJSON: windows,
		ObservedAtMS: 1_790_000_000_000, CreatedAtMS: 1_790_000_000_000,
	}); err != nil {
		t.Fatal(err)
	}
}

func saveMetricsAttempt(t *testing.T, h *Handler, outcome string, attemptedAtMS int64) {
	t.Helper()
	if err := h.repo.SaveQuotaRefreshAttempt(context.Background(), repository.QuotaRefreshAttemptRecord{
		AuthIndex: "a1", AttemptedAtMS: attemptedAtMS, Outcome: outcome, Error: "person@example.com refused",
	}); err != nil {
		t.Fatal(err)
	}
}

func assertNoSample(t *testing.T, body, prefix string) {
	t.Helper()
	for line := range strings.Lines(body) {
		if strings.HasPrefix(line, prefix) {
			t.Errorf("unexpected sample %s", line)
		}
	}
}

func TestMetricsQuota(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	saveMetricsSnapshot(t, h, "claude", `[{"id":"five_hour","used_percent":0.5,"reset_at_ms":1800000000000}]`)
	saveMetricsAttempt(t, h, repository.QuotaRefreshAttemptFailed, 1_790_000_000_000)
	body := assertScrape(t, h, "omcpa_cpa_up 1",
		`omcpa_credential_info{auth_index="a1",name="",provider="claude"} 1`,
		`omcpa_credential_disabled{auth_index="a1",provider="claude"} 0`,
		`omcpa_credential_unavailable{auth_index="a1",provider="claude"} 1`,
		`omcpa_credential_quota_refresh_success{auth_index="a1",provider="claude"} 0`,
		`omcpa_credential_quota_used_ratio{auth_index="a1",provider="claude",window="five_hour"} 0.005`,
		`omcpa_credential_quota_reset_timestamp_seconds{auth_index="a1",provider="claude",window="five_hour"} 1.8e+09`,
		`omcpa_credential_quota_observed_timestamp_seconds{auth_index="a1",provider="claude",window="five_hour"} 1.79e+09`)
	if strings.Contains(body, "@") {
		t.Errorf("an email reached the metrics:\n%s", body)
	}
}

func TestMetricsQuotaRefreshRecoversWithALaterReading(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	const refresh = `omcpa_credential_quota_refresh_success{auth_index="a1",provider="claude"} `
	saveMetricsAttempt(t, h, repository.QuotaRefreshAttemptFailed, 1_789_999_999_999)
	assertScrape(t, h, refresh+"0")
	// A reading left by another login that held this ID says nothing about this one.
	saveMetricsSnapshot(t, h, "codex", `[]`)
	assertScrape(t, h, refresh+"0")
	saveMetricsSnapshot(t, h, "claude", `[]`)
	assertScrape(t, h, refresh+"1")
	saveMetricsAttempt(t, h, repository.QuotaRefreshAttemptFailed, 1_790_000_000_001)
	assertScrape(t, h, refresh+"0")
	// With the readings unreadable, a recovered login cannot be told from a failed one.
	if _, err := h.repo.SQL().Exec(`DROP TABLE quota_snapshots`); err != nil {
		t.Fatal(err)
	}
	assertNoSample(t, assertScrape(t, h, "omcpa_cpa_up 1"), refresh)
}

func TestMetricsLoginStateAndWindowReadingTime(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(strings.NewReplacer(`"disabled":false`, `"disabled":true`, `"unavailable":true`, `"unavailable":false`).Replace(metricsTestLogin)))
	saveMetricsSnapshot(t, h, "claude", `[{"id":"five_hour","used_percent":10,"observed_at_ms":1780000000000}]`)
	body := assertScrape(t, h, `omcpa_credential_disabled{auth_index="a1",provider="claude"} 1`,
		`omcpa_credential_unavailable{auth_index="a1",provider="claude"} 0`,
		`omcpa_credential_quota_observed_timestamp_seconds{auth_index="a1",provider="claude",window="five_hour"} 1.78e+09`)
	assertNoSample(t, body, "omcpa_credential_quota_reset_")
}

func TestMetricsExportOnlyPlainDisplayNames(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	var version int64
	for name, want := range map[string]string{"Primary seat": "Primary seat", "me@example.com": "", "https://example.com": "", "sk-abcdefgh12345678": ""} {
		stored, err := h.repo.SetCredentialDisplayName(context.Background(), "default", metricsTestLoginName, name, version)
		if err != nil {
			t.Fatal(err)
		}
		version = stored.Version
		assertScrape(t, h, fmt.Sprintf(`omcpa_credential_info{auth_index="a1",name=%q,provider="claude"} 1`, want))
	}
}

func TestMetricsExportOnlyPlainUniqueWindowIDs(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	saveMetricsSnapshot(t, h, "claude", `[{"id":"ag_Gemini Models_week","used_percent":1},{"id":"ag_Gemini Models_week","used_percent":2},
		{"id":"pool me@example.com","used_percent":3},{"id":"https://pool.example.com","used_percent":4},{"id":"sk-abcdefgh12345678","used_percent":5}]`)
	body := assertScrape(t, h, `omcpa_credential_quota_used_ratio{auth_index="a1",provider="claude",window="ag_Gemini Models_week"} 0.01`)
	if series := strings.Count(body, "\nomcpa_credential_quota_used_ratio{"); series != 1 {
		t.Errorf("%d windows exported, want 1:\n%s", series, body)
	}
}

func TestMetricsSkipAmbiguousLogins(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin, strings.Replace(metricsTestLogin, "person@example.com.json", "other.json", 1)))
	assertNoSample(t, assertScrape(t, h, "omcpa_cpa_up 1"), "omcpa_credential_")
}

func TestMetricsOmitUnreadQuota(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	body := assertScrape(t, h, `omcpa_credential_info{auth_index="a1",name="",provider="claude"} 1`)
	assertNoSample(t, body, "omcpa_credential_quota_")
	saveMetricsSnapshot(t, h, "claude", `[{"id":"five_hour","reset_at_ms":1800000000000}]`)
	assertNoSample(t, assertScrape(t, h), "omcpa_credential_quota_")
}

func TestMetricsIgnoreAnotherLoginsReading(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	saveMetricsSnapshot(t, h, "codex", `[{"id":"five_hour","used_percent":50}]`)
	assertNoSample(t, assertScrape(t, h, "omcpa_cpa_up 1"), "omcpa_credential_quota_")
}

func TestMetricsKeepUsageWhenCPAHangs(t *testing.T) {
	h := newMetricsTestHandler(t, func(_ http.ResponseWriter, request *http.Request) { <-request.Context().Done() })
	insertUsage(t, h, "claude", "opus", 1, 1000)
	started := time.Now()
	code, body := scrapeMetrics(metricsCollector{h: h, cpaTimeout: 50 * time.Millisecond}.handler())
	if code != http.StatusOK || time.Since(started) > 2*time.Second {
		t.Fatalf("status %d after %s", code, time.Since(started))
	}
	for _, line := range []string{"omcpa_cpa_up 0\n", `omcpa_usage_requests_total{auth_index="a1",model="opus",provider="claude"} 1`} {
		if !strings.Contains(body, line) {
			t.Errorf("missing %s in:\n%s", line, body)
		}
	}
	assertNoSample(t, body, "omcpa_credential_")
}

// Fact folds and retention can hold the single write connection for seconds.
func TestMetricsDoNotWaitForAWriter(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	saveMetricsAttempt(t, h, repository.QuotaRefreshAttemptSucceeded, 1_790_000_000_000)
	h.SetUsagePipeline(metricsTestPipeline{})
	appendPendingUsage(t, h, time.Unix(1_790_000_000, 0))
	tx, err := h.repo.SQL().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE quota_refresh_attempts SET error = 'open'`); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	assertScrape(t, h, "omcpa_cpa_up 1", "omcpa_usage_oldest_pending_timestamp_seconds 1.79e+09",
		`omcpa_credential_info{auth_index="a1",name="",provider="claude"} 1`,
		`omcpa_credential_quota_refresh_success{auth_index="a1",provider="claude"} 1`)
	if waited := time.Since(started); waited > 2*time.Second {
		t.Errorf("the scrape waited %s for a writer", waited)
	}
}

func TestMetricsHideAPanic(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList())
	var logs bytes.Buffer
	h.logger = slog.New(slog.NewTextHandler(&logs, nil))
	h.SetUsagePipeline(struct{ usagePipeline }{})
	code, body := scrapeMetrics(h.MetricsHandler())
	if code != http.StatusInternalServerError || strings.Contains(body, "goroutine") {
		t.Errorf("want a 500 without a stack trace, got %d: %s", code, body)
	}
	if !strings.Contains(logs.String(), "metrics scrape panicked") {
		t.Errorf("the panic was not logged: %s", logs.String())
	}
}

func TestMetricsDoNotResendARejectedKey(t *testing.T) {
	var rejected atomic.Int32
	h := newMetricsTestHandler(t, func(writer http.ResponseWriter, _ *http.Request) {
		rejected.Add(1)
		http.Error(writer, `{"error":"invalid management key"}`, http.StatusUnauthorized)
	})
	router := h.Router()
	for range 3 {
		assertScrape(t, h, "omcpa_cpa_up 0")
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/healthz", nil))
	}
	if got := rejected.Load(); got != 1 {
		t.Errorf("CPA rejected the key %d times, want 1", got)
	}
}

func TestMetricsWithoutAnInstance(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList())
	if _, err := h.repo.SQL().Exec(`DELETE FROM cpa_instances`); err != nil {
		t.Fatal(err)
	}
	assertScrape(t, h, `omcpa_build_info{version="test"} 1`, "omcpa_cpa_up 0")
}

func TestMetricsDoNotWrite(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	saveMetricsSnapshot(t, h, "claude", `[{"id":"five_hour","used_percent":10}]`)
	if _, err := h.repo.SQL().Exec(`INSERT INTO error_events (instance_id, event_key, auth_index, timestamp_ms, created_at_ms) VALUES ('default', 'e1', 'a1', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	changes := func() (count int64) {
		if err := h.repo.SQL().QueryRow(`SELECT total_changes()`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	before := changes()
	assertScrape(t, h, "omcpa_cpa_up 1")
	if after := changes(); after != before {
		t.Fatalf("a scrape changed %d rows", after-before)
	}
}

func TestMetricsPassPrometheusLint(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	insertUsage(t, h, "claude", "opus", 1, 1000)
	saveMetricsSnapshot(t, h, "claude", `[{"id":"five_hour","used_percent":10,"reset_at_ms":1800000000000}]`)
	if _, err := h.repo.SetCredentialDisplayName(context.Background(), "default", metricsTestLoginName, "Primary seat", 0); err != nil {
		t.Fatal(err)
	}
	problems, err := promlint.New(strings.NewReader(assertScrape(t, h))).Lint()
	if err != nil || len(problems) != 0 {
		t.Fatalf("lint: %v %v", problems, err)
	}
}

func TestMetricsHideSensitiveUsageLabels(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList())
	// client_golang rejects a label that is not UTF-8, so the last one would fail every scrape.
	providers := []string{"https://one.example.com/v1?key=abc", "https://two.example.com/v1", "me@example.com", "you@example.com", "bad\xffname"}
	for _, provider := range providers {
		insertUsage(t, h, provider, provider, 1, 1000)
	}
	body := assertScrape(t, h)
	if strings.Contains(body, "example.com") {
		t.Errorf("a URL or email reached the metrics:\n%s", body)
	}
	if series := strings.Count(body, "\nomcpa_usage_requests_total{"); series != len(providers) {
		t.Errorf("%d request series, want one per provider:\n%s", series, body)
	}
}
