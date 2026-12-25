package management

import (
	"bytes"
	"compress/gzip"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

func unwrapHTTPTransport(rt http.RoundTripper) *http.Transport {
	if direct, ok := rt.(*http.Transport); ok {
		return direct
	}
	if wrapped, ok := rt.(*compressingTransport); ok {
		return wrapped.unwrapTransport()
	}
	return nil
}

func TestClientsReuseConnectionsWithoutSharingCredentials(t *testing.T) {
	t.Parallel()
	var connections atomic.Int64
	var request atomic.Int64
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The gate's probe is cached per gateway, so only the first client sends it.
		if r.URL.Path == "/v8/management"+MANAGEMENT_V8_PROBE_ENDPOINT {
			_, _ = w.Write([]byte("8"))
			return
		}
		expected := "Bearer first-key"
		if request.Add(1) == 2 {
			expected = "Bearer second-key"
		}
		if got := r.Header.Get("Authorization"); got != expected {
			t.Errorf("authorization leaked between clients: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.Start()
	defer server.Close()
	for _, key := range []string{"first-key", "second-key"} {
		client, err := NewClient(server.URL, key, time.Second, false)
		if err != nil {
			t.Fatal(err)
		}
		var response map[string]bool
		if err := client.DoJSON(context.Background(), http.MethodGet, "/config", &response); err != nil {
			t.Fatal(err)
		}
	}
	if got := connections.Load(); got != 1 {
		t.Fatalf("new clients opened %d TCP connections; want one reused connection", got)
	}
}

func TestClientTransportTLSPoliciesRemainIsolated(t *testing.T) {
	t.Parallel()
	secure, _ := NewClient("https://example.test", "key", time.Second, false)
	insecure, _ := NewClient("https://example.test", "key", 2*time.Second, true)
	if secure.httpClient.Transport == insecure.httpClient.Transport {
		t.Fatal("TLS policies share transport")
	}
	if unwrapHTTPTransport(secure.httpClient.Transport).TLSClientConfig.InsecureSkipVerify {
		t.Fatal("secure client skips verification")
	}
	if !unwrapHTTPTransport(insecure.httpClient.Transport).TLSClientConfig.InsecureSkipVerify {
		t.Fatal("operator opt-in lost")
	}
	if secure.httpClient.Timeout != time.Second || insecure.httpClient.Timeout != 2*time.Second {
		t.Fatal("timeouts shared")
	}
}

func TestClientNegotiatesZstdAndGzipTransparently(t *testing.T) {
	t.Parallel()
	for _, enc := range []string{"zstd", "gzip"} {
		t.Run(enc, func(t *testing.T) {
			var sawAcceptEncoding string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v8/management"+MANAGEMENT_V8_PROBE_ENDPOINT {
					_, _ = w.Write([]byte("8"))
					return
				}
				sawAcceptEncoding = r.Header.Get("Accept-Encoding")
				raw := []byte(`{"config-version":8,"server":{"server-id":"11111111-2222-4333-8444-555555555555"}}`)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-CPA-SERVER-ID", "11111111-2222-4333-8444-555555555555")
				w.Header().Set("X-CPA-Version", "8.1.36")
				switch enc {
				case "zstd":
					encoder, err := zstd.NewWriter(nil)
					if err != nil {
						t.Fatal(err)
					}
					wire := encoder.EncodeAll(raw, nil)
					_ = encoder.Close()
					w.Header().Set("Content-Encoding", "zstd")
					_, _ = w.Write(wire)
				case "gzip":
					var buf bytes.Buffer
					gz := gzip.NewWriter(&buf)
					_, _ = gz.Write(raw)
					_ = gz.Close()
					w.Header().Set("Content-Encoding", "gzip")
					_, _ = w.Write(buf.Bytes())
				}
			}))
			defer server.Close()

			client, err := NewClient(server.URL, "secret-key", 5*time.Second, false)
			if err != nil {
				t.Fatal(err)
			}
			// The store shared by all tests is emptied when it fills up.
			client.credCache = newCredentialCacheStore()
			view, _, err := client.ConfigView(context.Background())
			if err != nil {
				t.Fatalf("ConfigView (%s): %v", enc, err)
			}
			if !strings.Contains(sawAcceptEncoding, "zstd") || !strings.Contains(sawAcceptEncoding, "gzip") {
				t.Fatalf("Accept-Encoding = %q, want zstd and gzip", sawAcceptEncoding)
			}
			if !IsCompleteV8ConfigView(view) {
				t.Fatalf("expected complete v8 view, got %#v", view)
			}
			if got := client.ObservedServerID(); got != "11111111-2222-4333-8444-555555555555" {
				t.Fatalf("ObservedServerID() = %q, want harvested server-id", got)
			}
			ver, _, _ := client.ObservedGatewayMeta()
			if ver != "8.1.36" {
				t.Fatalf("ObservedGatewayMeta version = %q, want 8.1.36", ver)
			}
		})
	}
}

// The decoder reports a body cut before its first frame as a plain EOF.
func TestACompressedReplyCutShortIsAnError(t *testing.T) {
	t.Parallel()
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	wire := encoder.EncodeAll([]byte("config-version: 8\n"), nil)
	_ = encoder.Close()
	for _, kept := range []int{0, 1, len(wire) - 1} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v8/management"+MANAGEMENT_V8_PROBE_ENDPOINT {
				_, _ = w.Write([]byte("8"))
				return
			}
			w.Header().Set("Content-Encoding", "zstd")
			w.Header().Set("Content-Length", strconv.Itoa(len(wire)))
			_, _ = w.Write(wire[:kept])
		}))
		client, err := NewClient(server.URL, "secret-key", 5*time.Second, false)
		if err != nil {
			t.Fatal(err)
		}
		if yaml, err := client.ConfigYAML(context.Background()); err == nil {
			t.Errorf("%d of %d bytes read as a complete document %q", kept, len(wire), yaml)
		}
		server.Close()
	}
}

func TestASharedReadIsNeverJoinedOnceItHasAnswered(t *testing.T) {
	t.Parallel()
	// The window is a few instructions wide; more groups than processors make the scheduler open it.
	var callers sync.WaitGroup
	for range 4 * runtime.GOMAXPROCS(0) {
		callers.Go(func() {
			var group inflightGroup[int]
			for want := range 5_000 {
				got, err := group.Do(context.Background(), "key", func(context.Context) (int, error) { return want, nil })
				if err != nil || got != want {
					t.Errorf("call %d answered %d, %v", want, got, err)
					return
				}
			}
		})
	}
	callers.Wait()
}
