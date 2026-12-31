package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/security"
)

// The caller keys leave the process masked unless the caller asks for the values,
// which is the same `include_keys=true` opt-in the provider list uses.
//
// The key page is the only reader that asks: it joins this list against the
// configuration document it edits, by the key text, because neither substitute
// identity works - a mask is not unique (it keeps a short head and tail, so two
// keys can share one) and an index moves when CPA's `api-keys` list is edited. Every
// other reader renders the mask and has no use for the value.
func TestManagementClientAPIKeysEndpoints(t *testing.T) {
	t.Parallel()
	client, baseURL, state := startProviderTestServer(t)

	// 1. GET client API keys: the list reports the keys as masks by default. Asserted
	// on the raw body as well as the decoded field, because "no plaintext key in the
	// response" is a property of the whole payload, not of one field of it.
	resp, payload := getJSON(t, client, baseURL+"/omc/api/v1/management/api-keys")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get keys status = %d body %s", resp.StatusCode, payload)
	}
	if payloadStr := string(payload); strings.Contains(payloadStr, "sk-original-key-1") {
		t.Fatalf("the default key list must not carry a plaintext key: %s", payloadStr)
	}

	var res struct {
		Keys []ClientAPIKeyItemDTO `json:"keys"`
	}
	if err := json.Unmarshal(payload, &res); err != nil || len(res.Keys) != 2 {
		t.Fatalf("unexpected keys response: %s", payload)
	}
	if want := security.MaskSecret("sk-original-key-1"); res.Keys[0].Key != want {
		t.Fatalf("default key = %q, want the display mask %q", res.Keys[0].Key, want)
	}
	// The identity fields are computed from the value, not from what is displayed,
	// so masking the field must not change them.
	if res.Keys[0].Length != len("sk-original-key-1") || res.Keys[0].Fingerprint == "" {
		t.Fatalf("masking the display value must keep the identity: %#v", res.Keys[0])
	}

	// 2. GET with the opt-in: the page that edits the keys joins on the value.
	resp, payload = getJSON(t, client, baseURL+"/omc/api/v1/management/api-keys?include_keys=true")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get keys status = %d body %s", resp.StatusCode, payload)
	}
	if err := json.Unmarshal(payload, &res); err != nil {
		t.Fatalf("unexpected keys response: %s", payload)
	}
	if res.Keys[0].Key != "sk-original-key-1" {
		t.Fatalf("an opted-in key list must carry the value, got %q", res.Keys[0].Key)
	}

	// 3. POST client API key: the response names the row it added - the index the new
	// key occupies - and does not echo back a secret the requester just sent.
	createBody := `{"key":"sk-new-client-key-3333"}`
	resp, payload = doJSON(t, client, http.MethodPost, baseURL+"/omc/api/v1/management/api-keys", createBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create key status = %d body %s", resp.StatusCode, payload)
	}
	if payloadStr := string(payload); strings.Contains(payloadStr, "sk-new-client-key-3333") {
		t.Fatalf("the create response must not echo the key: %s", payloadStr)
	}
	// Decoded as well as scanned: the assertion above pins the absence of the secret,
	// this one pins what the response actually says, so a body that quietly dropped
	// the fields would not pass as "no echo".
	var created struct {
		Status string `json:"status"`
		Index  int    `json:"index"`
		Key    string `json:"key"`
	}
	if err := json.Unmarshal(payload, &created); err != nil {
		t.Fatalf("create response is not JSON: %s", payload)
	}
	wantKey := security.MaskSecret("sk-new-client-key-3333")
	if created.Index != 2 || created.Key != wantKey || created.Status != "ok" {
		t.Fatalf("create response = %+v, want status ok, index 2, key %q", created, wantKey)
	}

	state.mu.Lock()
	keyCount := len(state.clientKeys)
	lastInserted := state.clientKeys[keyCount-1]
	state.mu.Unlock()
	if keyCount != 3 || lastInserted != "sk-new-client-key-3333" {
		t.Fatalf("CPA clientKeys not updated properly: %#v", state.clientKeys)
	}

	// 4. DELETE client API key
	delResp, _ := doJSON(t, client, http.MethodDelete, baseURL+"/omc/api/v1/management/api-keys/0", "")
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete key status = %d", delResp.StatusCode)
	}

	state.mu.Lock()
	keyCountAfterDel := len(state.clientKeys)
	state.mu.Unlock()
	if keyCountAfterDel != 2 {
		t.Fatalf("expected 2 keys after delete, got %d", keyCountAfterDel)
	}
}

func TestManagementClientAPIKeyAcceptsMaxLengthAndDistinguishes413(t *testing.T) {
	t.Parallel()
	client, baseURL, _ := startProviderTestServer(t)

	// An exact 8192-byte key is allowed by the length check and must not trip the
	// JSON body reader before validation runs.
	maxKey := "sk-" + strings.Repeat("k", 8192-3)
	createBody, _ := json.Marshal(map[string]string{"key": maxKey})
	resp, payload := doJSON(t, client, http.MethodPost, baseURL+"/omc/api/v1/management/api-keys", string(createBody))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("8192-byte key status = %d body %s, want 200", resp.StatusCode, payload)
	}

	// 8193 bytes must reach the field validator and return 400 (not 413 or malformed JSON).
	tooLongKey := "sk-" + strings.Repeat("k", 8193-3)
	tooLongBody, _ := json.Marshal(map[string]string{"key": tooLongKey})
	resp, payload = doJSON(t, client, http.MethodPost, baseURL+"/omc/api/v1/management/api-keys", string(tooLongBody))
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(payload), "exceeds maximum length") {
		t.Fatalf("8193-byte key status = %d body %s, want 400 exceeds maximum length", resp.StatusCode, payload)
	}

	// Exceeding the JSON body limit returns 413 request_too_large.
	oversized := `{"key":"` + strings.Repeat("z", managementClientKeyBodyLimit+64) + `"}`
	resp, payload = doJSON(t, client, http.MethodPost, baseURL+"/omc/api/v1/management/api-keys", oversized)
	if resp.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(string(payload), requestTooLargeCode) {
		t.Fatalf("oversized body status = %d body %s, want 413 request_too_large", resp.StatusCode, payload)
	}
}

// CPA serves everybody once its key list is empty, so the last deletion leaves a key nobody knows.
func TestDeletingTheLastClientKeyKeepsCPAClosed(t *testing.T) {
	t.Parallel()
	for name, isCoordinated := range map[string]bool{"direct write": false, "state coordinator": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fixture := newProviderTestFixture(t)
			if isCoordinated {
				if err := fixture.handler.EnableStateCoordinator(context.Background(), StateCoordinatorOptions{}); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { fixture.handler.CloseStateCoordinator(context.Background()) })
			}
			deleteFirst := func() []string {
				t.Helper()
				stored := func() []string {
					fixture.state.mu.Lock()
					defer fixture.state.mu.Unlock()
					return slices.Clone(fixture.state.clientKeys)
				}
				before := stored()
				request, _ := http.NewRequest(http.MethodDelete, fixture.baseURL+"/omc/api/v1/management/api-keys/0", nil)
				request.Header.Set("Origin", fixture.baseURL)
				response, err := fixture.client.Do(request)
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				body, _ := io.ReadAll(response.Body)
				if response.StatusCode != http.StatusOK || strings.Contains(string(body), "sk-") {
					t.Fatalf("delete = %d %s", response.StatusCode, body)
				}
				// The coordinator writes to CPA after it has answered.
				for deadline := time.Now().Add(5 * time.Second); slices.Equal(stored(), before); time.Sleep(10 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatal("the deletion never reached CPA")
					}
				}
				return stored()
			}

			if keys := deleteFirst(); !slices.Equal(keys, []string{"sk-original-key-2"}) {
				t.Fatalf("after deleting one of two keys CPA holds %v", keys)
			}
			keys := deleteFirst()
			if len(keys) != 1 || !strings.HasPrefix(keys[0], "sk-cpa-closed-") {
				t.Fatalf("after deleting the last key CPA holds %v", keys)
			}

			_, payload := getJSON(t, fixture.client, fixture.baseURL+"/omc/api/v1/management/api-keys")
			var list struct {
				Keys []ClientAPIKeyItemDTO `json:"keys"`
			}
			if err := json.Unmarshal(payload, &list); err != nil || len(list.Keys) != 1 || list.Keys[0].Alias != "Keeps the gateway closed" {
				t.Fatalf("the key page lists %s", payload)
			}
			events, err := fixture.handler.repo.ListAuditEvents(context.Background(), 50)
			if err != nil {
				t.Fatal(err)
			}
			if recorded, _ := json.Marshal(events); strings.Contains(string(recorded), keys[0]) {
				t.Fatalf("the audit log holds the key: %s", recorded)
			}
		})
	}
}
