package operations

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/cpa/management"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
	"github.com/oh-my-cpa/oh-my-cpa/internal/security"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

// MaxOwnKeys is how many working keys stop a person from creating another. An Admin can assign more.
const MaxOwnKeys = 10

var (
	ErrOwnKeyLimit   = errors.New("the person has as many working keys as allowed")
	ErrOwnKeyMissing = errors.New("the person has no such key")
	// ErrKeysUnread goes with the reason why CPA's list could not be read.
	ErrKeysUnread = errors.New("the keys of CPA could not be read")
)

// OwnKey is a working key of a person. Whether a key works is for CPA's list to say.
type OwnKey struct {
	ID      string `json:"id"` // the fingerprint in the usage records
	Name    string `json:"name"`
	Mask    string `json:"mask"`
	SinceMS int64  `json:"since_ms"` // when it was created or assigned
}

// callerKeyID names a key as the usage records do. Unlike UsageClientKeyFingerprint it also hashes
// a text that looks like a fingerprint, so such a client key cannot pass for somebody's own.
func (s *Service) callerKeyID(key string) (string, error) {
	return security.Fingerprint(s.Cipher, repository.UsageClientKeyPurpose, key)
}

// GatewayCallerID names an email, or `subject:` and a subject, as the usage records name its
// requests through the Claude apps gateway. It is empty for an empty identity.
func (s *Service) GatewayCallerID(identity string) (string, error) {
	return usage.GatewayCallerFingerprint(s.Cipher, usage.GatewayCallerName(identity))
}

// keysByID maps the usage fingerprints of CPA's keys to the keys.
func (s *Service) keysByID(keys []string) (map[string]string, error) {
	byID := make(map[string]string, len(keys))
	for _, key := range keys {
		id, err := s.callerKeyID(key)
		if err != nil {
			return nil, err
		}
		byID[id] = key
	}
	return byID, nil
}

func workingCallers(person access.Person, byID map[string]string) []access.Caller {
	return slices.DeleteFunc(slices.Clone(person.Callers), func(caller access.Caller) bool {
		_, works := byID[caller.Key]
		return !works
	})
}

// OwnKeys lists the person's working keys, the oldest first. It reads the list in memory when there
// is one, so that an open page does not ask CPA each time.
func (s *Service) OwnKeys(ctx context.Context, person access.Person) ([]OwnKey, error) {
	byID, err := s.readKeysByID(ctx)
	if err != nil {
		return nil, err
	}
	return s.ownKeysAmong(ctx, person, byID), nil
}

// KeysOfPeople lists the working keys of everybody given, by the person's ID. It does not ask CPA
// when none of them ever had a key.
func (s *Service) KeysOfPeople(ctx context.Context, people []access.Person) (map[string][]OwnKey, error) {
	result := make(map[string][]OwnKey, len(people))
	var byID map[string]string
	for _, person := range people {
		if len(person.KeyCallers()) == 0 {
			result[person.ID] = []OwnKey{}
			continue
		}
		if byID == nil {
			var err error
			if byID, err = s.readKeysByID(ctx); err != nil {
				return nil, err
			}
		}
		result[person.ID] = s.ownKeysAmong(ctx, person, byID)
	}
	return result, nil
}

func (s *Service) readKeysByID(ctx context.Context) (map[string]string, error) {
	client, err := s.Client(ctx)
	if err != nil {
		return nil, err
	}
	read := func(ctx context.Context, client *management.Client) ([]string, error) {
		return client.ClientAPIKeys(ctx)
	}
	if s.ClientAPIKeys != nil {
		read = s.ClientAPIKeys
	}
	keys, err := read(ctx, client)
	if err != nil {
		return nil, err
	}
	return s.keysByID(keys)
}

func (s *Service) ownKeysAmong(ctx context.Context, person access.Person, byID map[string]string) []OwnKey {
	callers := workingCallers(person, byID)
	ids := make([]string, 0, len(callers))
	for _, caller := range callers {
		ids = append(ids, caller.Key)
	}
	names, err := s.Repo.ClientKeyAliasesFor(ctx, "default", ids)
	if err != nil {
		// A name is only a label, and a working key must not be hidden for the lack of one.
		slog.Warn("the names of client keys could not be read", "error", err)
	}
	keys := make([]OwnKey, 0, len(callers))
	for _, caller := range callers {
		keys = append(keys, OwnKey{ID: caller.Key, Name: names[caller.Key], Mask: security.MaskSecret(byID[caller.Key]), SinceMS: caller.SinceMS})
	}
	return keys
}

// ownKeyWrite is one hold of the write gate. ctx outlives the request, so that a closed browser
// ends nothing halfway.
type ownKeyWrite struct {
	*Service
	ctx    context.Context
	client *management.Client
	end    func()
}

func (s *Service) beginOwnKeyWrite(ctx context.Context) (ownKeyWrite, error) {
	release, err := s.lock(ctx)
	if err != nil {
		return ownKeyWrite{}, err
	}
	// The lock first writes everybody's waiting changes, so the reason is set only after it.
	detached := management.WithBackupReason(context.WithoutCancel(ctx), management.BackupReasonOwnKeys)
	writeCtx, cancel := context.WithTimeout(management.WithFreshConfig(detached), 30*time.Second)
	end := func() {
		cancel()
		release()
	}
	client, err := s.Client(writeCtx)
	if err != nil {
		end()
		return ownKeyWrite{}, err
	}
	return ownKeyWrite{Service: s, ctx: writeCtx, client: client, end: end}, nil
}

// revoke takes the keys with these fingerprints out of CPA, and says how many there were.
func (w ownKeyWrite) revoke(ids ...string) (int, error) {
	keys, err := w.client.ClientAPIKeys(w.ctx)
	if err != nil {
		return 0, err
	}
	kept := make([]string, 0, len(keys))
	for _, key := range keys {
		id, err := w.callerKeyID(key)
		if err != nil {
			return 0, err
		}
		if !slices.Contains(ids, id) {
			kept = append(kept, key)
		}
	}
	count := len(keys) - len(kept)
	if count == 0 {
		return 0, nil
	}
	kept, placeholder := KeepGatewayClosed(kept)
	w.NamePlaceholder(w.ctx, placeholder)
	return count, w.client.UpdateClientAPIKeys(w.ctx, kept)
}

// CreateOwnKey gives the person a new key. The owner is recorded before CPA gets the key, so that
// no key works without one. If the key does not reach the person, it is taken out again; if that
// fails too, it stays theirs, and they can revoke it.
func (s *Service) CreateOwnKey(ctx context.Context, people *access.People, personID, name, secret string) (OwnKey, error) {
	name, err := repository.NormalizeClientKeyAlias(name)
	if err != nil {
		return OwnKey{}, err
	}
	if name == "" {
		return OwnKey{}, repository.ErrClientKeyAliasInvalid
	}
	id, err := s.callerKeyID(secret)
	if err != nil {
		return OwnKey{}, err
	}
	write, err := s.beginOwnKeyWrite(ctx)
	if err != nil {
		return OwnKey{}, err
	}
	defer write.end()
	keys, err := write.client.ClientAPIKeys(write.ctx)
	if err != nil {
		return OwnKey{}, err
	}
	byID, err := s.keysByID(keys)
	if err != nil {
		return OwnKey{}, err
	}
	if person, _ := people.Person(personID); len(workingCallers(person, byID)) >= MaxOwnKeys {
		return OwnKey{}, ErrOwnKeyLimit
	}
	if err := people.AddCaller(write.ctx, personID, id); err != nil {
		return OwnKey{}, err
	}
	err = write.client.UpdateClientAPIKeys(write.ctx, append(keys, secret))
	if err == nil {
		err = ctx.Err() // nobody is left to read the key
	}
	if err != nil {
		if _, undoErr := write.revoke(id); undoErr != nil {
			slog.Warn("a key that did not reach its owner could not be taken out", "error", undoErr)
			_ = s.nameKey(write.ctx, id, name) // so that the person recognizes it on their page
		} else if undoErr := people.RemoveCaller(write.ctx, id); undoErr != nil {
			slog.Warn("a key that was never handed out still has an owner", "error", undoErr)
		}
		return OwnKey{}, err
	}
	person, _ := people.Person(personID)
	key := OwnKey{ID: id, Name: name, Mask: security.MaskSecret(secret)}
	for _, caller := range person.Callers {
		if caller.Key == id {
			key.SinceMS = caller.SinceMS
		}
	}
	if err := s.nameKey(write.ctx, id, name); err != nil {
		slog.Warn("a new key has no name", "error", err)
		key.Name = ""
	}
	return key, nil
}

// RevokeOwnKey ends a key of the person. The key stays in their list of callers, because its past
// usage is still theirs.
func (s *Service) RevokeOwnKey(ctx context.Context, people *access.People, personID, keyID string) error {
	write, err := s.beginOwnKeyWrite(ctx)
	if err != nil {
		return err
	}
	defer write.end()
	person, _ := people.Person(personID)
	if !person.HasCaller(keyID) {
		return ErrOwnKeyMissing
	}
	count, err := write.revoke(keyID)
	if err == nil && count == 0 {
		return ErrOwnKeyMissing
	}
	return err
}

// RevokeKeysOf ends every key of a person and says how many worked. It does nothing, and does not
// ask CPA, for somebody unknown or without keys. Disable the person first: a creation that is under
// way has then either recorded its owner, or will be refused.
func (s *Service) RevokeKeysOf(ctx context.Context, people *access.People, personID string) (int, error) {
	if person, _ := people.Person(personID); len(person.KeyCallers()) == 0 {
		return 0, nil
	}
	write, err := s.beginOwnKeyWrite(ctx)
	if err != nil {
		return 0, err
	}
	defer write.end()
	person, _ := people.Person(personID)
	ids := make([]string, 0, len(person.Callers))
	for _, caller := range person.Callers {
		ids = append(ids, caller.Key)
	}
	return write.revoke(ids...)
}

// AssignKey gives a working key without an owner to a person. The key's past usage becomes theirs.
func (s *Service) AssignKey(ctx context.Context, people *access.People, keyID, personID string) error {
	client, err := s.Client(ctx)
	if err != nil {
		return err
	}
	keys, err := client.ClientAPIKeys(management.WithFreshConfig(ctx))
	if err != nil {
		return errors.Join(ErrKeysUnread, err)
	}
	byID, err := s.keysByID(keys)
	if err != nil {
		return err
	}
	if _, works := byID[keyID]; !works {
		return ErrOwnKeyMissing
	}
	return people.AddCaller(ctx, personID, keyID)
}
