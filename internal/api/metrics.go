package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
)

const (
	// metricsScrapeTimeout stays under Prometheus's default 10-second scrape timeout. A
	// collector gets no request context, so nothing else would stop a slow read.
	metricsScrapeTimeout = 8 * time.Second
	metricsCPATimeout    = 5 * time.Second
)

var (
	metricUsageLabels = []string{"model", "provider", "auth_index"}

	metricBuildInfo = prometheus.NewDesc("omcpa_build_info", "Running Oh My CPA version.", []string{"version"}, nil)

	metricRequests    = prometheus.NewDesc("omcpa_usage_requests_total", "Requests recorded.", metricUsageLabels, nil)
	metricFailures    = prometheus.NewDesc("omcpa_usage_failures_total", "Recorded requests that failed.", metricUsageLabels, nil)
	metricTokens      = prometheus.NewDesc("omcpa_usage_tokens_total", "Tokens used, by type: prompt (cache reads included) or completion.", append(metricUsageLabels[:3:3], "type"), nil)
	metricCacheTokens = prometheus.NewDesc("omcpa_usage_cache_read_tokens_total", "Prompt tokens read from cache, a subset of the prompt tokens.", metricUsageLabels, nil)
	metricCost        = prometheus.NewDesc("omcpa_usage_cost_usd_total", "Cost of the priced requests in US dollars. Pricing older requests raises it at once.", metricUsageLabels, nil)
	metricPriced      = prometheus.NewDesc("omcpa_usage_priced_requests_total", "Requests that had a price. The cost leaves out the others.", metricUsageLabels, nil)
	metricDuration    = prometheus.NewDesc("omcpa_usage_request_duration_seconds", "Request duration.", metricUsageLabels, nil)
	metricTTFT        = prometheus.NewDesc("omcpa_usage_time_to_first_token_seconds", "Time to first token, for the requests that reported it.", metricUsageLabels, nil)

	metricCollectorUp  = prometheus.NewDesc("omcpa_usage_collector_up", "Whether usage collection from CPA is running and its latest attempt succeeded.", nil, nil)
	metricLastCapture  = prometheus.NewDesc("omcpa_usage_last_capture_timestamp_seconds", "When usage was last captured from CPA.", nil, nil)
	metricCoverageGaps = prometheus.NewDesc("omcpa_usage_coverage_gaps_total", "Periods since startup in which usage may have been missed.", nil, nil)

	metricDescs = []*prometheus.Desc{
		metricBuildInfo,
		metricRequests, metricFailures, metricTokens, metricCacheTokens, metricCost, metricPriced, metricDuration, metricTTFT,
		metricCollectorUp, metricLastCapture, metricCoverageGaps,
	}
)

// MetricsHandler serves Prometheus metrics without authentication, so it must never be
// mounted on the console's router. Its values carry no email, key or account ID.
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

func (c metricsCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range metricDescs {
		ch <- desc
	}
}

func (c metricsCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), metricsScrapeTimeout)
	defer cancel()
	sendGauge(ch, metricBuildInfo, 1, c.h.cfg.Version)
	if !c.collectUsage(ctx, ch) {
		return
	}
	c.collectPipeline(ctx, ch)
}

// collectUsage reports false when usage could not be read, which fails the whole scrape: a
// scrape without its counters must not look healthy.
func (c metricsCollector) collectUsage(ctx context.Context, ch chan<- prometheus.Metric) bool {
	facts, err := c.h.repo.QueryUsageFacts(ctx, repository.UsageFactQuery{
		InstanceID: defaultInstanceID(),
		ToMS:       c.h.now().UnixMilli(),
		Dimensions: []repository.UsageDimension{repository.UsageDimensionModel, repository.UsageDimensionProvider, repository.UsageDimensionCredential},
	})
	if err != nil {
		c.h.logger.Warn("metrics scrape could not read usage", "error", err)
		// The response body carries this text, so it never holds the database error.
		ch <- prometheus.NewInvalidMetric(metricRequests, errors.New("usage could not be read"))
		return false
	}
	for _, row := range facts.Rows {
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

func (c metricsCollector) collectPipeline(ctx context.Context, ch chan<- prometheus.Metric) {
	if c.h.usage == nil {
		return
	}
	status, err := c.h.usage.Status(ctx)
	if err != nil {
		c.h.logger.Warn("metrics scrape could not read the usage collector's status", "error", err)
		return
	}
	sendGauge(ch, metricCollectorUp, metricBool(status.Healthy))
	sendCounter(ch, metricCoverageGaps, float64(status.Collector.CoverageGaps))
	if captured := status.Collector.LastCaptureAt; captured != nil {
		sendGauge(ch, metricLastCapture, float64(captured.UnixMilli())/1000)
	}
}

func metricBool(value bool) float64 {
	if value {
		return 1
	}
	return 0
}

func sendGauge(ch chan<- prometheus.Metric, desc *prometheus.Desc, value float64, labels ...string) {
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, value, metricLabels(labels)...)
}

func sendCounter(ch chan<- prometheus.Metric, desc *prometheus.Desc, value float64, labels ...string) {
	ch <- prometheus.MustNewConstMetric(desc, prometheus.CounterValue, value, metricLabels(labels)...)
}

func sendSummary(ch chan<- prometheus.Metric, desc *prometheus.Desc, count, sumMS int64, labels ...string) {
	ch <- prometheus.MustNewConstSummary(desc, uint64(count), float64(sumMS)/1000, nil, metricLabels(labels)...)
}

// metricLabels keeps one stored name that is not UTF-8 from failing every scrape.
func metricLabels(labels []string) []string {
	valid := make([]string, len(labels))
	for index, label := range labels {
		valid[index] = strings.ToValidUTF8(label, "\uFFFD")
	}
	return valid
}
