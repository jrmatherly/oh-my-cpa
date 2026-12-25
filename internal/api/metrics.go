package api

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/oh-my-cpa/oh-my-cpa/internal/cpa/management"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
)

const (
	// metricsScrapeTimeout stays under Prometheus's default 10-second scrape timeout. A
	// collector gets no request context, so nothing else would stop a slow read.
	metricsScrapeTimeout = 8 * time.Second
	metricsCPATimeout    = 5 * time.Second
)

var (
	metricUsageLabels      = []string{"model", "provider", "auth_index"}
	metricCredentialLabels = []string{"auth_index", "provider"}
	metricWindowLabels     = []string{"auth_index", "provider", "window"}

	metricBuildInfo = prometheus.NewDesc("omcpa_build_info", "Running Oh My CPA version.", []string{"version"}, nil)
	metricCPAUp     = prometheus.NewDesc("omcpa_cpa_up", "Whether the login list could be read from CPA.", nil, nil)

	metricRequests    = prometheus.NewDesc("omcpa_usage_requests_total", "Requests recorded.", metricUsageLabels, nil)
	metricFailures    = prometheus.NewDesc("omcpa_usage_failures_total", "Recorded requests that failed.", metricUsageLabels, nil)
	metricTokens      = prometheus.NewDesc("omcpa_usage_tokens_total", "Tokens used, by type: prompt (cache reads included) or completion.", append(metricUsageLabels[:3:3], "type"), nil)
	metricCacheTokens = prometheus.NewDesc("omcpa_usage_cache_read_tokens_total", "Prompt tokens read from cache, a subset of the prompt tokens.", metricUsageLabels, nil)
	metricCost        = prometheus.NewDesc("omcpa_usage_cost_usd_total", "Cost of the priced requests in US dollars. Pricing older requests raises it at once.", metricUsageLabels, nil)
	metricPriced      = prometheus.NewDesc("omcpa_usage_priced_requests_total", "Requests that had a price. The cost leaves out the others.", metricUsageLabels, nil)
	metricDuration    = prometheus.NewDesc("omcpa_usage_request_duration_seconds", "Request duration.", metricUsageLabels, nil)
	metricTTFT        = prometheus.NewDesc("omcpa_usage_time_to_first_token_seconds", "Time to first token, for the requests that reported it.", metricUsageLabels, nil)

	metricCollectorUp   = prometheus.NewDesc("omcpa_usage_collector_up", "Whether usage collection from CPA is running and its latest attempt succeeded.", nil, nil)
	metricLastCapture   = prometheus.NewDesc("omcpa_usage_last_capture_timestamp_seconds", "When usage was last captured from CPA.", nil, nil)
	metricCoverageGaps  = prometheus.NewDesc("omcpa_usage_coverage_gaps_total", "Times since startup that usage taken from CPA could not be stored. CPA outages are not counted.", nil, nil)
	metricUndecodable   = prometheus.NewDesc("omcpa_usage_undecodable_records_total", "Usage records since startup that were stored but could not be decoded, so the usage totals leave them out.", nil, nil)
	metricOldestPending = prometheus.NewDesc("omcpa_usage_oldest_pending_timestamp_seconds", "When the oldest usage record still waiting to be decoded was captured. Missing when none waits.", nil, nil)

	metricCredentialInfo = prometheus.NewDesc("omcpa_credential_info", "A login CPA holds, with the display name set in the console. The name is blank when none is set or it holds an at sign, a URL or a recognized key format.", []string{"auth_index", "provider", "name"}, nil)
	metricDisabled       = prometheus.NewDesc("omcpa_credential_disabled", "Whether the login is disabled.", metricCredentialLabels, nil)
	metricUnavailable    = prometheus.NewDesc("omcpa_credential_unavailable", "Whether CPA reports the login unavailable.", metricCredentialLabels, nil)
	metricRefreshSuccess = prometheus.NewDesc("omcpa_credential_quota_refresh_success", "Whether the console's latest quota refresh of the login succeeded, or a later reading has replaced a failed one.", metricCredentialLabels, nil)
	metricQuotaUsed      = prometheus.NewDesc("omcpa_credential_quota_used_ratio", "Share of the quota window used at the last reading, where 1 is all of it.", metricWindowLabels, nil)
	metricQuotaReset     = prometheus.NewDesc("omcpa_credential_quota_reset_timestamp_seconds", "When the quota window resets.", metricWindowLabels, nil)
	metricQuotaObserved  = prometheus.NewDesc("omcpa_credential_quota_observed_timestamp_seconds", "When the quota window was last read.", metricWindowLabels, nil)
)

// MetricsHandler serves Prometheus metrics without authentication, so it must never be
// mounted on the console's router.
func (h *Handler) MetricsHandler() http.Handler {
	return metricsCollector{h: h, cpaTimeout: metricsCPATimeout}.handler()
}

// metricsCollector reads every value at scrape time. It writes nothing and never asks a
// provider for quota.
type metricsCollector struct {
	h          *Handler
	cpaTimeout time.Duration
}

func (c metricsCollector) handler() http.Handler {
	registry := prometheus.NewRegistry()
	registry.MustRegister(c)
	return promhttp.HandlerFor(registry, promhttp.HandlerOpts{})
}

// Describe sends nothing, which registers the collector as unchecked: the metrics exist only
// once a scrape has read them.
func (c metricsCollector) Describe(chan<- *prometheus.Desc) {}

func (c metricsCollector) Collect(ch chan<- prometheus.Metric) {
	// The registry would put a panic's text and stack in the response, and log nothing.
	defer func() {
		if recovered := recover(); recovered != nil {
			c.h.logger.Error("metrics scrape panicked", "panic", recovered, "stack", string(debug.Stack()))
			ch <- prometheus.NewInvalidMetric(metricRequests, errors.New("metrics could not be collected"))
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), metricsScrapeTimeout)
	defer cancel()
	sendGauge(ch, metricBuildInfo, 1, c.h.cfg.Version)
	if !c.collectUsage(ctx, ch) {
		return
	}
	c.collectPipeline(ctx, ch)
	c.collectCredentials(ctx, ch)
}

// collectUsage reports false when usage could not be read, which fails the whole scrape: a
// scrape without its counters must not look healthy.
func (c metricsCollector) collectUsage(ctx context.Context, ch chan<- prometheus.Metric) bool {
	dimensions := []repository.UsageDimension{repository.UsageDimensionModel, repository.UsageDimensionProvider, repository.UsageDimensionCredential}
	facts, err := c.h.repo.QueryUsageFacts(ctx, repository.UsageFactQuery{
		InstanceID: defaultInstanceID(),
		ToMS:       c.h.now().UnixMilli(),
		Dimensions: dimensions,
	})
	if err != nil {
		c.h.logger.Warn("metrics scrape could not read usage", "error", err)
		// The response body carries this text, so it never holds the database error.
		ch <- prometheus.NewInvalidMetric(metricRequests, errors.New("usage could not be read"))
		return false
	}
	for _, row := range facts.Rows {
		for index, dimension := range dimensions {
			row.Keys[index] = c.safeID(dimension, row.Keys[index])
		}
		sendCounter(ch, metricRequests, float64(row.Requests), row.Keys...)
		sendCounter(ch, metricFailures, float64(row.Failures), row.Keys...)
		sendCounter(ch, metricTokens, float64(row.Accounting.PromptTokens), append(row.Keys[:3:3], "prompt")...)
		sendCounter(ch, metricTokens, float64(row.Accounting.CompletionTokens), append(row.Keys[:3:3], "completion")...)
		sendCounter(ch, metricCacheTokens, float64(row.Accounting.EffectiveCacheReadTokens), row.Keys...)
		sendCounter(ch, metricCost, float64(row.CostNanos)/1e9, row.Keys...)
		sendCounter(ch, metricPriced, float64(row.PricedRequests), row.Keys...)
		sendSummary(ch, metricDuration, row.Requests, row.LatencySumMS, row.Keys...)
		sendSummary(ch, metricTTFT, row.TTFTCount, row.TTFTSumMS, row.Keys...)
	}
	return true
}

// safeID replaces a value holding a URL, email or key with the hashed ID Trends uses. The
// hash differs per value, so two hidden values never become one series. Text that is not
// UTF-8, which would fail the scrape, is hashed too.
func (c metricsCollector) safeID(dimension repository.UsageDimension, value string) string {
	id, _ := c.h.trendsGroupIdentity(dimension, value)
	return id
}

// isPlainText reports whether free text is safe to export: no URL, key or "@".
func (c metricsCollector) isPlainText(value string) bool {
	return !strings.Contains(value, "@") && c.safeID(repository.UsageDimensionCredential, value) == value
}

func (c metricsCollector) collectPipeline(ctx context.Context, ch chan<- prometheus.Metric) {
	if c.h.usage == nil {
		return
	}
	status, isHealthy := c.h.usage.CollectorStatus()
	sendGauge(ch, metricCollectorUp, metricBool(isHealthy))
	sendCounter(ch, metricCoverageGaps, float64(status.CoverageGaps))
	sendCounter(ch, metricUndecodable, float64(c.h.usage.DecoderStatus().Discarded))
	if captured := status.LastCaptureAt; captured != nil {
		sendGauge(ch, metricLastCapture, float64(captured.UnixMilli())/1000)
	}
	oldestPendingMS, err := c.h.repo.OldestPendingUsageInboxMS(ctx)
	if err != nil {
		c.h.logger.Warn("metrics scrape could not read pending usage", "error", err)
	} else if oldestPendingMS != nil {
		sendGauge(ch, metricOldestPending, float64(*oldestPendingMS)/1000)
	}
}

// collectCredentials exports what is stored about the logins CPA lists now. An unreachable
// CPA is not logged: omcpa_cpa_up reports it, and a line per scrape would bury the log.
func (c metricsCollector) collectCredentials(ctx context.Context, ch chan<- prometheus.Metric) {
	files, err := c.listCredentials(ctx)
	sendGauge(ch, metricCPAUp, metricBool(err == nil))
	if err != nil {
		return
	}
	// Two logins sharing an ID cannot be told apart in the stored readings, so neither is
	// exported.
	byIndex, claims := indexAuthFilesByAuthIndex(files)
	maps.DeleteFunc(byIndex, func(index string, _ management.AuthFile) bool { return claims[index] > 1 })
	indexes := slices.Collect(maps.Keys(byIndex))

	names, namesErr := c.h.repo.ListCredentialDisplayNames(ctx, defaultInstanceID())
	attempts, attemptsErr := c.h.repo.GetQuotaRefreshAttempts(ctx, indexes)
	snapshots, snapshotsErr := c.h.repo.GetLatestQuotaSnapshots(ctx, indexes)
	if err := errors.Join(namesErr, attemptsErr, snapshotsErr); err != nil {
		c.h.logger.Warn("metrics scrape could not read stored login state", "error", err)
	}

	for index, file := range byIndex {
		labels := []string{
			c.safeID(repository.UsageDimensionCredential, index),
			c.safeID(repository.UsageDimensionProvider, quota.DetectProvider(file.Type, file.Provider)),
		}
		if namesErr == nil {
			name := names[file.Name].DisplayName
			if !c.isPlainText(name) {
				name = ""
			}
			sendGauge(ch, metricCredentialInfo, 1, append(labels[:2:2], name)...)
		}
		sendGauge(ch, metricDisabled, metricBool(file.Disabled), labels...)
		sendGauge(ch, metricUnavailable, metricBool(file.Unavailable), labels...)
		snapshot, ok := snapshots[index]
		hasReading := ok && snapshotMatchesFile(file, snapshot)
		reading := normalizedQuotaFromSnapshot(index, snapshot)
		if hasReading {
			c.sendQuotaWindows(ch, reading, labels)
		}
		// Without the readings a recovered login would look failed.
		if attempt, ok := attempts[index]; ok && snapshotsErr == nil {
			quota.ApplyReadingHealth(reading, quotaAttemptOf(attempt), hasReading, c.h.now().UnixMilli())
			sendGauge(ch, metricRefreshSuccess, metricBool(!reading.HasFailedRead), labels...)
		}
	}
}

func (c metricsCollector) listCredentials(ctx context.Context) ([]management.AuthFile, error) {
	ctx, cancel := context.WithTimeout(ctx, c.cpaTimeout)
	defer cancel()
	client, err := c.h.capabilityClient(ctx)
	if err != nil {
		return nil, err
	}
	return c.h.readCachedAuthFiles(ctx, client)
}

// sendQuotaWindows skips a repeated window ID, which would fail the scrape, and one that is
// not plain text, since some providers and plugins choose the ID themselves.
func (c metricsCollector) sendQuotaWindows(ch chan<- prometheus.Metric, reading *quota.NormalizedQuota, labels []string) {
	seen := map[string]bool{}
	for _, window := range reading.Windows {
		if window.UsedPercent == nil || window.ID == "" || seen[window.ID] || !c.isPlainText(window.ID) {
			continue
		}
		seen[window.ID] = true
		windowLabels := append(labels[:2:2], window.ID)
		sendGauge(ch, metricQuotaUsed, *window.UsedPercent/100, windowLabels...)
		if window.ResetAtMS != nil {
			sendGauge(ch, metricQuotaReset, float64(*window.ResetAtMS)/1000, windowLabels...)
		}
		observedAtMS := reading.ObservedAtMS
		if window.ObservedAtMS != nil {
			observedAtMS = *window.ObservedAtMS
		}
		sendGauge(ch, metricQuotaObserved, float64(observedAtMS)/1000, windowLabels...)
	}
}

func metricBool(value bool) float64 {
	if value {
		return 1
	}
	return 0
}

func sendGauge(ch chan<- prometheus.Metric, desc *prometheus.Desc, value float64, labels ...string) {
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, value, labels...)
}

func sendCounter(ch chan<- prometheus.Metric, desc *prometheus.Desc, value float64, labels ...string) {
	ch <- prometheus.MustNewConstMetric(desc, prometheus.CounterValue, value, labels...)
}

func sendSummary(ch chan<- prometheus.Metric, desc *prometheus.Desc, count, sumMS int64, labels ...string) {
	ch <- prometheus.MustNewConstSummary(desc, uint64(count), float64(sumMS)/1000, nil, labels...)
}
