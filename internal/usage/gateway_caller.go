package usage

import (
	"fmt"
	"strings"

	"github.com/oh-my-cpa/oh-my-cpa/internal/security"
)

// GatewayCallerName gives the name under which the gateway plugin reports an
// email, or `subject:` and a subject. It must match the plugin's `decide.go`.
func GatewayCallerName(identity string) string {
	identity = strings.TrimSpace(identity)
	// Two subjects can differ in case alone.
	if subject, ok := strings.CutPrefix(identity, "subject:"); ok {
		return "subject:" + strings.TrimSpace(subject)
	}
	// strings.ToLower turns the Kelvin sign into a plain k, which gives two people one name.
	return strings.Map(func(letter rune) rune {
		if 'A' <= letter && letter <= 'Z' {
			return letter + 'a' - 'A'
		}
		return letter
	}, identity)
}

// withoutEnding cuts the `#` and 32 hex digits that the gateway plugin adds to a caller.
// It cuts once, because an email can itself end like somebody else's whole name.
func withoutEnding(payload Payload) string {
	key := payload.APIKey
	if !strings.HasPrefix(payload.AccessProvider, "plugin:") || !strings.HasSuffix(payload.AccessProvider, ":gateway") {
		return key
	}
	at := len(key) - len("#") - 32
	if at < 1 || key[at] != '#' || strings.Trim(key[at+1:], "0123456789abcdef") != "" {
		return key
	}
	return key[:at]
}

// callerMask shows part of the fingerprint for a plugin's caller, whose name can be an email.
func callerMask(payload Payload, groupKey string) string {
	if !strings.HasPrefix(payload.AccessProvider, "plugin:") || trim(payload.APIKey) == "" {
		return security.MaskSecret(payload.APIKey)
	}
	_, digits, _ := strings.Cut(groupKey, "hmac:")
	return fmt.Sprintf("plugin%s%.4s", security.MaskRun, digits)
}
