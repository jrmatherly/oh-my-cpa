package operations

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/capability"
	"github.com/oh-my-cpa/oh-my-cpa/internal/security"
)

type Key struct {
	Index       int    `json:"index"`
	Fingerprint string `json:"fingerprint"`
	Mask        string `json:"mask"`
	Alias       string `json:"alias"`
	Version     int64  `json:"version"`
}
type Keys struct {
	Items    []Key  `json:"items"`
	Revision string `json:"revision"`
}

func (s *Service) ListKeys(ctx context.Context, _ Empty) (Keys, error) {
	client, err := s.Client(ctx)
	if err != nil {
		return Keys{}, err
	}
	keys, err := client.ClientAPIKeys(ctx)
	if err != nil {
		return Keys{}, err
	}
	aliases, err := s.Repo.ListClientKeyAliases(ctx, "default")
	if err != nil {
		return Keys{}, err
	}
	result := Keys{Items: []Key{}, Revision: s.revision(keys)}
	for index, key := range keys {
		fingerprint, err := s.Repo.UsageClientKeyFingerprint(strings.TrimSpace(key))
		if err != nil {
			return Keys{}, err
		}
		alias := aliases[fingerprint]
		result.Items = append(result.Items, Key{index, fingerprint, security.MaskSecret(key), safeLabel(alias.Alias), alias.Version})
	}
	return result, nil
}
func (s *Service) CreateKey(ctx context.Context, secret, revision string) (int, error) {
	secret = strings.TrimSpace(secret)
	if len(secret) == 0 || len(secret) > 8192 {
		return 0, errors.New("secret_required")
	}
	release, err := s.lock(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	client, err := s.Client(ctx)
	if err != nil {
		return 0, err
	}
	keys, err := client.ClientAPIKeys(ctx)
	if err != nil {
		return 0, err
	}
	if err = s.checkRevision(keys, revision); err != nil {
		return 0, err
	}
	for _, key := range keys {
		if key == secret {
			return 0, &capability.RefusedError{Err: errors.New("resource_conflict"), Detail: "this client key already exists"}
		}
	}
	if err = client.UpdateClientAPIKeys(ctx, append(keys, secret)); err != nil {
		return 0, ConfigWriteOutcome(err)
	}
	return len(keys), nil
}

// KeepGatewayClosed returns the list to store after a deletion. CPA ignores blank entries and serves
// everybody once no other key is left, so such a list is replaced by one random key that no client
// has, also returned by itself.
func KeepGatewayClosed(keys []string) (kept []string, placeholder string) {
	if slices.ContainsFunc(keys, func(key string) bool { return strings.TrimSpace(key) != "" }) {
		return keys, ""
	}
	placeholder = randomKey("sk-cpa-closed-")
	return []string{placeholder}, placeholder
}

// NewClientKey returns a key for a client that nobody has yet.
func NewClientKey() string { return randomKey("sk-cpa-") }

func randomKey(prefix string) string {
	random := make([]byte, 16)
	_, _ = rand.Read(random) // never fails: crypto/rand ends the process instead
	return prefix + hex.EncodeToString(random)
}

// NamePlaceholder names the key KeepGatewayClosed added, and does nothing without one. Call it
// before the outcome of the write is checked, because CPA may hold the key although its answer was
// lost. A name that cannot be stored in time is only logged, so that it never stops a deletion.
func (s *Service) NamePlaceholder(ctx context.Context, placeholder string) {
	if placeholder == "" {
		return
	}
	fingerprint, err := s.Repo.UsageClientKeyFingerprint(placeholder)
	if err == nil {
		err = s.nameKey(ctx, fingerprint, "Keeps the gateway closed")
	}
	if err != nil {
		slog.Warn("the key that keeps CPA closed has no name", "error", err)
	}
}

// nameKey names a key that has no name yet.
func (s *Service) nameKey(ctx context.Context, fingerprint, name string) error {
	// Database maintenance can hold a write back for minutes.
	nameCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := s.Repo.SetClientKeyAlias(nameCtx, "default", fingerprint, name, 0)
	return err
}

func (s *Service) DeleteKey(ctx context.Context, index int, fingerprint, revision string) error {
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	client, err := s.Client(ctx)
	if err != nil {
		return err
	}
	keys, err := client.ClientAPIKeys(ctx)
	if err != nil {
		return err
	}
	if index < 0 || index >= len(keys) {
		return errors.New("resource_missing")
	}
	if err = s.checkRevision(keys, revision); err != nil {
		return err
	}
	if fingerprint != "" {
		actual, err := s.Repo.UsageClientKeyFingerprint(strings.TrimSpace(keys[index]))
		if err != nil {
			return err
		}
		if actual != fingerprint {
			return errors.New("resource_conflict")
		}
	}
	kept, placeholder := KeepGatewayClosed(append(keys[:index:index], keys[index+1:]...))
	s.NamePlaceholder(ctx, placeholder)
	if err = client.UpdateClientAPIKeys(ctx, kept); err != nil {
		return ConfigWriteOutcome(err)
	}
	return nil
}

type KeyTarget struct {
	Index       int    `json:"index"`
	Fingerprint string `json:"fingerprint"`
}
