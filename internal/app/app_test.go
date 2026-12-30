package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
)

// TestRetentionRunsWithCaptureOff pins that switching capture off does not switch
// retention off. A deployment that collects usage elsewhere still holds the records
// it captured before; they used to stay forever because maintenance was built only
// as part of the capture pipeline.
func TestRetentionRunsWithCaptureOff(t *testing.T) {
	t.Setenv("OMCPA_MASTER_KEY", "app-test-master-key-0123456789abcdef")
	t.Setenv("OMCPA_DATA_DIR", t.TempDir())
	t.Setenv("OMCPA_USAGE_INGEST_MODE", "off")
	t.Setenv("OMCPA_UPDATE_CHECK_ENABLED", "false")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DatabasePath = filepath.Join(cfg.DataDir, "app.db")
	application, err := New(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = application.Close() })
	if application.pipeline != nil {
		t.Fatal("capture is off, yet a capture pipeline was built")
	}
	if application.usageMaintenance == nil {
		t.Fatal("capture is off and nothing will apply retention to the records already stored")
	}
}

func TestRunReportsProcessListenAddressConflictWithoutLoggingListening(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = occupied.Close() })

	t.Setenv("OMCPA_MASTER_KEY", "app-test-master-key-0123456789abcdef")
	t.Setenv("OMCPA_DATA_DIR", t.TempDir())
	t.Setenv("OMCPA_LISTEN_ADDR", occupied.Addr().String())
	t.Setenv("OMCPA_USAGE_INGEST_MODE", "off")
	t.Setenv("OMCPA_UPDATE_CHECK_ENABLED", "false")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	var logBuffer bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuffer, nil))
	application, err := New(context.Background(), cfg, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = application.Close() })

	runErr := application.Run(context.Background())
	if runErr == nil {
		t.Fatal("expected listen conflict error")
	}
	if !strings.Contains(runErr.Error(), "OMCPA_LISTEN_ADDR") {
		t.Fatalf("listen conflict error must name OMCPA_LISTEN_ADDR, got: %v", runErr)
	}
	if strings.Contains(runErr.Error(), "OMCPA_BIND") {
		t.Fatalf("process listen error must not name Compose host variable OMCPA_BIND, got: %v", runErr)
	}
	if strings.Contains(logBuffer.String(), "HTTP server listening") {
		t.Fatalf("server logged that it was listening before socket bind succeeded:\n%s", logBuffer.String())
	}
}

func TestNewReportsUnwritableDataDirectoryWithProcessIdentity(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses 0500 directory permissions")
	}
	readOnlyDir := filepath.Join(t.TempDir(), "readonly-data")
	if err := os.MkdirAll(readOnlyDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnlyDir, 0o700) })

	t.Setenv("OMCPA_MASTER_KEY", "app-test-master-key-0123456789abcdef")
	t.Setenv("OMCPA_DATA_DIR", readOnlyDir)
	t.Setenv("OMCPA_USAGE_INGEST_MODE", "off")
	t.Setenv("OMCPA_UPDATE_CHECK_ENABLED", "false")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	_, err = New(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil {
		t.Fatal("expected permission error on unwritable data directory")
	}
	wantIdentity := fmt.Sprintf("uid:gid %d:%d", os.Geteuid(), os.Getegid())
	if !strings.Contains(err.Error(), readOnlyDir) || !strings.Contains(err.Error(), wantIdentity) {
		t.Fatalf("permission error must name directory %q and %q, got: %v", readOnlyDir, wantIdentity, err)
	}
}

// Fork: the usage ranking reports to a third-party service, so a console builds it only when
// OMCPA_RANKING_ENABLED asks; without the service nothing can reach the ranking host.
func TestRankingServiceIsBuiltOnlyWhenEnabled(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Setenv("OMCPA_MASTER_KEY", "app-test-master-key-0123456789abcdef")
		t.Setenv("OMCPA_DATA_DIR", t.TempDir())
		t.Setenv("OMCPA_USAGE_INGEST_MODE", "off")
		t.Setenv("OMCPA_UPDATE_CHECK_ENABLED", "false")
		t.Setenv("OMCPA_RANKING_ENABLED", fmt.Sprint(enabled))
		cfg, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		cfg.DatabasePath = filepath.Join(cfg.DataDir, "app.db")
		application, err := New(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatal(err)
		}
		if built := application.ranking != nil; built != enabled {
			t.Errorf("OMCPA_RANKING_ENABLED=%v built the ranking service: %v", enabled, built)
		}
		_ = application.Close()
	}
}

// A client without the console's shared guard would spend its own attempts toward CPA's ban.
func TestClientsOutsideTheHandlerShareItsKeyGuard(t *testing.T) {
	var rejected atomic.Int32
	cpa := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		rejected.Add(1)
		http.Error(writer, `{"error":"invalid management key"}`, http.StatusUnauthorized)
	}))
	defer cpa.Close()
	t.Setenv("OMCPA_MASTER_KEY", "app-test-master-key-0123456789abcdef")
	t.Setenv("OMCPA_DATA_DIR", t.TempDir())
	t.Setenv("OMCPA_CPA_BASE_URL", cpa.URL)
	t.Setenv("OMCPA_CPA_MANAGEMENT_KEY", "wrong-management-key")
	t.Setenv("OMCPA_USAGE_INGEST_MODE", "auto")
	t.Setenv("OMCPA_UPDATE_CHECK_ENABLED", "false")
	t.Setenv("OMCPA_RANKING_ENABLED", "true")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	application, err := New(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = application.Close() })

	if _, err := application.pricing.SyncOnce(t.Context()); err == nil {
		t.Error("model discovery must fail with a rejected key")
	}
	if _, err := application.ranking.StartRegistration(t.Context()); err == nil {
		t.Error("ranking registration must fail with a rejected key")
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- application.pipeline.Run(ctx) }()
	isRejected := false
	for deadline := time.Now().Add(10 * time.Second); !isRejected && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		status, _ := application.pipeline.CollectorStatus()
		isRejected = status.AuthRejected
	}
	cancel()
	<-done
	if !isRejected {
		t.Error("the collector must report the rejected key")
	}
	if got := rejected.Load(); got != 1 {
		t.Errorf("CPA rejected the key %d times, want 1", got)
	}
}

// newMetricsTestApp builds an app without the refresh loops, which on a new database start
// by fetching exchange rates and holidays from the internet.
func newMetricsTestApp(t *testing.T, listenAddr, metricsAddr string, logs io.Writer) *App {
	t.Helper()
	t.Setenv("OMCPA_MASTER_KEY", "app-test-master-key-0123456789abcdef")
	t.Setenv("OMCPA_DATA_DIR", t.TempDir())
	t.Setenv("OMCPA_LISTEN_ADDR", listenAddr)
	t.Setenv("OMCPA_METRICS_LISTEN_ADDR", metricsAddr)
	t.Setenv("OMCPA_USAGE_INGEST_MODE", "off")
	t.Setenv("OMCPA_UPDATE_CHECK_ENABLED", "false")
	t.Setenv("OMCPA_CPA_BASE_URL", "")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	application, err := New(context.Background(), cfg, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = application.Close() })
	application.refreshScheduler = nil
	return application
}

// freeAddr reserves a loopback port and releases it for the app to bind.
func freeAddr(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

func assertBindable(t *testing.T, addr string) {
	t.Helper()
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Errorf("%s is still in use: %v", addr, err)
		return
	}
	_ = listener.Close()
}

func TestRunServesOnlyMetricsOnTheMetricsAddress(t *testing.T) {
	listenAddr, metricsAddr := freeAddr(t), freeAddr(t)
	application := newMetricsTestApp(t, listenAddr, metricsAddr, io.Discard)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- application.Run(ctx) }()

	request := func(method, path string) (int, string) {
		req, err := http.NewRequest(method, "http://"+metricsAddr+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		return response.StatusCode, string(body)
	}
	code, body := request(http.MethodGet, "/metrics")
	for deadline := time.Now().Add(10 * time.Second); code == 0 && time.Now().Before(deadline); code, body = request(http.MethodGet, "/metrics") {
		time.Sleep(20 * time.Millisecond)
	}
	if code != http.StatusOK || !strings.Contains(body, "omcpa_build_info{") || !strings.Contains(body, "omcpa_cpa_up 0") {
		t.Fatalf("GET /metrics = %d:\n%s", code, body)
	}
	for _, path := range []string{"/", "/api/healthz", "/debug/pprof/"} {
		if code, _ := request(http.MethodGet, path); code != http.StatusNotFound {
			t.Errorf("GET %s on the metrics port = %d, want 404", path, code)
		}
	}
	if code, _ := request(http.MethodPost, "/metrics"); code != http.StatusMethodNotAllowed {
		t.Errorf("POST /metrics = %d, want 405", code)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v after a clean stop", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not stop")
	}
	assertBindable(t, listenAddr)
	assertBindable(t, metricsAddr)
}

func TestRunReportsMetricsAddressConflict(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = occupied.Close() })
	listenAddr := freeAddr(t)
	var logs bytes.Buffer
	application := newMetricsTestApp(t, listenAddr, occupied.Addr().String(), &logs)
	// Without the check under test Run would serve until its context ends.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := application.Run(ctx); err == nil || !strings.Contains(err.Error(), "OMCPA_METRICS_LISTEN_ADDR") {
		t.Fatalf("a taken metrics port must name OMCPA_METRICS_LISTEN_ADDR, got: %v", err)
	}
	if strings.Contains(logs.String(), "HTTP server listening") {
		t.Fatalf("the console logged that it was listening:\n%s", logs.String())
	}
	assertBindable(t, listenAddr)

	application.cfg.MetricsListenAddr = "192.0.2.1:9464"
	if _, err := application.startMetrics(nil); err == nil || !strings.Contains(err.Error(), "OMCPA_METRICS_LISTEN_ADDR") {
		t.Errorf("an address this host lacks must name the setting, got: %v", err)
	}
	application.cfg.MetricsListenAddr = ""
	if server, err := application.startMetrics(nil); server != nil || err != nil {
		t.Errorf("no metrics address must open no port, got %v, %v", server, err)
	}
}

// Fork: only the updater container holds the Docker socket. Upstream sets this option on a native
// console, so a merge can bring it back without a conflict.
func TestTheConsoleNeverAsksForTheDockerSocket(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("app.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(source), "AllowLocalDockerCPA") {
		t.Fatal("app.go lets the native updater open the Docker socket")
	}
}
