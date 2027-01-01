package operations

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/cpa/management"
	"github.com/oh-my-cpa/oh-my-cpa/internal/crypto"
	"github.com/oh-my-cpa/oh-my-cpa/internal/domain"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
)

// ownKeysCPA keeps a list of client keys. onWrite decides what happens to a write.
type ownKeysCPA struct {
	mu      sync.Mutex
	keys    []string
	writes  int
	isDown  bool
	onWrite func(apply func()) (status int)
}

func (c *ownKeysCPA) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.isDown {
		panic(http.ErrAbortHandler)
	}
	document := "config-version: 8\n# " + strings.Join(c.keys, ",") + "\n"
	writer.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(document))))
	switch {
	case request.URL.Path == "/v8/management"+management.MANAGEMENT_V8_PROBE_ENDPOINT:
		_, _ = writer.Write([]byte("8"))
	case request.URL.Path == "/v8/management/config.yaml":
		writer.Header().Set("Content-Type", "application/yaml")
		_, _ = writer.Write([]byte(document))
	case request.Method == http.MethodGet && request.URL.Path == "/v8/management/config":
		_ = json.NewEncoder(writer).Encode(map[string]any{"config-version": 8, "access": map[string]any{"api-keys": c.keys}, "api-keys": map[string]any{}})
	case request.Method == http.MethodPatch && request.URL.Path == "/v8/management/config":
		var merge struct {
			Access struct {
				APIKeys []string `json:"api-keys"`
			} `json:"access"`
		}
		_ = json.NewDecoder(request.Body).Decode(&merge)
		c.writes++
		status := http.StatusOK
		apply := func() { c.keys = merge.Access.APIKeys }
		if c.onWrite != nil {
			status = c.onWrite(apply)
		} else {
			apply()
		}
		if status == 0 {
			panic(http.ErrAbortHandler)
		}
		writer.WriteHeader(status)
		_, _ = writer.Write([]byte(`{"status":"ok"}`))
	default:
		http.NotFound(writer, request)
	}
}

func (c *ownKeysCPA) set(change func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change()
}

func (c *ownKeysCPA) stored() ([]string, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.keys), c.writes
}

type ownKeysFixture struct {
	*Service
	t      *testing.T
	cpa    *ownKeysCPA
	people *access.People
}

func newOwnKeysFixture(t *testing.T) *ownKeysFixture {
	t.Helper()
	cpa := &ownKeysCPA{keys: []string{"sk-shared"}}
	server := httptest.NewServer(cpa)
	t.Cleanup(server.Close)
	cipher, err := crypto.New("01234567890123456789012345678901")
	if err != nil {
		t.Fatal(err)
	}
	db, err := repository.Open(t.Context(), "file:"+t.TempDir()+"/omc.db", repository.WithCipher(cipher))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := repository.New(db)
	if err := repo.UpsertInstance(t.Context(), domain.CPAInstance{ID: "default", Name: "test", BaseURL: server.URL, ManagementKeyCiphertext: []byte{1}, ManagementKeyNonce: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	people, err := access.NewPeople(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	client, err := management.NewClient(server.URL, "management-secret", 5*time.Second, false)
	if err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{}, 1)
	service := &Service{
		Repo: repo, Cipher: cipher,
		Client:  func(context.Context) (*management.Client, error) { return client, nil },
		Acquire: func(context.Context) error { gate <- struct{}{}; return nil },
		Release: func() { <-gate },
	}
	return &ownKeysFixture{Service: service, t: t, cpa: cpa, people: people}
}

func (f *ownKeysFixture) signIn(subject string) string {
	f.t.Helper()
	person, err := f.people.SignIn(f.t.Context(), access.Person{Issuer: "https://id.example", Subject: subject, Name: subject, Role: access.RoleUser}, "", nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return person.ID
}

func (f *ownKeysFixture) create(personID, name string) (OwnKey, string, error) {
	secret := NewClientKey()
	key, err := f.CreateOwnKey(f.t.Context(), f.people, personID, name, secret)
	return key, secret, err
}

func (f *ownKeysFixture) mustCreate(personID, name string) (OwnKey, string) {
	f.t.Helper()
	key, secret, err := f.create(personID, name)
	if err != nil {
		f.t.Fatal(err)
	}
	return key, secret
}

func (f *ownKeysFixture) names(personID string) []string {
	f.t.Helper()
	person, _ := f.people.Person(personID)
	keys, err := f.OwnKeys(f.t.Context(), person)
	if err != nil {
		f.t.Fatal(err)
	}
	names := []string{}
	for _, key := range keys {
		names = append(names, key.Name)
	}
	return names
}

func TestOwnKeyCreate(t *testing.T) {
	t.Parallel()

	t.Run("CPA holds the key, and its owner and name are stored", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana := f.signIn("ana")
		key, secret := f.mustCreate(ana, " Laptop ")
		if !regexp.MustCompile(`^sk-cpa-[0-9a-f]{32}$`).MatchString(secret) {
			t.Errorf("secret %q", secret)
		}
		if stored, _ := f.cpa.stored(); !slices.Equal(stored, []string{"sk-shared", secret}) {
			t.Errorf("CPA holds %v", stored)
		}
		if owner, ok := f.people.OwnerOf(key.ID); !ok || owner.ID != ana {
			t.Errorf("owner %+v", owner)
		}
		if usageID, _ := f.Repo.UsageClientKeyFingerprint(secret); usageID != key.ID {
			t.Errorf("the usage records name the key %q, not %q", usageID, key.ID)
		}
		person, _ := f.people.Person(ana)
		listed, err := f.OwnKeys(t.Context(), person)
		if err != nil || len(listed) != 1 || listed[0] != key || key.Name != "Laptop" || key.SinceMS == 0 || strings.Contains(fmt.Sprint(key), secret) {
			t.Errorf("listed %+v, %v; created %+v", listed, err, key)
		}
	})

	t.Run("a name is needed", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana := f.signIn("ana")
		for _, name := range []string{"", "  ", "a\nb", strings.Repeat("a", 65)} {
			if _, _, err := f.create(ana, name); !errors.Is(err, repository.ErrClientKeyAliasInvalid) {
				t.Errorf("%q: %v", name, err)
			}
		}
		if _, writes := f.cpa.stored(); writes != 0 {
			t.Error("CPA got a write")
		}
	})

	t.Run("ten keys work at once", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana := f.signIn("ana")
		var first OwnKey
		for index := range MaxOwnKeys {
			key, _ := f.mustCreate(ana, fmt.Sprint(index))
			if index == 0 {
				first = key
			}
		}
		_, before := f.cpa.stored()
		if _, _, err := f.create(ana, "11"); !errors.Is(err, ErrOwnKeyLimit) {
			t.Errorf("the eleventh: %v", err)
		}
		if _, after := f.cpa.stored(); after != before {
			t.Error("CPA got a write")
		}
		if err := f.RevokeOwnKey(t.Context(), f.people, ana, first.ID); err != nil {
			t.Fatal(err)
		}
		f.mustCreate(ana, "11")
	})

	t.Run("CPA refuses the write", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana := f.signIn("ana")
		f.cpa.set(func() { f.cpa.onWrite = func(func()) int { return http.StatusBadRequest } })
		if _, _, err := f.create(ana, "a"); err == nil {
			t.Error("no error")
		}
		f.wantNothingOf(ana)
	})

	t.Run("CPA takes the key and its answer is lost", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana := f.signIn("ana")
		f.cpa.set(func() {
			f.cpa.onWrite = func(apply func()) int {
				apply()
				f.cpa.onWrite = nil
				return 0
			}
		})
		if _, _, err := f.create(ana, "a"); err == nil {
			t.Error("no error")
		}
		f.wantNothingOf(ana)
	})

	t.Run("the browser goes away while CPA works", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana := f.signIn("ana")
		ctx, cancel := context.WithCancel(t.Context())
		f.cpa.set(func() { f.cpa.onWrite = func(apply func()) int { cancel(); apply(); return http.StatusOK } })
		if _, err := f.CreateOwnKey(ctx, f.people, ana, "a", NewClientKey()); !errors.Is(err, context.Canceled) {
			t.Errorf("error %v", err)
		}
		f.wantNothingOf(ana)
	})

	t.Run("CPA stops before the key can be taken out", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana := f.signIn("ana")
		f.cpa.set(func() {
			f.cpa.onWrite = func(apply func()) int { apply(); f.cpa.isDown = true; return 0 }
		})
		if _, _, err := f.create(ana, "a"); err == nil {
			t.Error("no error")
		}
		person, _ := f.people.Person(ana)
		if _, err := f.OwnKeys(t.Context(), person); err == nil {
			t.Error("the keys were listed without CPA")
		}
		f.cpa.set(func() { f.cpa.isDown, f.cpa.onWrite = false, nil })
		if names := f.names(ana); !slices.Equal(names, []string{"a"}) {
			t.Errorf("the key is not by its name on the person's page: %v", names)
		}
	})

	t.Run("without an owner there is no key", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana := f.signIn("ana")
		if _, err := f.people.SetDisabled(t.Context(), ana, true); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.create(ana, "a"); !errors.Is(err, access.ErrPersonDisabled) {
			t.Errorf("disabled person: %v", err)
		}
		if _, _, err := f.create("unknown", "a"); !errors.Is(err, access.ErrPersonNotFound) {
			t.Errorf("unknown person: %v", err)
		}
		if _, writes := f.cpa.stored(); writes != 0 {
			t.Error("CPA got a write")
		}
	})
}

// wantNothingOf checks that a failed creation left neither a key nor an owner.
func (f *ownKeysFixture) wantNothingOf(personID string) {
	f.t.Helper()
	if stored, _ := f.cpa.stored(); !slices.Equal(stored, []string{"sk-shared"}) {
		f.t.Errorf("CPA holds %v", stored)
	}
	if person, _ := f.people.Person(personID); len(person.Callers) != 0 {
		f.t.Errorf("the person has %+v", person.Callers)
	}
}

func TestOwnKeyRevoke(t *testing.T) {
	t.Parallel()

	t.Run("by its fingerprint, wherever it stands", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana := f.signIn("ana")
		first, firstSecret := f.mustCreate(ana, "first")
		_, secondSecret := f.mustCreate(ana, "second")
		f.cpa.set(func() { f.cpa.keys = []string{firstSecret, secondSecret, "sk-shared"} })
		if err := f.RevokeOwnKey(t.Context(), f.people, ana, first.ID); err != nil {
			t.Fatal(err)
		}
		if stored, _ := f.cpa.stored(); !slices.Equal(stored, []string{secondSecret, "sk-shared"}) {
			t.Errorf("CPA holds %v", stored)
		}
		if names := f.names(ana); !slices.Equal(names, []string{"second"}) {
			t.Errorf("listed %v", names)
		}
		if person, _ := f.people.Person(ana); !slices.Contains(person.CallerKeys(), first.ID) {
			t.Error("the past usage of a revoked key is lost")
		}
	})

	t.Run("nobody else's", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana, ben := f.signIn("ana"), f.signIn("ben")
		f.mustCreate(ana, "a")
		foreign, _ := f.mustCreate(ben, "b")
		unowned, _ := f.Repo.UsageClientKeyFingerprint("sk-shared")
		_, before := f.cpa.stored()
		for _, id := range []string{foreign.ID, unowned, "hmac:made-up", ""} {
			if err := f.RevokeOwnKey(t.Context(), f.people, ana, id); !errors.Is(err, ErrOwnKeyMissing) {
				t.Errorf("%q: %v", id, err)
			}
		}
		if _, after := f.cpa.stored(); after != before {
			t.Error("CPA got a write")
		}
	})

	t.Run("the last key leaves CPA closed", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana := f.signIn("ana")
		key, secret := f.mustCreate(ana, "a")
		f.cpa.set(func() { f.cpa.keys = []string{secret} })
		if err := f.RevokeOwnKey(t.Context(), f.people, ana, key.ID); err != nil {
			t.Fatal(err)
		}
		if stored, _ := f.cpa.stored(); len(stored) != 1 || !strings.HasPrefix(stored[0], "sk-cpa-closed-") {
			t.Errorf("CPA holds %v", stored)
		}
	})

	t.Run("a key whose text is a fingerprint belongs to nobody", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana := f.signIn("ana")
		key, secret := f.mustCreate(ana, "a")
		f.cpa.set(func() { f.cpa.keys = []string{"sk-shared", key.ID} })
		if names := f.names(ana); len(names) != 0 {
			t.Errorf("listed %v without %s", names, secret)
		}
	})
}

func TestOwnKeysEndWithThePerson(t *testing.T) {
	t.Parallel()

	t.Run("all of one person's and no other", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana, ben := f.signIn("ana"), f.signIn("ben")
		f.mustCreate(ana, "a")
		_, foreign := f.mustCreate(ben, "b")
		f.mustCreate(ana, "c")
		if count, err := f.RevokeKeysOf(t.Context(), f.people, ana); err != nil || count != 2 {
			t.Fatal(count, err)
		}
		if stored, _ := f.cpa.stored(); !slices.Equal(stored, []string{"sk-shared", foreign}) {
			t.Errorf("CPA holds %v", stored)
		}
		_, before := f.cpa.stored()
		if count, err := f.RevokeKeysOf(t.Context(), f.people, ana); err != nil || count != 0 {
			t.Fatal(count, err)
		}
		if _, after := f.cpa.stored(); after != before {
			t.Error("a repeated revoke wrote again")
		}
	})

	t.Run("without keys it does not ask CPA", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana := f.signIn("ana")
		f.cpa.set(func() { f.cpa.isDown = true })
		for _, id := range []string{ana, "unknown"} {
			if _, err := f.RevokeKeysOf(t.Context(), f.people, id); err != nil {
				t.Errorf("%s: %v", id, err)
			}
		}
	})

	// The creation holds the write gate and has recorded its owner when the person is disabled.
	t.Run("a key that is created while the person is disabled", func(t *testing.T) {
		f := newOwnKeysFixture(t)
		ana := f.signIn("ana")
		disabled := make(chan error, 1)
		f.cpa.set(func() {
			f.cpa.onWrite = func(apply func()) int {
				f.cpa.onWrite = nil
				f.cpa.mu.Unlock()
				_, err := f.people.SetDisabled(context.Background(), ana, true)
				disabled <- err
				time.Sleep(50 * time.Millisecond) // lets a revoke that ignores the gate run too early
				f.cpa.mu.Lock()
				apply()
				return http.StatusOK
			}
		})
		created := make(chan error, 1)
		go func() {
			_, _, err := f.create(ana, "a")
			created <- err
		}()
		if err := <-disabled; err != nil {
			t.Fatal(err)
		}
		count, err := f.RevokeKeysOf(t.Context(), f.people, ana)
		if createErr := <-created; err != nil || createErr != nil || count != 1 {
			t.Fatalf("revoked %d, %v; created %v", count, err, createErr)
		}
		if names := f.names(ana); len(names) != 0 {
			t.Fatalf("a disabled person has %v", names)
		}
	})
}

func TestMoreThanAHundredClientKeys(t *testing.T) {
	t.Parallel()
	f := newOwnKeysFixture(t)
	f.cpa.set(func() {
		for index := range 100 {
			f.cpa.keys = append(f.cpa.keys, fmt.Sprintf("sk-%d", index))
		}
	})
	if keys, err := f.ListKeys(t.Context(), Empty{}); err != nil || len(keys.Items) != 101 {
		t.Errorf("%d keys, %v", len(keys.Items), err)
	}
}

type backupReasons []string

func (r *backupReasons) KeepConfig(_ context.Context, snapshot management.ConfigSnapshot) error {
	*r = append(*r, snapshot.Reason)
	return nil
}

// The gate first writes everybody's waiting changes, and their copies keep their own reason.
func TestOwnKeyBackupsNameTheirReason(t *testing.T) {
	t.Parallel()
	f := newOwnKeysFixture(t)
	ana := f.signIn("ana")
	client, err := f.Client(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var reasons backupReasons
	client.WithConfigBackup(&reasons)
	acquire := f.Acquire
	f.Acquire = func(ctx context.Context) error {
		if err := acquire(ctx); err != nil {
			return err
		}
		return client.UpdateClientAPIKeys(ctx, []string{"sk-shared", "sk-waiting"})
	}
	f.mustCreate(ana, "a")
	if !slices.Equal(reasons, []string{management.BackupReasonClientKeys, management.BackupReasonOwnKeys}) {
		t.Errorf("reasons %v", reasons)
	}
}

func TestAGatewayCallerIsNoKey(t *testing.T) {
	t.Parallel()
	f := newOwnKeysFixture(t)
	person, err := f.people.SignIn(t.Context(), access.Person{Issuer: "https://id.example", Subject: "jane", Role: access.RoleUser}, "hmac:gateway:jane", nil)
	if err != nil || len(person.Callers) != 1 {
		t.Fatalf("%+v, %v", person, err)
	}
	f.cpa.set(func() { f.cpa.isDown = true })
	if keys, err := f.KeysOfPeople(t.Context(), []access.Person{person}); err != nil || keys[person.ID] == nil || len(keys[person.ID]) != 0 {
		t.Errorf("keys %v, %v", keys, err)
	}
	if count, err := f.RevokeKeysOf(t.Context(), f.people, person.ID); err != nil || count != 0 {
		t.Errorf("revoked %d, %v", count, err)
	}
}
