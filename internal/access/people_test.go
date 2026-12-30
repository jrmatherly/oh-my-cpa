package access

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"
)

type memoryStore struct {
	people map[string]Person
	err    error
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
	stored, err := f.SignIn(context.Background(), person, nil)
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
		if stored.ID != PersonID(ana.Issuer, ana.Subject) || len(stored.ID) != 32 || stored.LastSignInMS != startedAt || people.store.people[stored.ID] != stored {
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
		if _, err := people.SignIn(ctx, ana, nil); !errors.Is(err, ErrPersonDisabled) {
			t.Fatalf("sign-in: %v", err)
		}
		if !people.List()[0].IsDisabled {
			t.Fatal("the sign-in enabled the person")
		}
		people.wantSession(stored.ID, startedAt, false)
	})

	t.Run("a sign-in without a role", func(t *testing.T) {
		people := newPeopleFixture(t)
		if _, err := people.SignIn(ctx, withoutRole, nil); !errors.Is(err, ErrNoRole) || len(people.store.people) != 0 {
			t.Fatalf("unknown person: %v, stored %+v", err, people.store.people)
		}
		stored, startedAt := people.signIn(ana)
		if _, err := people.SignIn(ctx, withoutRole, nil); !errors.Is(err, ErrNoRole) || people.store.people[stored.ID].Role != "" {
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
		if twice, err := people.SetDisabled(ctx, stored.ID, true); err != nil || twice != once {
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
			if _, err := people.SignIn(ctx, withoutRole, nil); !errors.Is(err, ErrNoRole) {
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
		_, signInErr := people.SignIn(ctx, promoted, nil)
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
			_, err := people.SignIn(ctx, Person{Issuer: ana.Issuer, Subject: "2", Role: RoleAuditor}, nil)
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
