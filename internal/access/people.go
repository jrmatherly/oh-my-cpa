package access

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrPersonDisabled = errors.New("the person is disabled")
	ErrPersonNotFound = errors.New("the person is not known")
	ErrNoRole         = errors.New("no role matches the person's groups")
)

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
// them; the email, the name and the role replace what was stored. admit, unless it is nil, sees
// somebody with a role before that role counts, and its error stops the sign-in.
func (p *People) SignIn(ctx context.Context, person Person, admit func(Person) error) (Person, error) {
	p.writers.Lock()
	defer p.writers.Unlock()
	now := p.now().UnixMilli()
	person.ID = PersonID(person.Issuer, person.Subject)
	person.IsDisabled = false
	person.LastSignInMS = now
	person.SessionsFrom = now
	known, isKnown := (*p.byID.Load())[person.ID]
	if isKnown {
		if known.IsDisabled {
			return Person{}, ErrPersonDisabled
		}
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
	} else if admit != nil {
		if err := admit(person); err != nil {
			return Person{}, err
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
		return err
	}
	byID := maps.Clone(*p.byID.Load())
	byID[person.ID] = person
	p.byID.Store(&byID)
	return nil
}
