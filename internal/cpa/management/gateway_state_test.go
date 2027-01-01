package management

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const guardTestKey = "wrong-management-key"

var (
	errKeyRejected = &HTTPError{StatusCode: http.StatusUnauthorized, Body: `{"error":"invalid management key"}`}
	errKeyBanned   = &HTTPError{StatusCode: http.StatusForbidden, Body: `{"error":"IP banned due to too many failed attempts. Try again in 1m"}`}
)

func guardTestClient(t *testing.T, url string, state *GatewayState, timeout time.Duration) *Client {
	t.Helper()
	client, err := NewClient(url, guardTestKey, timeout, false)
	if err != nil {
		t.Fatal(err)
	}
	return client.WithGatewayState(state)
}

func newGuardClock() (*keyGuard, *time.Time) {
	now := time.Unix(1_800_000_000, 0)
	guard := newKeyGuard()
	guard.now = func() time.Time { return now }
	return guard, &now
}

func mustAdmit(t *testing.T, guard *keyGuard) func(error) {
	t.Helper()
	report, err := guard.admit(context.Background(), "cpa")
	if err != nil {
		t.Fatalf("not admitted: %v", err)
	}
	return report
}

func isAdmitted(guard *keyGuard, scope string) bool {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	report, err := guard.admit(ctx, scope)
	if err == nil {
		report(ctx.Err())
	}
	return err == nil
}

// Each console has its own state, so many gateways elsewhere cannot empty its cache.
func TestGatewayStatesKeepTheirOwnCredentials(t *testing.T) {
	newClient := func(url string) *Client { return guardTestClient(t, url, NewGatewayState(), time.Second) }
	client := newClient("http://127.0.0.1:1")
	client.credentialCache().putMetaIfGen(client.cacheScope(), "a.json", "w1", credentialMetaResult{userAgent: "ua"}, 0, 0)
	for port := range maxCredentialCacheGateways + 1 {
		other := newClient(fmt.Sprintf("http://127.0.0.1:%d", port+2))
		other.credentialCache().gateway(other.cacheScope(), true)
	}
	if meta, ok := client.credentialCache().getMeta(client.cacheScope(), "a.json", "w1"); !ok || meta.userAgent != "ua" {
		t.Fatal("another gateway emptied this console's credential cache")
	}
}

// cpaKeyCounter copies authenticateManagementKey and purgeStaleAttempts in CPA v8.1.35.
type cpaKeyCounter struct {
	count, bans         int
	last, until, purged time.Time
}

func (c *cpaKeyCounter) reject(now time.Time) {
	for !now.Before(c.purged.Add(time.Hour)) {
		if c.purged = c.purged.Add(time.Hour); c.purged.Sub(c.last) > 2*time.Hour {
			c.count = 0
		}
	}
	if now.Before(c.until) {
		return
	}
	c.last = now
	if c.count++; c.count >= 5 {
		c.until, c.count, c.bans = now.Add(30*time.Minute), 0, c.bans+1
	}
}

func TestKeyGuardStaysUnderCPABan(t *testing.T) {
	for phase := time.Duration(0); phase < time.Hour; phase += 7 * time.Minute {
		guard, now := newGuardClock()
		cpa := &cpaKeyCounter{purged: now.Add(-phase)}
		for end := now.Add(14 * 24 * time.Hour); now.Before(end); *now = now.Add(time.Minute) {
			if report, err := guard.admit(context.Background(), "cpa"); err == nil {
				cpa.reject(*now)
				report(errKeyRejected)
			}
		}
		if cpa.bans != 0 {
			t.Errorf("phase %s: banned %d times", phase, cpa.bans)
		}
	}
}

func TestKeyGuardSendsAWrongKeyOnce(t *testing.T) {
	for name, first := range map[string]int{"at start": http.StatusUnauthorized, "after a proxy error": http.StatusBadGateway} {
		t.Run(name, func(t *testing.T) {
			var requests, rejected atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				time.Sleep(20 * time.Millisecond)
				if requests.Add(1) == 1 && first != http.StatusUnauthorized {
					writer.WriteHeader(first)
					return
				}
				rejected.Add(1)
				http.Error(writer, `{"error":"invalid management key"}`, http.StatusUnauthorized)
			}))
			defer server.Close()
			state := NewGatewayState()
			var group sync.WaitGroup
			for range 50 {
				// The bare probe, because parallel Health calls share one request before the guard sees them.
				group.Go(func() {
					_, _ = guardTestClient(t, server.URL, state, 5*time.Second).probeManagementStatus(context.Background())
				})
			}
			group.Wait()
			var httpErr *HTTPError
			if err := guardTestClient(t, server.URL, state, time.Second).Health(context.Background()); !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusUnauthorized {
				t.Errorf("a held-back request must read as a rejected key, got %v", err)
			}
			if got := rejected.Load(); got != 1 {
				t.Errorf("the key was rejected %d times, want 1", got)
			}
		})
	}
}

// A catalog refresh reads its answer itself, so it does not pass through sendAccepting.
func TestKeyGuardHoldsBackACatalogRefresh(t *testing.T) {
	var refreshes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte("8"))
			return
		}
		refreshes.Add(1)
		http.Error(writer, `{"error":"invalid management key"}`, http.StatusUnauthorized)
	}))
	defer server.Close()
	client := guardTestClient(t, server.URL, NewGatewayState(), time.Second)
	for range 3 {
		if _, _, err := client.RefreshModelCatalogs(context.Background()); err == nil {
			t.Fatal("a rejected key refreshed the catalogs")
		}
	}
	if got := refreshes.Load(); got != 1 {
		t.Errorf("the rejected key was sent %d times, want 1", got)
	}
}

// A catalog refresh accepts CPA's 502 as an answer, but a proxy sends the same status.
func TestKeyGuardDoesNotTrustAnAcceptedServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()
	client := guardTestClient(t, server.URL, NewGatewayState(), time.Second)
	_, _, _ = client.RefreshModelCatalogs(context.Background())
	if _, err := client.keys.admit(context.Background(), client.cacheScope()); err != nil {
		t.Fatal(err)
	}
	if isAdmitted(client.keys, client.cacheScope()) {
		t.Error("a 502 proved the key")
	}
}

// waitBehindALead returns what a waiting request gets once the lead ends with outcome.
func waitBehindALead(t *testing.T, ctx context.Context, outcome func() error) (waited error) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		guard, _ := newGuardClock()
		report, err := guard.admit(ctx, "cpa")
		if err != nil {
			t.Fatal(err)
		}
		go func() { _, waited = guard.admit(context.Background(), "cpa") }()
		synctest.Wait()
		report(outcome())
		synctest.Wait()
	})
	return waited
}

func TestKeyGuardWaiterDoesNotNameTheLeadsRequest(t *testing.T) {
	err := waitBehindALead(t, context.Background(), func() error {
		return &url.Error{Op: "Get", URL: "http://cpa/auth-files?name=lead", Err: context.DeadlineExceeded}
	})
	if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "name=lead") {
		t.Errorf("waiter got %v", err)
	}
}

// Behind a proxy whose CPA is down, waiters that each tried in turn would add up the proxy's delay.
func TestKeyGuardWaitersShareAProxyError(t *testing.T) {
	err := waitBehindALead(t, context.Background(), func() error {
		return &HTTPError{StatusCode: http.StatusGatewayTimeout, Body: "the lead's answer"}
	})
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || *httpErr != (HTTPError{StatusCode: http.StatusGatewayTimeout}) {
		t.Errorf("waiter got %v, want a bare 504", err)
	}
}

func TestKeyGuardSchedule(t *testing.T) {
	guard, now := newGuardClock()
	mustAdmit(t, guard)(errKeyRejected)
	*now = now.Add(5*time.Minute - time.Second)
	if isAdmitted(guard, "cpa") {
		t.Error("retried before 5 minutes")
	}
	*now = now.Add(time.Second)
	mustAdmit(t, guard)(errKeyRejected)
	*now = now.Add(15*time.Minute - time.Second)
	if isAdmitted(guard, "cpa") {
		t.Error("retried before 15 minutes")
	}
	*now = now.Add(time.Second)
	mustAdmit(t, guard)(nil)
	mustAdmit(t, guard)(errKeyRejected)
	*now = now.Add(5 * time.Minute)
	if !isAdmitted(guard, "cpa") {
		t.Error("a success must start the schedule again at 5 minutes")
	}
	mustAdmit(t, guard)(nil)
	first, second := mustAdmit(t, guard), mustAdmit(t, guard)
	third := mustAdmit(t, guard)
	for _, report := range []func(error){first, second, third} {
		report(errKeyRejected)
	}
	*now = now.Add(190*time.Minute - time.Second)
	if isAdmitted(guard, "cpa") {
		t.Error("three rejections together must wait 190 minutes")
	}
	*now = now.Add(time.Second)
	if !isAdmitted(guard, "cpa") {
		t.Error("not retried after 190 minutes")
	}
}

func TestKeyGuardRecoversAfterABan(t *testing.T) {
	guard, now := newGuardClock()
	for end := now.Add(29 * time.Minute); now.Before(end); *now = now.Add(5 * time.Minute) {
		mustAdmit(t, guard)(errKeyBanned)
	}
	if !isAdmitted(guard, "cpa") {
		t.Error("the console must try again within 5 minutes of a ban ending")
	}
}

func TestKeyGuardIgnoresALateSuccess(t *testing.T) {
	guard, now := newGuardClock()
	mustAdmit(t, guard)(nil)
	slow, next := mustAdmit(t, guard), mustAdmit(t, guard)
	next(errKeyRejected)
	slow(nil)
	*now = now.Add(5 * time.Minute)
	mustAdmit(t, guard)
	if isAdmitted(guard, "cpa") {
		t.Error("a success sent before the rejection let requests go side by side")
	}
}

func TestKeyGuardSurvivesACancelledLead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	err := waitBehindALead(t, ctx, func() error {
		cancel()
		return &url.Error{Op: "Get", URL: "http://cpa", Err: ctx.Err()}
	})
	if err != nil {
		t.Errorf("a cancelled request failed the one waiting behind it: %v", err)
	}
}

// A request that never reports would hold every later one until a restart.
func TestKeyGuardIsReleasedWhenCPAIsUnreachable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("8"))
	}))
	client := guardTestClient(t, server.URL, NewGatewayState(), time.Second)
	if err := client.requireManagementV8(context.Background()); err != nil {
		t.Fatal(err)
	}
	server.Close()
	for name, send := range map[string]func() error{
		"usage channel": func() error { return client.ProbeUsageChannel(context.Background()) },
		"plugin page": func() error {
			_, err := client.sendPluginHost(context.Background(), http.MethodGet, "/v8/management/plugins/x/page", "", nil, nil, pluginHostManagementAuth)
			return err
		},
	} {
		client.keys = newKeyGuard()
		if err := send(); err == nil {
			t.Errorf("%s: reached a closed server", name)
		}
		if !isAdmitted(client.keys, client.cacheScope()) {
			t.Errorf("%s: the guard was not released", name)
		}
	}
}

func TestKeyGuardWaitersShareADeadGateway(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	state, started := NewGatewayState(), time.Now()
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			_, _ = guardTestClient(t, "http://"+listener.Addr().String(), state, 200*time.Millisecond).probeManagementStatus(context.Background())
		})
	}
	group.Wait()
	if waited := time.Since(started); waited > 2*time.Second {
		t.Errorf("20 callers waited %s for a gateway that never answers", waited)
	}
}

func TestKeyGuardLeavesAnAcceptedKeyAlone(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == managementV8Prefix+"/slow" {
			<-release
		}
		_, _ = writer.Write([]byte("8"))
	}))
	defer server.Close()
	defer close(release)
	state := NewGatewayState()
	var version int
	read := func(path string, timeout time.Duration) error {
		return guardTestClient(t, server.URL, state, timeout).DoJSON(context.Background(), http.MethodGet, path, &version)
	}
	if err := read("/fast", time.Second); err != nil {
		t.Fatal(err)
	}
	if err := read("/slow", 50*time.Millisecond); err == nil {
		t.Fatal("the slow read must time out")
	}
	go func() {
		var ignored int
		_ = guardTestClient(t, server.URL, state, 3*time.Second).DoJSON(context.Background(), http.MethodGet, "/slow", &ignored)
	}()
	time.Sleep(50 * time.Millisecond)
	if err := read("/fast", time.Second); err != nil {
		t.Errorf("a timeout elsewhere held back a good key: %v", err)
	}
}

func TestKeyGuardJudgesPluginAnswers(t *testing.T) {
	for name, test := range map[string]struct {
		status     int
		serverID   string
		body       string
		wantClosed bool
		wantProven bool
	}{
		"CPA refused the key":        {status: http.StatusUnauthorized, body: `{"error":"invalid management key"}`, wantClosed: true},
		"the plugin's own refusal":   {status: http.StatusUnauthorized, body: `{"error":"sign in"}`},
		"the plugin relays the text": {status: http.StatusUnauthorized, serverID: "7d9a3e2c-4b18-4f5a-9c6e-8a2b1d4f6e90", body: `{"error":"invalid management key"}`, wantProven: true},
		"a proxy redirects":          {status: http.StatusFound},
		"the plugin answers":         {status: http.StatusOK, wantProven: true},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.Path == managementV8Prefix+MANAGEMENT_V8_PROBE_ENDPOINT {
					_, _ = writer.Write([]byte("8"))
					return
				}
				if test.serverID != "" {
					writer.Header().Set("X-CPA-SERVER-ID", test.serverID)
				}
				http.Error(writer, test.body, test.status)
			}))
			defer server.Close()
			client := guardTestClient(t, server.URL, NewGatewayState(), time.Second)
			if err := client.requireManagementV8(context.Background()); err != nil {
				t.Fatal(err)
			}
			client.keys = newKeyGuard() // The version probe proved the key; judge the plugin's answer alone.
			if _, err := client.sendPluginHost(context.Background(), http.MethodGet, "/v8/management/plugins/x/page", "", nil, nil, pluginHostManagementAuth); err != nil {
				t.Fatal(err)
			}
			_, err := client.keys.admit(context.Background(), client.cacheScope())
			if isClosed := err != nil; isClosed != test.wantClosed {
				t.Errorf("guard closed = %v, want %v", isClosed, test.wantClosed)
			}
			// While a key is unproven, a second request waits for the one admitted above.
			if isProven := isAdmitted(client.keys, client.cacheScope()); isProven != test.wantProven {
				t.Errorf("key proven = %v, want %v", isProven, test.wantProven)
			}
		})
	}
}

// Redacting the key first would cut it out of CPA's sentence and hide the rejection.
func TestKeyGuardReadsARejectionThatContainsTheKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		http.Error(writer, `{"error":"invalid management key"}`, http.StatusUnauthorized)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "management", time.Second, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Health(context.Background()); err == nil {
		t.Fatal("the key must be rejected")
	}
	if isAdmitted(client.keys, client.cacheScope()) {
		t.Error("the rejection did not close the guard")
	}
}

func TestKeyGuardOnTheUsageChannel(t *testing.T) {
	for name, test := range map[string]struct {
		answer     string
		wantClosed bool
	}{
		"rejected key":    {"-ERR invalid management key\r\n", true},
		"an HTTP proxy":   {"HTTP/1.1 400 Bad Request\r\n\r\n", false},
		"channel is off":  {"-ERR redis usage output disabled in home mode\r\n", false},
		"accepted by CPA": {"+OK\r\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			var connections atomic.Int32
			go func() {
				for {
					conn, err := listener.Accept()
					if err != nil {
						return
					}
					connections.Add(1)
					_, _ = conn.Read(make([]byte, 256))
					_, _ = conn.Write([]byte(test.answer))
					_ = conn.Close()
				}
			}()
			client := guardTestClient(t, "http://"+listener.Addr().String(), NewGatewayState(), time.Second)
			_ = client.ProbeUsageChannel(context.Background())
			_, err = client.keys.admit(context.Background(), client.cacheScope())
			if isClosed := err != nil; isClosed != test.wantClosed {
				t.Errorf("guard closed = %v, want %v", isClosed, test.wantClosed)
			}
			if test.wantClosed {
				_ = client.ProbeUsageChannel(context.Background())
				time.Sleep(20 * time.Millisecond)
				if got := connections.Load(); got != 1 {
					t.Errorf("a held-back key opened %d connections, want 1", got)
				}
			}
		})
	}
}
