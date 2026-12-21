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
	assertScrape(t, h, `omcpa_usage_requests_total{auth_index="a1",model="bad`+"\uFFFD"+`name",provider="claude"} 1`)
}
