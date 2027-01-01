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

// gatewayCallerPrefix keeps the fingerprints of gateway callers apart from those of client keys.
// People can sometimes set their own email at the provider, and a key whose text they set there must
// not count as theirs. It sorts all of them together, so that an index finds the first one.
const gatewayCallerPrefix = "hmac:gateway:"

func IsGatewayCaller(groupKey string) bool {
	return strings.HasPrefix(groupKey, gatewayCallerPrefix) && groupKey != gatewayCallerPrefix
}

// GatewayCallerRange holds every gateway caller, from the first value up to the second.
func GatewayCallerRange() (string, string) { return gatewayCallerPrefix, "hmac:gateway;" }

// GatewayCallerFingerprint names a caller of the gateway in the usage records. It is empty for an
// empty name.
func GatewayCallerFingerprint(fingerprinter security.Fingerprinter, name string) (string, error) {
	fingerprint, err := security.Fingerprint(fingerprinter, "usage-gateway-caller", name)
	if err != nil || fingerprint == "" {
		return "", err
	}
	return gatewayCallerPrefix + strings.TrimPrefix(fingerprint, "hmac:"), nil
}

func isOfGateway(payload Payload) bool {
	return strings.HasPrefix(payload.AccessProvider, "plugin:") && strings.HasSuffix(payload.AccessProvider, ":gateway")
}

// withoutEnding cuts the `#` and 32 hex digits that the gateway plugin adds to a caller.
// It cuts once, because an email can itself end like somebody else's whole name.
func withoutEnding(payload Payload) string {
	key := payload.APIKey
	if !isOfGateway(payload) {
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
	digits = strings.TrimPrefix(digits, "gateway:")
	return fmt.Sprintf("plugin%s%.4s", security.MaskRun, digits)
}
