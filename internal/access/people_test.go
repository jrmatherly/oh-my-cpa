package access

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"
)

type memoryStore struct {
	people map[string]Person
	err    error
	// refuses is somebody who cannot be stored.
	refuses string
	// entered and release hold a write open when they are set.
	entered, release chan struct{}
}

func (s *memoryStore) ListPeople(context.Context) ([]Person, error) {
	return slices.Collect(maps.Values(s.people)), s.err
}

func (s *memoryStore) PutPerson(_ context.Context, person Person) error {
	if s.entered != nil {
		close(s.entered)
		<-s.release
	}
	if s.err != nil {
		return s.err
	}
	if s.refuses == person.ID {
		return errors.New("disk full")
	}
	s.people[person.ID] = person
	return nil
}

func (s *memoryStore) DeletePerson(_ context.Context, id string) error {
	if s.err != nil {
		return s.err
	}
	delete(s.people, id)
	return nil
}

type peopleFixture struct {
	*People
	t     *testing.T
	store *memoryStore
	clock time.Time
}

func newPeopleFixture(t *testing.T) *peopleFixture {
	t.Helper()
	fixture := &peopleFixture{t: t, store: &memoryStore{people: map[string]Person{}}, clock: time.UnixMilli(1_800_000_000_000)}
	people, err := NewPeople(context.Background(), fixture.store)
	if err != nil {
		t.Fatal(err)
	}
	people.now = func() time.Time { return fixture.clock }
	fixture.People = people
	return fixture
}

// signIn returns the start of the session that the sign-in opens, a second after the last step.
func (f *peopleFixture) signIn(person Person) (Person, int64) {
	f.t.Helper()
	f.clock = f.clock.Add(time.Second)
	stored, err := f.SignIn(context.Background(), person, "", nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return stored, f.clock.UnixMilli()
}

func (f *peopleFixture) wantSession(id string, startedAt int64, want bool) {
	f.t.Helper()
	if _, ok := f.Actor(id, startedAt, ""); ok != want {
		f.t.Fatalf("session counts: %t, want %t", ok, want)
	}
}

func TestPeople(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ana := Person{Issuer: "https://id.example", Subject: "1", Email: "ana@example.test", Name: "Ana", Role: RoleOperator}
	withoutRole := ana
	withoutRole.Role = ""

	t.Run("a sign-in stores the person and names the actor", func(t *testing.T) {
		people := newPeopleFixture(t)
		stored, startedAt := people.signIn(ana)
		if stored.ID != PersonID(ana.Issuer, ana.Subject) || len(stored.ID) != 32 || stored.LastSignInMS != startedAt || !reflect.DeepEqual(people.store.people[stored.ID], stored) {
			t.Fatalf("stored %+v, returned %+v", people.store.people, stored)
		}
		if actor, ok := people.Actor(stored.ID, startedAt, ""); !ok || actor != (Actor{Kind: KindPerson, ID: stored.ID, Role: RoleOperator, Name: "Ana"}) {
			t.Fatalf("actor %+v, %t", actor, ok)
		}
		reloaded, err := NewPeople(ctx, people.store)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := reloaded.Actor(stored.ID, startedAt, ""); !ok {
			t.Fatal("a restart ended the session")
		}
	})

	t.Run("the issuer and the subject decide who it is", func(t *testing.T) {
		people := newPeopleFixture(t)
		first, _ := people.signIn(ana)
		changed := ana
		changed.Email, changed.Role = "ana.b@example.test", RoleAuditor
		again, _ := people.signIn(changed)
		if again.ID != first.ID || again.Email != changed.Email || again.Role != RoleAuditor || len(people.List()) != 1 {
			t.Fatalf("second sign-in: %+v of %+v", again, people.List())
		}
		elsewhere := ana
		elsewhere.Issuer = "https://other.example"
		people.signIn(elsewhere)
		if len(people.List()) != 2 {
			t.Fatalf("the same subject at another issuer: %+v", people.List())
		}
	})

	t.Run("a disabled person stays out", func(t *testing.T) {
		people := newPeopleFixture(t)
		stored, startedAt := people.signIn(ana)
		if _, err := people.SetDisabled(ctx, stored.ID, true); err != nil {
			t.Fatal(err)
		}
		if _, err := people.SignIn(ctx, ana, "", nil); !errors.Is(err, ErrPersonDisabled) {
			t.Fatalf("sign-in: %v", err)
		}
		if !people.List()[0].IsDisabled {
			t.Fatal("the sign-in enabled the person")
		}
		people.wantSession(stored.ID, startedAt, false)
	})

	t.Run("a sign-in without a role", func(t *testing.T) {
		people := newPeopleFixture(t)
		if _, err := people.SignIn(ctx, withoutRole, "", nil); !errors.Is(err, ErrNoRole) || len(people.store.people) != 0 {
			t.Fatalf("unknown person: %v, stored %+v", err, people.store.people)
		}
		stored, startedAt := people.signIn(ana)
		if _, err := people.SignIn(ctx, withoutRole, "", nil); !errors.Is(err, ErrNoRole) || people.store.people[stored.ID].Role != "" {
			t.Fatalf("known person: %v, stored %+v", err, people.store.people)
		}
		people.wantSession(stored.ID, startedAt, false)
	})

	t.Run("disabling and deleting can be repeated", func(t *testing.T) {
		people := newPeopleFixture(t)
		stored, _ := people.signIn(ana)
		once, err := people.SetDisabled(ctx, stored.ID, true)
		if err != nil {
			t.Fatal(err)
		}
		people.clock = people.clock.Add(time.Minute)
		if twice, err := people.SetDisabled(ctx, stored.ID, true); err != nil || !reflect.DeepEqual(twice, once) {
			t.Fatalf("disabled twice: %+v, %v; want %+v", twice, err, once)
		}
		for range 2 {
			if err := people.Delete(ctx, stored.ID); err != nil || len(people.List()) != 0 {
				t.Fatalf("delete: %v, left %+v", err, people.List())
			}
		}
		if _, err := people.SetDisabled(ctx, stored.ID, true); !errors.Is(err, ErrPersonNotFound) {
			t.Fatalf("disabling an unknown person: %v", err)
		}
	})

	// Whatever ended a session, coming back does not revive it.
	for name, endAndReturn := range map[string]func(*testing.T, *peopleFixture, string){
		"disabled and enabled": func(t *testing.T, people *peopleFixture, id string) {
			for _, isDisabled := range []bool{true, false} {
				if _, err := people.SetDisabled(ctx, id, isDisabled); err != nil {
					t.Fatal(err)
				}
			}
		},
		"deleted": func(t *testing.T, people *peopleFixture, id string) {
			if err := people.Delete(ctx, id); err != nil {
				t.Fatal(err)
			}
		},
		"without a role": func(t *testing.T, people *peopleFixture, _ string) {
			if _, err := people.SignIn(ctx, withoutRole, "", nil); !errors.Is(err, ErrNoRole) {
				t.Fatal(err)
			}
		},
	} {
		t.Run("an old session stays ended: "+name, func(t *testing.T) {
			people := newPeopleFixture(t)
			stored, before := people.signIn(ana)
			endAndReturn(t, people, stored.ID)
			people.wantSession(stored.ID, before, false)
			_, after := people.signIn(ana)
			people.wantSession(stored.ID, before, false)
			people.wantSession(stored.ID, after, true)
		})
	}

	t.Run("a failed write changes nothing", func(t *testing.T) {
		people := newPeopleFixture(t)
		stored, startedAt := people.signIn(ana)
		people.store.err = errors.New("disk full")
		promoted := ana
		promoted.Role = RoleAdmin
		_, signInErr := people.SignIn(ctx, promoted, "", nil)
		_, disableErr := people.SetDisabled(ctx, stored.ID, true)
		for _, err := range []error{signInErr, disableErr, people.Delete(ctx, stored.ID)} {
			if !errors.Is(err, people.store.err) {
				t.Fatalf("error %v", err)
			}
		}
		if actor, ok := people.Actor(stored.ID, startedAt, ""); !ok || actor.Role != RoleOperator {
			t.Fatalf("memory moved ahead of the store: %+v, %t", actor, ok)
		}
	})

	t.Run("a person without a name is named by the ID alone", func(t *testing.T) {
		people := newPeopleFixture(t)
		nameless := ana
		nameless.Name = ""
		stored, startedAt := people.signIn(nameless)
		if actor, _ := people.Actor(stored.ID, startedAt, ""); actor.ID != stored.ID || actor.Name != "" {
			t.Fatalf("actor %+v", actor)
		}
	})

	t.Run("a slow write holds up nobody else", func(t *testing.T) {
		people := newPeopleFixture(t)
		stored, startedAt := people.signIn(ana)
		people.store.entered, people.store.release = make(chan struct{}), make(chan struct{})
		done := make(chan error)
		go func() {
			_, err := people.SignIn(ctx, Person{Issuer: ana.Issuer, Subject: "2", Role: RoleAuditor}, "", nil)
			done <- err
		}()
		<-people.store.entered
		people.wantSession(stored.ID, startedAt, true)
		close(people.store.release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestCallers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ana := Person{Issuer: "https://id.example", Subject: "1", Name: "Ana", Role: RoleUser}
	ben := Person{Issuer: "https://id.example", Subject: "2", Name: "Ben", Role: RoleUser}
	nobody := []string{"hmac:none"}

	t.Run("a person without a valid key matches no record", func(t *testing.T) {
		for _, callers := range [][]Caller{nil, {}, {{Key: " "}}, {{Key: ""}, {Key: "hmac:none"}, {Key: "unknown"}}} {
			if keys := (Person{Callers: callers}).CallerKeys(); !slices.Equal(keys, nobody) {
				t.Errorf("%v gave %q", callers, keys)
			}
		}
	})

	t.Run("a sign-in keeps the keys", func(t *testing.T) {
		people := newPeopleFixture(t)
		stored, _ := people.signIn(ana)
		if err := people.AddCaller(ctx, stored.ID, "hmac:a"); err != nil {
			t.Fatal(err)
		}
		want := []Caller{{Key: "hmac:a", SinceMS: people.clock.UnixMilli()}}
		changed := ana
		changed.Name, changed.Role, changed.Settings = "Ana B", RoleAuditor, "other"
		again, _ := people.signIn(changed)
		withoutRole := ana
		withoutRole.Role = ""
		if _, err := people.SignIn(ctx, withoutRole, "", nil); !errors.Is(err, ErrNoRole) {
			t.Fatal(err)
		}
		after, _ := people.Person(stored.ID)
		if !reflect.DeepEqual(again.Callers, want) || !reflect.DeepEqual(after.Callers, want) || after.Role != "" {
			t.Fatalf("after a sign-in %+v, after one without a role %+v; want %+v", again.Callers, after, want)
		}
		if !reflect.DeepEqual(people.store.people[stored.ID].Callers, want) {
			t.Fatal("the store lost the keys")
		}
	})

	t.Run("who can get a key", func(t *testing.T) {
		people := newPeopleFixture(t)
		first, _ := people.signIn(ana)
		second, _ := people.signIn(ben)
		if err := people.AddCaller(ctx, "unknown", "hmac:a"); !errors.Is(err, ErrPersonNotFound) {
			t.Errorf("unknown person: %v", err)
		}
		for _, key := range []string{"", "unknown", "[redacted]", "hmac:none", "hmac:", "sk-raw"} {
			if err := people.AddCaller(ctx, first.ID, key); !errors.Is(err, ErrCallerInvalid) {
				t.Errorf("key %q: %v", key, err)
			}
		}
		if err := people.AddCaller(ctx, first.ID, "hmac:a"); err != nil {
			t.Fatal(err)
		}
		if err := people.AddCaller(ctx, second.ID, "hmac:a"); !errors.Is(err, ErrCallerOwned) {
			t.Errorf("a key of somebody else: %v", err)
		}
		if owner, ok := people.OwnerOf("hmac:a"); !ok || owner.ID != first.ID {
			t.Errorf("owner %+v, %t", owner, ok)
		}
		if other, _ := people.Person(second.ID); len(other.Callers) != 0 {
			t.Errorf("the other person got %+v", other.Callers)
		}

		if err := people.RemoveCaller(ctx, "hmac:a"); err != nil {
			t.Fatal(err)
		}
		if _, ok := people.OwnerOf("hmac:a"); ok {
			t.Error("a removed key has an owner")
		}
		if err := people.RemoveCaller(ctx, "hmac:a"); err != nil {
			t.Errorf("removing a key without an owner: %v", err)
		}
		if err := people.AddCaller(ctx, second.ID, "hmac:a"); err != nil {
			t.Fatal(err)
		}
		if owner, _ := people.OwnerOf("hmac:a"); owner.ID != second.ID {
			t.Errorf("new owner %+v", owner)
		}

		if _, err := people.SetDisabled(ctx, first.ID, true); err != nil {
			t.Fatal(err)
		}
		if err := people.AddCaller(ctx, first.ID, "hmac:b"); !errors.Is(err, ErrPersonDisabled) {
			t.Errorf("disabled person: %v", err)
		}
		withoutRole := ben
		withoutRole.Role = ""
		_, _ = people.SignIn(ctx, withoutRole, "", nil)
		if err := people.AddCaller(ctx, second.ID, "hmac:b"); !errors.Is(err, ErrNoRole) {
			t.Errorf("person without a role: %v", err)
		}
	})

	t.Run("only the newest 200 keys filter usage", func(t *testing.T) {
		people := newPeopleFixture(t)
		stored, _ := people.signIn(ana)
		for index := range 201 {
			if err := people.AddCaller(ctx, stored.ID, fmt.Sprintf("hmac:%d", index)); err != nil {
				t.Fatal(err)
			}
		}
		person, _ := people.Person(stored.ID)
		keys := person.CallerKeys()
		if len(keys) != 200 || slices.Contains(keys, "hmac:0") || !slices.Contains(keys, "hmac:200") {
			t.Errorf("%d keys, from %q to %q", len(keys), keys[0], keys[len(keys)-1])
		}
		if owner, ok := people.OwnerOf("hmac:0"); !ok || owner.ID != stored.ID {
			t.Error("the oldest key lost its owner")
		}
	})
}

// signInWith signs a person in with the caller that the gateway sends for them.
func (f *peopleFixture) signInWith(person Person, gatewayCaller string) Person {
	f.t.Helper()
	f.clock = f.clock.Add(time.Second)
	stored, err := f.SignIn(context.Background(), person, gatewayCaller, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return stored
}

var (
	jane = Person{Issuer: "https://id.example", Subject: "jane", Name: "Jane", Role: RoleUser}
	john = Person{Issuer: "https://id.example", Subject: "john", Name: "John", Role: RoleUser}
)

func TestSignInLinksTheGatewayCaller(t *testing.T) {
	t.Parallel()
	people := newPeopleFixture(t)
	first := people.signInWith(jane, "hmac:jane")
	want := []Caller{{Key: "hmac:jane", SinceMS: people.clock.UnixMilli(), IsGateway: true}}
	again := people.signInWith(jane, "hmac:jane")
	for _, person := range []Person{first, again, people.store.people[first.ID]} {
		if !reflect.DeepEqual(person.Callers, want) {
			t.Errorf("callers %+v, want %+v", person.Callers, want)
		}
	}
	if owner, ok := people.OwnerOf("hmac:jane"); !ok || owner.ID != first.ID {
		t.Errorf("owner %+v, %t", owner, ok)
	}
	if keys := again.KeyCallers(); len(keys) != 0 {
		t.Errorf("keys %+v", keys)
	}
	if keys := again.CallerKeys(); !slices.Equal(keys, []string{"hmac:jane"}) {
		t.Errorf("usage is filtered by %q", keys)
	}
}

func TestSignInShowsTheLinkToAdmitFirst(t *testing.T) {
	t.Parallel()
	people := newPeopleFixture(t)
	refused := errors.New("no audit event")
	_, err := people.SignIn(t.Context(), jane, "hmac:jane", func(person Person) error {
		if !person.HasCaller("hmac:jane") {
			t.Errorf("admit sees %+v", person.Callers)
		}
		if _, isOwned := people.OwnerOf("hmac:jane"); isOwned {
			t.Error("the link counts before admit has answered")
		}
		return refused
	})
	if _, isOwned := people.OwnerOf("hmac:jane"); isOwned || !errors.Is(err, refused) {
		t.Errorf("after a refusal: owned %t, %v", isOwned, err)
	}
}

func TestSignInKeepsTheOldGatewayCaller(t *testing.T) {
	t.Parallel()
	people := newPeopleFixture(t)
	people.signInWith(jane, "hmac:jane")
	if keys := people.signInWith(jane, "hmac:new").CallerKeys(); !slices.Equal(keys, []string{"hmac:jane", "hmac:new"}) {
		t.Errorf("usage is filtered by %q", keys)
	}
}

func TestSignInDoesNotTakeAGatewayCaller(t *testing.T) {
	t.Parallel()
	people := newPeopleFixture(t)
	first := people.signInWith(jane, "hmac:jane")
	for _, isDisabled := range []bool{false, true} {
		if _, err := people.SetDisabled(t.Context(), first.ID, isDisabled); err != nil {
			t.Fatal(err)
		}
		if other := people.signInWith(john, "hmac:jane"); len(other.Callers) != 0 {
			t.Errorf("disabled %t: the other person got %+v", isDisabled, other.Callers)
		}
		if owner, _ := people.OwnerOf("hmac:jane"); owner.ID != first.ID {
			t.Errorf("disabled %t: the owner is %+v", isDisabled, owner)
		}
	}
}

func TestSignInWithoutARoleLinksNothing(t *testing.T) {
	t.Parallel()
	people := newPeopleFixture(t)
	stored := people.signInWith(jane, "")
	if len(stored.Callers) != 0 {
		t.Errorf("an empty caller linked %+v", stored.Callers)
	}
	withoutRole := jane
	withoutRole.Role = ""
	if _, err := people.SignIn(t.Context(), withoutRole, "hmac:jane", nil); !errors.Is(err, ErrNoRole) {
		t.Fatal(err)
	}
	if after, _ := people.Person(stored.ID); len(after.Callers) != 0 {
		t.Errorf("a sign-in without a role linked %+v", after.Callers)
	}
}

// Somebody who can set their own email claim could name their key there, which would then outlive
// them, because a gateway caller is never revoked.
func TestSignInLeavesAKeyAKey(t *testing.T) {
	t.Parallel()
	people := newPeopleFixture(t)
	stored := people.signInWith(jane, "")
	if err := people.AddCaller(t.Context(), stored.ID, "hmac:key"); err != nil {
		t.Fatal(err)
	}
	if after := people.signInWith(jane, "hmac:key"); len(after.Callers) != 1 || len(after.KeyCallers()) != 1 {
		t.Errorf("callers %+v", after.Callers)
	}
}

func TestCallerKeysKeepsTheGatewayCaller(t *testing.T) {
	t.Parallel()
	person := Person{Callers: []Caller{{Key: "hmac:jane", IsGateway: true}}}
	for index := range 250 {
		person.Callers = append(person.Callers, Caller{Key: fmt.Sprintf("hmac:%d", index)})
	}
	keys := person.CallerKeys()
	if len(keys) != 200 || !slices.Contains(keys, "hmac:jane") || !slices.Contains(keys, "hmac:249") || slices.Contains(keys, "hmac:50") || !slices.Contains(keys, "hmac:51") {
		t.Errorf("%d keys: %q", len(keys), keys)
	}
}

func TestLinkGateway(t *testing.T) {
	t.Parallel()
	setUp := func(t *testing.T) (people *peopleFixture, janeID, johnID string) {
		t.Helper()
		people = newPeopleFixture(t)
		return people, people.signInWith(jane, "hmac:jane").ID, people.signInWith(john, "").ID
	}
	wantOwner := func(t *testing.T, people *peopleFixture, caller, id string) {
		t.Helper()
		var holders []string
		for _, person := range people.store.people {
			if person.HasCaller(caller) {
				holders = append(holders, person.ID)
			}
		}
		owner, _ := people.OwnerOf(caller)
		if owner.ID != id || (id == "" && len(holders) != 0) || (id != "" && !slices.Equal(holders, []string{id})) {
			t.Errorf("%s belongs to %q, stored with %q, want %q", caller, owner.ID, holders, id)
		}
	}

	t.Run("a new caller is no key, and linking it again writes nothing", func(t *testing.T) {
		people, janeID, _ := setUp(t)
		if err := people.LinkGateway(t.Context(), janeID, "hmac:old", false); err != nil {
			t.Fatal(err)
		}
		wantOwner(t, people, "hmac:old", janeID)
		if person, _ := people.Person(janeID); len(person.Callers) != 2 || len(person.KeyCallers()) != 0 {
			t.Errorf("callers %+v", person.Callers)
		}
		people.store.err = errors.New("disk full")
		for _, isMove := range []bool{false, true} {
			if err := people.LinkGateway(t.Context(), janeID, "hmac:old", isMove); err != nil {
				t.Errorf("linked again, move %t: %v", isMove, err)
			}
		}
	})

	t.Run("only a move takes the caller of somebody else", func(t *testing.T) {
		people, janeID, johnID := setUp(t)
		if err := people.LinkGateway(t.Context(), johnID, "hmac:jane", false); !errors.Is(err, ErrCallerOwned) {
			t.Errorf("without a move: %v", err)
		}
		wantOwner(t, people, "hmac:jane", janeID)
		if err := people.LinkGateway(t.Context(), johnID, "hmac:jane", true); err != nil {
			t.Fatal(err)
		}
		wantOwner(t, people, "hmac:jane", johnID)
	})

	t.Run("a refused move leaves the caller where it was", func(t *testing.T) {
		people, janeID, johnID := setUp(t)
		refuse := func(id string, want error) {
			t.Helper()
			if err := people.LinkGateway(t.Context(), id, "hmac:jane", true); !errors.Is(err, want) {
				t.Errorf("error %v, want %v", err, want)
			}
			wantOwner(t, people, "hmac:jane", janeID)
		}
		refuse("unknown", ErrPersonNotFound)
		withoutRole := john
		withoutRole.Role = ""
		_, _ = people.SignIn(t.Context(), withoutRole, "", nil)
		refuse(johnID, ErrNoRole)
		if _, err := people.SetDisabled(t.Context(), johnID, true); err != nil {
			t.Fatal(err)
		}
		refuse(johnID, ErrPersonDisabled)
		if err := people.LinkGateway(t.Context(), janeID, "", false); !errors.Is(err, ErrCallerInvalid) {
			t.Errorf("an empty caller: %v", err)
		}
	})

	t.Run("a failed move never leaves two owners, and the same request repairs it", func(t *testing.T) {
		people, janeID, johnID := setUp(t)
		people.store.refuses = janeID
		if err := people.LinkGateway(t.Context(), johnID, "hmac:jane", true); !errors.Is(err, ErrStore) {
			t.Errorf("the first write failed: %v", err)
		}
		wantOwner(t, people, "hmac:jane", janeID)
		people.store.refuses = johnID
		if err := people.LinkGateway(t.Context(), johnID, "hmac:jane", true); !errors.Is(err, ErrStore) {
			t.Errorf("the second write failed: %v", err)
		}
		wantOwner(t, people, "hmac:jane", "")
		people.store.refuses = ""
		if err := people.LinkGateway(t.Context(), johnID, "hmac:jane", true); err != nil {
			t.Fatal(err)
		}
		wantOwner(t, people, "hmac:jane", johnID)
	})

	// An older version drops the mark when it writes a person.
	t.Run("a caller that lost its mark gets it back", func(t *testing.T) {
		people, janeID, _ := setUp(t)
		if err := people.AddCaller(t.Context(), janeID, "hmac:old"); err != nil {
			t.Fatal(err)
		}
		before, _ := people.Person(janeID)
		if err := people.LinkGateway(t.Context(), janeID, "hmac:old", false); err != nil {
			t.Fatal(err)
		}
		after := people.store.people[janeID]
		if len(after.Callers) != 2 || !after.Callers[1].IsGateway || after.Callers[1].SinceMS != before.Callers[1].SinceMS {
			t.Errorf("callers %+v", after.Callers)
		}
		if before.Callers[1].IsGateway {
			t.Error("a list that a reader holds has changed")
		}
	})
}

func TestRemoveCallerLeavesAGatewayCaller(t *testing.T) {
	t.Parallel()
	people := newPeopleFixture(t)
	stored := people.signInWith(jane, "hmac:jane")
	if err := people.RemoveCaller(t.Context(), "hmac:jane"); !errors.Is(err, ErrCallerInvalid) {
		t.Errorf("error %v", err)
	}
	if owner, _ := people.OwnerOf("hmac:jane"); owner.ID != stored.ID {
		t.Errorf("the owner is %+v", owner)
	}
}
