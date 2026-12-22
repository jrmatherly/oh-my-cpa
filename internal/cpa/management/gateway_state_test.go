package management

import (
	"fmt"
	"testing"
	"time"
)

const guardTestKey = "wrong-management-key"

func guardTestClient(t *testing.T, url string, state *GatewayState, timeout time.Duration) *Client {
	t.Helper()
	client, err := NewClient(url, guardTestKey, timeout, false)
	if err != nil {
		t.Fatal(err)
	}
	return client.WithGatewayState(state)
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
