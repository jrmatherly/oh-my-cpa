package management

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// keyRetryDelays spaces the attempts with a rejected key. CPA bans a client for 30 minutes at
// its fifth rejection and forgets earlier ones only after about three hours without another,
// so three attempts are followed by a longer wait.
var keyRetryDelays = [...]time.Duration{5 * time.Minute, 15 * time.Minute, 190 * time.Minute}

// GatewayState is what one console remembers about its gateway. Every management client
// of that console shares it.
type GatewayState struct {
	credentials *credentialCacheStore
	keys        *keyGuard
}

func NewGatewayState() *GatewayState {
	return &GatewayState{credentials: newCredentialCacheStore(), keys: newKeyGuard()}
}

func (c *Client) WithGatewayState(state *GatewayState) *Client {
	if c != nil && state != nil {
		c.credCache, c.keys = state.credentials, state.keys
	}
	return c
}

// NextReadTurn is called as a write takes the console's write gate, again as it gives the gate
// back, and when CPA announces a change. Configuration reads are shared only within one turn:
// a write that joined a read begun before its turn could miss an edit made elsewhere and write
// over it, and a refresh that did would miss the change it was started for.
func (s *GatewayState) NextReadTurn() {
	if s != nil {
		s.credentials.readTurn.Add(1)
	}
}

// keyGuard decides when a request may carry the management key. While the key is unproven, one
// request leads and the others wait for its answer.
type keyGuard struct {
	mu     sync.Mutex
	states map[string]*keyState
	now    func() time.Time
}

type keyState struct {
	isProven   bool
	rejections int
	retryAt    time.Time
	lead       *keyLead
}

type keyLead struct {
	done chan struct{}
	err  error
}

func newKeyGuard() *keyGuard { return &keyGuard{states: map[string]*keyState{}, now: time.Now} }

// admit returns a report function that must be called exactly once with the request's outcome.
func (g *keyGuard) admit(ctx context.Context, scope string) (report func(error), err error) {
	for {
		g.mu.Lock()
		st := g.states[scope]
		if st == nil {
			st = &keyState{}
			g.states[scope] = st
		}
		if g.now().Before(st.retryAt) {
			err := &HTTPError{StatusCode: http.StatusUnauthorized, Body: fmt.Sprintf("CPA rejected the management key or banned this client; the key is not sent again before %s, because CPA bans a client after five rejected keys", st.retryAt.Format("15:04:05 MST"))}
			g.mu.Unlock()
			return nil, err
		}
		lead := st.lead
		if st.isProven || lead == nil {
			var own *keyLead
			if !st.isProven {
				own = &keyLead{done: make(chan struct{})}
				st.lead = own
			}
			retryAt := st.retryAt
			g.mu.Unlock()
			return func(err error) { g.report(ctx, st, own, retryAt, err) }, nil
		}
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-lead.done:
		}
		if lead.err != nil {
			return nil, lead.err
		}
	}
}

func (g *keyGuard) report(ctx context.Context, st *keyState, lead *keyLead, retryAt time.Time, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var unreachable *url.Error
	var answer *HTTPError
	switch {
	case err == nil:
		// A success sent before a rejection, which moves retryAt, says nothing about the key now.
		if retryAt.Equal(st.retryAt) {
			st.isProven, st.rejections = true, 0
		}
	case strings.Contains(err.Error(), "IP banned due to too many failed attempts"):
		// CPA does not count attempts during a ban, so the schedule does not advance.
		g.refuse(st, keyRetryDelays[0])
	case strings.Contains(err.Error(), "invalid management key"):
		st.rejections = min(st.rejections+1, len(keyRetryDelays))
		g.refuse(st, keyRetryDelays[st.rejections-1])
	case lead != nil && ctx.Err() == nil && errors.As(err, &unreachable):
		// Without the URL, which names the lead's request and not the waiter's.
		lead.err = fmt.Errorf("CPA request failed: %w", unreachable.Err)
	case lead != nil && errors.As(err, &answer) && answer.StatusCode >= http.StatusBadGateway && answer.StatusCode <= http.StatusGatewayTimeout:
		// A proxy whose CPA is down. Without the body, which answers the lead's request.
		lead.err = &HTTPError{StatusCode: answer.StatusCode}
	}
	// Any other error came without a judgment of the key, and the next waiter leads.
	if lead != nil {
		st.lead = nil
		close(lead.done)
	}
}

func (g *keyGuard) refuse(st *keyState, delay time.Duration) {
	st.isProven, st.retryAt = false, g.now().Add(delay)
	slog.Default().Warn("CPA rejected the management key or banned this client; holding the key back", "retry_at", st.retryAt)
}
