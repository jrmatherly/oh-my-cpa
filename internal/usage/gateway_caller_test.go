package usage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/crypto"
	"github.com/oh-my-cpa/oh-my-cpa/internal/security"
)

const (
	gatewayAccess = "plugin:gateway-identity:gateway"
	callerEnding  = "#0123456789abcdef0123456789abcdef"
	otherEnding   = "#fedcba9876543210fedcba9876543210"
)

func decodeCaller(t *testing.T, apiKey, accessProvider string, fingerprinter security.Fingerprinter) Event {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"request_id": "req-1", "provider": "claude", "model": "claude-fixture",
		"api_key": apiKey, "access_provider": accessProvider,
	})
	if err != nil {
		t.Fatal(err)
	}
	event, err := DecodeEventWithFingerprinter(string(raw), "default", time.Now(), fingerprinter)
	if err != nil {
		t.Fatal(err)
	}
	return event
}

func callerCipher(t *testing.T) *crypto.Cipher {
	t.Helper()
	cipher, err := crypto.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	return cipher
}

func TestWithoutEnding(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ name, apiKey, access, want string }{
		{"ending", "jane@x.com" + callerEnding, gatewayAccess, "jane@x.com"},
		{"ending of another secret", "jane@x.com" + otherEnding, gatewayAccess, "jane@x.com"},
		{"subject", "subject:AbC" + callerEnding, gatewayAccess, "subject:AbC"},
		{"hash in the email", "a#b@x.com" + callerEnding, gatewayAccess, "a#b@x.com"},
		{"only one cut", "jane@x.com" + otherEnding + callerEnding, gatewayAccess, "jane@x.com" + otherEnding},
		{"renamed plugin", "jane@x.com" + callerEnding, "plugin:renamed:gateway", "jane@x.com"},
		{"no ending", "jane@x.com", gatewayAccess, "jane@x.com"},
		{"31 digits", "jane@x.com" + callerEnding[:32], gatewayAccess, "jane@x.com" + callerEnding[:32]},
		{"33 digits", "jane@x.com" + callerEnding + "0", gatewayAccess, "jane@x.com" + callerEnding + "0"},
		{"upper-case digits", "jane@x.com" + strings.ToUpper(callerEnding), gatewayAccess, "jane@x.com" + strings.ToUpper(callerEnding)},
		{"one letter that is no digit", "jane@x.com#0123456789abcdeg0123456789abcdef", gatewayAccess, "jane@x.com#0123456789abcdeg0123456789abcdef"},
		{"client key", "jane@x.com" + callerEnding, "config-inline", "jane@x.com" + callerEnding},
		{"another kind of plugin", "jane@x.com" + callerEnding, "plugin:other:login", "jane@x.com" + callerEnding},
		{"ending alone", callerEnding, gatewayAccess, callerEnding},
	} {
		if got := withoutEnding(Payload{APIKey: test.apiKey, AccessProvider: test.access}); got != test.want {
			t.Errorf("%s: withoutEnding = %q, want %q", test.name, got, test.want)
		}
	}

	cipher := callerCipher(t)
	want := decodeCaller(t, "jane@x.com", gatewayAccess, cipher).APIGroupKey
	if key := decodeCaller(t, "jane@x.com", "config-inline", cipher).APIGroupKey; !IsGatewayCaller(want) || IsGatewayCaller(key) || strings.TrimPrefix(key, "hmac:") == strings.TrimPrefix(want, "hmac:gateway:") {
		t.Errorf("the gateway caller %q and the client key %q of one text", want, key)
	}
	for _, ending := range []string{callerEnding, otherEnding} {
		if got := decodeCaller(t, "jane@x.com"+ending, gatewayAccess, cipher).APIGroupKey; got != want {
			t.Errorf("caller with %s has the fingerprint %q, want %q", ending, got, want)
		}
	}
}

func TestGatewayCallerName(t *testing.T) {
	t.Parallel()
	for identity, want := range map[string]string{
		" Jane@X.com ":     "jane@x.com",
		"subject:AbC":      "subject:AbC",
		" subject: AbC ":   "subject:AbC",
		"   ":              "",
		"\u212aate@x.com":  "\u212aate@x.com",
		"JOS\u00c9@x.com ": "jos\u00c9@x.com",
	} {
		if got := GatewayCallerName(identity); got != want {
			t.Errorf("GatewayCallerName(%q) = %q, want %q", identity, got, want)
		}
	}
}

func TestPluginCallerMask(t *testing.T) {
	t.Parallel()
	const email = "jane.doe@example.com"
	cipher := callerCipher(t)
	for _, access := range []string{gatewayAccess, "plugin:renamed:gateway", "plugin:other:login"} {
		for _, apiKey := range []string{email, email + callerEnding} {
			event := decodeCaller(t, apiKey, access, cipher)
			digits, isKeyed := strings.CutPrefix(event.APIGroupKey, "hmac:")
			digits = strings.TrimPrefix(digits, "gateway:")
			if want := "plugin••••••••" + digits[:4]; !isKeyed || event.APIKeyMask != want {
				t.Errorf("%s: mask = %q, want %q", access, event.APIKeyMask, want)
			}
			encoded, err := json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
			for _, part := range []string{"jane", "example", callerEnding[1:]} {
				if strings.Contains(string(encoded), part) {
					t.Errorf("%s: the event contains %q: %s", access, part, encoded)
				}
			}
		}
	}

	if got := decodeCaller(t, email, gatewayAccess, nil).APIKeyMask; got != "plugin••••••••" {
		t.Errorf("mask without a fingerprint = %q", got)
	}
	if got := decodeCaller(t, "", gatewayAccess, cipher).APIKeyMask; got != "" {
		t.Errorf("mask without a caller = %q, want none", got)
	}
	if got, want := decodeCaller(t, email, "config-inline", cipher).APIKeyMask, security.MaskSecret(email); got != want {
		t.Errorf("mask of a client key = %q, want %q", got, want)
	}
}
