package api

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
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

func emptyCredentialList(writer http.ResponseWriter, _ *http.Request) {
	_, _ = io.WriteString(writer, `{"files":[]}`)
}

func insertUsage(t *testing.T, h *Handler, model string, n int, ageMS int64) {
	t.Helper()
	for index := range n {
		if _, err := h.repo.SQL().Exec(`
			INSERT INTO usage_events (instance_id, event_key, api_group_key, provider, model, auth_index,
				timestamp_ms, latency_ms, cost_nanos, pricing_status, created_at_ms)
			VALUES ('default', ?, 'group', 'claude', ?, 'a1', ?, 1500, 2500000000, 'priced', 0)`,
			fmt.Sprintf("%s-%d-%d", model, ageMS, index), model, time.Now().UnixMilli()-ageMS); err != nil {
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
	h := newMetricsTestHandler(t, emptyCredentialList)
	const day = int64(86_400_000)
	insertUsage(t, h, "opus", 5, 1000)
	insertUsage(t, h, "opus", 5, 10*day)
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

func TestMetricsFailWhenUsageCannotBeRead(t *testing.T) {
	h := newMetricsTestHandler(t, emptyCredentialList)
	_ = h.repo.ReadSQL().Close()
	if code, _ := scrapeMetrics(h.MetricsHandler()); code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", code)
	}
}

type metricsTestPipeline struct {
	usagePipeline
	status ingest.PipelineStatus
}

func (p metricsTestPipeline) Status(context.Context) (ingest.PipelineStatus, error) {
	return p.status, nil
}

func TestMetricsCollectorHealth(t *testing.T) {
	h := newMetricsTestHandler(t, emptyCredentialList)
	body := assertScrape(t, h, `omcpa_build_info{version="test"} 1`)
	for _, name := range []string{"omcpa_usage_collector_up", "omcpa_usage_last_capture_timestamp_seconds", "omcpa_usage_coverage_gaps_total"} {
		if strings.Contains(body, name) {
			t.Errorf("%s is exported although collection is off", name)
		}
	}
	captured := time.Unix(1_790_000_000, 0)
	h.SetUsagePipeline(metricsTestPipeline{status: ingest.PipelineStatus{
		Healthy: true, Collector: ingest.Status{CoverageGaps: 2, LastCaptureAt: &captured},
	}})
	assertScrape(t, h, "omcpa_usage_collector_up 1", "omcpa_usage_coverage_gaps_total 2",
		"omcpa_usage_last_capture_timestamp_seconds 1.79e+09")
}

// client_golang rejects a label that is not UTF-8, so one such name would fail every scrape.
func TestMetricsSurviveInvalidUTF8(t *testing.T) {
	h := newMetricsTestHandler(t, emptyCredentialList)
	insertUsage(t, h, "bad\xffname", 1, 1000)
	if body := assertScrape(t, h); !strings.Contains(body, "\nomcpa_usage_requests_total{") {
		t.Errorf("the usage is missing:\n%s", body)
	}
}

const (
	metricsTestLogin     = `{"auth_index":"a1","name":"person@example.com.json","email":"person@example.com","type":"claude","provider":"claude","disabled":false,"unavailable":false}`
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
	if err := h.repo.SaveQuotaRefreshAttempt(context.Background(), repository.QuotaRefreshAttemptRecord{
		AuthIndex: "a1", AttemptedAtMS: 1_790_000_000_000, Outcome: repository.QuotaRefreshAttemptFailed, Error: "person@example.com refused",
	}); err != nil {
		t.Fatal(err)
	}
	body := assertScrape(t, h, "omcpa_cpa_up 1",
		`omcpa_credential_info{auth_index="a1",name="",provider="claude"} 1`,
		`omcpa_credential_disabled{auth_index="a1",provider="claude"} 0`,
		`omcpa_credential_unavailable{auth_index="a1",provider="claude"} 0`,
		`omcpa_credential_quota_refresh_success{auth_index="a1",provider="claude"} 0`,
		`omcpa_credential_quota_used_ratio{auth_index="a1",provider="claude",window="five_hour"} 0.005`,
		`omcpa_credential_quota_reset_timestamp_seconds{auth_index="a1",provider="claude",window="five_hour"} 1.8e+09`,
		`omcpa_credential_quota_observed_timestamp_seconds{auth_index="a1",provider="claude",window="five_hour"} 1.79e+09`)
	if strings.Contains(body, "@") {
		t.Errorf("an email reached the metrics:\n%s", body)
	}
}

func TestMetricsNeverExposeAnEmail(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	stored, err := h.repo.SetCredentialDisplayName(context.Background(), "default", metricsTestLoginName, "Primary seat", 0)
	if err != nil {
		t.Fatal(err)
	}
	first := assertScrape(t, h, `omcpa_credential_info{auth_index="a1",name="Primary seat",provider="claude"} 1`)
	if _, err := h.repo.SetCredentialDisplayName(context.Background(), "default", metricsTestLoginName, "me@example.com", stored.Version); err != nil {
		t.Fatal(err)
	}
	second := assertScrape(t, h, `omcpa_credential_info{auth_index="a1",name="",provider="claude"} 1`)
	if strings.Contains(first+second, "example.com") {
		t.Errorf("an email reached the metrics:\n%s\n%s", first, second)
	}
}

func TestMetricsSkipDuplicateWindowIDs(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	saveMetricsSnapshot(t, h, "claude", `[{"id":"w","used_percent":1},{"id":"w","used_percent":2}]`)
	assertScrape(t, h, `omcpa_credential_quota_used_ratio{auth_index="a1",provider="claude",window="w"} 0.01`)
}

func TestMetricsSkipWindowIDsWithAnEmail(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	saveMetricsSnapshot(t, h, "claude", `[{"id":"ag_Gemini Models_week","used_percent":1},{"id":"pool me@example.com","used_percent":2}]`)
	body := assertScrape(t, h, `omcpa_credential_quota_used_ratio{auth_index="a1",provider="claude",window="ag_Gemini Models_week"} 0.01`)
	if strings.Contains(body, "@") {
		t.Errorf("an email reached the metrics:\n%s", body)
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
}

func TestMetricsIgnoreAnotherLoginsReading(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	saveMetricsSnapshot(t, h, "codex", `[{"id":"five_hour","used_percent":50}]`)
	assertNoSample(t, assertScrape(t, h, "omcpa_cpa_up 1"), "omcpa_credential_quota_")
}

func TestMetricsKeepUsageWhenCPAHangs(t *testing.T) {
	h := newMetricsTestHandler(t, func(_ http.ResponseWriter, request *http.Request) { <-request.Context().Done() })
	insertUsage(t, h, "opus", 1, 1000)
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

func TestMetricsWithoutAnInstance(t *testing.T) {
	h := newMetricsTestHandler(t, emptyCredentialList)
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
	insertUsage(t, h, "opus", 1, 1000)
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
	h := newMetricsTestHandler(t, emptyCredentialList)
	for _, provider := range []string{"https://one.example.com/v1?key=abc", "https://two.example.com/v1", "me@example.com", "you@example.com"} {
		insertUsage(t, h, provider, 1, 1000)
		if _, err := h.repo.SQL().Exec(`UPDATE usage_events SET provider = model, model = 'opus' WHERE model = ?`, provider); err != nil {
			t.Fatal(err)
		}
	}
	body := assertScrape(t, h)
	if strings.Contains(body, "example.com") {
		t.Errorf("a URL or email reached the metrics:\n%s", body)
	}
	if series := strings.Count(body, "\nomcpa_usage_requests_total{"); series != 4 {
		t.Errorf("%d request series, want one per provider:\n%s", series, body)
	}
}

func TestMetricsHideSensitiveNamesAndWindows(t *testing.T) {
	h := newMetricsTestHandler(t, credentialList(metricsTestLogin))
	saveMetricsSnapshot(t, h, "claude", `[{"id":"https://pool.example.com","used_percent":1},{"id":"sk-abcdefgh12345678","used_percent":2}]`)
	if _, err := h.repo.SetCredentialDisplayName(context.Background(), "default", metricsTestLoginName, "sk-abcdefgh12345678", 0); err != nil {
		t.Fatal(err)
	}
	body := assertScrape(t, h, `omcpa_credential_info{auth_index="a1",name="",provider="claude"} 1`)
	assertNoSample(t, body, "omcpa_credential_quota_used_ratio")
}
