package app

import (
	"fmt"
	"net"
	"net/http"
)

// startMetrics serves the metrics on their own address when one is configured, and returns
// nil when none is. A serving failure is sent to serverErrors.
func (a *App) startMetrics(serverErrors chan<- error) (*http.Server, error) {
	if a.cfg.MetricsListenAddr == "" {
		return nil, nil
	}
	listener, err := net.Listen("tcp", a.cfg.MetricsListenAddr)
	if err != nil {
		return nil, fmt.Errorf("listen on %s (set OMCPA_METRICS_LISTEN_ADDR to change the metrics listen address): %w", a.cfg.MetricsListenAddr, err)
	}
	// This port has no sign-in, so it serves nothing but the metrics.
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", a.handler.MetricsHandler())
	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: a.httpServer.ReadHeaderTimeout,
		ReadTimeout:       a.httpServer.ReadTimeout,
		WriteTimeout:      a.httpServer.WriteTimeout,
		IdleTimeout:       a.httpServer.IdleTimeout,
	}
	a.logger.Info("metrics server listening", "addr", listener.Addr().String())
	go func() {
		serverErrors <- server.Serve(listener)
	}()
	return server, nil
}
