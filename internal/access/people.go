package access

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrPersonDisabled = errors.New("the person is disabled")
	ErrPersonNotFound = errors.New("the person is not known")
	ErrNoRole         = errors.New("no role matches the person's groups")
	ErrCallerInvalid  = errors.New("not the fingerprint of a key")
	ErrCallerOwned    = errors.New("the key already belongs to somebody")
	// ErrStore goes with the reason why a person could not be stored.
	ErrStore = errors.New("the person could not be stored")
)

const (
	callerPrefix = "hmac:"
	// noCaller is a fingerprint that no usage record can have.
	noCaller = "hmac:none"
	// maxCallerKeys stays below the number of values a usage filter takes.
	maxCallerKeys = 200
)

// Caller is a CPA key or a gateway caller that belongs to a person, named by its fingerprint in
// the usage records.
type Caller struct {
	Key     string `json:"key"`
	SinceMS int64  `json:"since_ms"`
	// IsGateway marks the name that the Claude apps gateway sends for the person, which is no key.
	IsGateway bool `json:"gateway,omitempty"`
}

func isCallerKey(key string) bool {
	return strings.HasPrefix(key, callerPrefix) && key != callerPrefix && key != noCaller
}

// Person is somebody who signed in with a company account.
type Person struct {
	ID           string `json:"id"`
	Issuer       string `json:"issuer"`
	Subject      string `json:"subject"`
	Email        string `json:"email,omitempty"`
	Name         string `json:"name,omitempty"`
	Role         Role   `json:"role,omitempty"` // empty: the last sign-in matched no role
	IsDisabled   bool   `json:"is_disabled,omitempty"`
	LastSignInMS int64  `json:"last_sign_in_ms"`
	SessionsFrom int64  `json:"sessions_from"` // Unix milliseconds; an older session does not count
	// Settings are the ones that gave the role, as auth.Company.Settings names them.
	Settings string `json:"settings,omitempty"`
	// Callers are the person's keys and gateway callers, oldest first. Whether a key still works
	// is for CPA to say.
	Callers []Caller `json:"callers,omitempty"`
}

// CallerKeys is safe to filter usage by: without one valid key it names one that no record can
// have, because an empty filter would match everybody. It gives the newest 200, because a usage
// filter refuses more than 256. The gateway callers come last, so that only keys fall out.
func (p Person) CallerKeys() []string {
	keys, gateway := []string{}, []string{}
	for _, caller := range p.Callers {
		switch {
		case !isCallerKey(caller.Key):
		case caller.IsGateway:
			gateway = append(gateway, caller.Key)
		default:
			keys = append(keys, caller.Key)
		}
	}
	keys = append(keys, gateway...)
	if len(keys) == 0 {
		return []string{noCaller}
	}
	return keys[max(0, len(keys)-maxCallerKeys):]
}

// KeyCallers are the callers that are keys.
func (p Person) KeyCallers() []Caller {
	return slices.DeleteFunc(slices.Clone(p.Callers), func(caller Caller) bool { return caller.IsGateway })
}

// HasCaller says whether a key is one of the person's, working or not.
func (p Person) HasCaller(key string) bool {
	return slices.ContainsFunc(p.Callers, func(caller Caller) bool { return caller.Key == key })
}

type PersonStore interface {
	ListPeople(ctx context.Context) ([]Person, error)
	PutPerson(ctx context.Context, person Person) error
	DeletePerson(ctx context.Context, id string) error
}

// PersonID is stable for one account at one provider. Neither the email nor the name can be
// used, because both can change or move to somebody else.
func PersonID(issuer, subject string) string {
	sum := sha256.Sum256([]byte(issuer + "\x00" + subject))
	return hex.EncodeToString(sum[:])[:32]
}

// People holds everybody in memory, because each request asks for its actor.
type People struct {
	store PersonStore
	now   func() time.Time
	// writers is held across the write to the store, which can wait for the database's only
	// write connection. Readers load byID instead: the map behind it is replaced, never changed.
	writers sync.Mutex
	byID    atomic.Pointer[map[string]Person]
}

func NewPeople(ctx context.Context, store PersonStore) (*People, error) {
	stored, err := store.ListPeople(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]Person, len(stored))
	for _, person := range stored {
		byID[person.ID] = person
	}
	people := &People{store: store, now: time.Now}
	people.byID.Store(&byID)
	return people, nil
}

// SignIn records what the provider said about a person. The issuer and the subject identify
// them; the email, the name and the role replace what was stored. Somebody with a role also gets
// gatewayCaller, unless it is empty or has an owner. admit, unless it is nil, sees them
// before any of it counts, and its error stops the sign-in.
func (p *People) SignIn(ctx context.Context, person Person, gatewayCaller string, admit func(Person) error) (Person, error) {
	p.writers.Lock()
	defer p.writers.Unlock()
	now := p.now().UnixMilli()
	person.ID = PersonID(person.Issuer, person.Subject)
	person.IsDisabled = false
	person.LastSignInMS = now
	person.SessionsFrom = now
	person.Callers = nil
	known, isKnown := (*p.byID.Load())[person.ID]
	if isKnown {
		if known.IsDisabled {
			return Person{}, ErrPersonDisabled
		}
		person.Callers = known.Callers
		if person.Settings == known.Settings {
			person.SessionsFrom = known.SessionsFrom
		}
	}
	if person.Role == "" {
		if !isKnown {
			return Person{}, ErrNoRole
		}
		person.LastSignInMS = known.LastSignInMS
		person.SessionsFrom = now + 1
	} else {
		person.Callers = p.withGatewayCaller(person, gatewayCaller)
		if admit != nil {
			if err := admit(person); err != nil {
				return Person{}, err
			}
		}
	}
	if err := p.put(ctx, person); err != nil {
		return Person{}, err
	}
	if person.Role == "" {
		return Person{}, ErrNoRole
	}
	return person, nil
}

// withGatewayCaller adds a caller that nobody has. It leaves one that the person has as it is: a
// key marked as a gateway caller would not be revoked with the others, and people can sometimes
// set their own email at the provider.
func (p *People) withGatewayCaller(person Person, key string) []Caller {
	if _, isOwned := p.OwnerOf(key); isOwned || !isCallerKey(key) {
		return person.Callers
	}
	// A reader can hold the stored list, so it is copied and never appended to.
	return append(slices.Clone(person.Callers), Caller{Key: key, SinceMS: person.LastSignInMS, IsGateway: true})
}

// Actor returns the person behind a session, unless something ended that session or the role came
// from other settings than the current ones.
func (p *People) Actor(id string, startedAt int64, settings string) (Actor, bool) {
	if p == nil {
		return Actor{}, false
	}
	person, ok := (*p.byID.Load())[id]
	if !ok || person.IsDisabled || person.Role == "" || startedAt < person.SessionsFrom || person.Settings != settings {
		return Actor{}, false
	}
	return Actor{Kind: KindPerson, ID: person.ID, Role: person.Role, Name: person.Name}, true
}

// List returns everybody by name, then by ID.
func (p *People) List() []Person {
	return slices.SortedFunc(maps.Values(*p.byID.Load()), func(a, b Person) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
}

func (p *People) Person(id string) (Person, bool) {
	person, ok := (*p.byID.Load())[id]
	return person, ok
}

// OwnerOf returns the person a key belongs to.
func (p *People) OwnerOf(key string) (Person, bool) {
	for _, person := range *p.byID.Load() {
		if person.HasCaller(key) {
			return person, true
		}
	}
	return Person{}, false
}

// active returns somebody who can get a caller.
func (p *People) active(id string) (Person, error) {
	person, ok := p.Person(id)
	switch {
	case !ok:
		return Person{}, ErrPersonNotFound
	case person.IsDisabled:
		return Person{}, ErrPersonDisabled
	case person.Role == "":
		return Person{}, ErrNoRole
	}
	return person, nil
}

// AddCaller gives a key to a person. It refuses somebody who is disabled or has no role, and a key
// that has an owner.
func (p *People) AddCaller(ctx context.Context, id, key string) error {
	if !isCallerKey(key) {
		return ErrCallerInvalid
	}
	p.writers.Lock()
	defer p.writers.Unlock()
	person, err := p.active(id)
	if err != nil {
		return err
	}
	if _, isOwned := p.OwnerOf(key); isOwned {
		return ErrCallerOwned
	}
	// A reader can hold the stored list, so it is copied and never appended to.
	person.Callers = append(slices.Clone(person.Callers), Caller{Key: key, SinceMS: p.now().UnixMilli()})
	return p.put(ctx, person)
}

// LinkGateway gives a gateway caller to a person, and takes it from somebody else only in a move.
// When a move fails halfway, nobody holds the caller, and the same call again completes it.
func (p *People) LinkGateway(ctx context.Context, id, caller string, isMove bool) error {
	if !isCallerKey(caller) {
		return ErrCallerInvalid
	}
	p.writers.Lock()
	defer p.writers.Unlock()
	person, err := p.active(id)
	if err != nil {
		return err
	}
	// Readers can hold the stored lists, so they are copied and never changed.
	person.Callers = slices.Clone(person.Callers)
	if at := slices.IndexFunc(person.Callers, func(held Caller) bool { return held.Key == caller }); at >= 0 {
		if person.Callers[at].IsGateway {
			return nil
		}
		// A version that does not know the mark drops it when it writes a person.
		person.Callers[at].IsGateway = true
		return p.put(ctx, person)
	}
	if owner, isOwned := p.OwnerOf(caller); isOwned {
		if !isMove {
			return ErrCallerOwned
		}
		// The earlier owner goes first, so that two people never hold one caller.
		if err := p.put(ctx, owner.without(caller)); err != nil {
			return err
		}
	}
	person.Callers = append(person.Callers, Caller{Key: caller, SinceMS: p.now().UnixMilli(), IsGateway: true})
	return p.put(ctx, person)
}

func (p Person) without(key string) Person {
	p.Callers = slices.DeleteFunc(slices.Clone(p.Callers), func(caller Caller) bool { return caller.Key == key })
	return p
}

// RemoveCaller leaves a key without an owner. It does nothing for a key that has none, and refuses
// a gateway caller, which only LinkGateway moves.
func (p *People) RemoveCaller(ctx context.Context, key string) error {
	p.writers.Lock()
	defer p.writers.Unlock()
	person, ok := p.OwnerOf(key)
	if !ok {
		return nil
	}
	if !slices.ContainsFunc(person.KeyCallers(), func(caller Caller) bool { return caller.Key == key }) {
		return ErrCallerInvalid
	}
	return p.put(ctx, person.without(key))
}

func (p *People) SetDisabled(ctx context.Context, id string, isDisabled bool) (Person, error) {
	p.writers.Lock()
	defer p.writers.Unlock()
	person, ok := (*p.byID.Load())[id]
	if !ok {
		return Person{}, ErrPersonNotFound
	}
	if person.IsDisabled == isDisabled {
		return person, nil
	}
	person.IsDisabled = isDisabled
	if isDisabled {
		person.SessionsFrom = p.now().UnixMilli() + 1
	}
	if err := p.put(ctx, person); err != nil {
		return Person{}, err
	}
	return person, nil
}

// EndSessions signs a person out everywhere. An unknown person has no session to end.
func (p *People) EndSessions(ctx context.Context, id string) error {
	p.writers.Lock()
	defer p.writers.Unlock()
	person, ok := (*p.byID.Load())[id]
	if !ok {
		return nil
	}
	person.SessionsFrom = p.now().UnixMilli() + 1
	return p.put(ctx, person)
}

func (p *People) Delete(ctx context.Context, id string) error {
	p.writers.Lock()
	defer p.writers.Unlock()
	if err := p.store.DeletePerson(ctx, id); err != nil {
		return err
	}
	byID := maps.Clone(*p.byID.Load())
	delete(byID, id)
	p.byID.Store(&byID)
	return nil
}

// put writes to the store first, so that memory never holds what a restart would lose.
func (p *People) put(ctx context.Context, person Person) error {
	if err := p.store.PutPerson(ctx, person); err != nil {
		return fmt.Errorf("%w: %w", ErrStore, err)
	}
	byID := maps.Clone(*p.byID.Load())
	byID[person.ID] = person
	p.byID.Store(&byID)
	return nil
}
