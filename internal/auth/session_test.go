package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestManagerIssuesAndValidatesScopedSession(t *testing.T) {
	t.Parallel()
	manager, err := New("cpa-management-key", "/omc", "https://example.test/omc")
	if err != nil {
		t.Fatal(err)
	}
	if !manager.KeyMatches("cpa-management-key") || manager.KeyMatches("wrong") {
		t.Fatal("management key matching failed")
	}
	response := httptest.NewRecorder()
	if err := manager.Issue(response, SessionLifetime); err != nil {
		t.Fatal(err)
	}
	setCookie := response.Header().Get("Set-Cookie")
	for _, expected := range []string{"Path=/omc/", "HttpOnly", "Secure", "SameSite=Strict"} {
		if !strings.Contains(setCookie, expected) {
			t.Fatalf("session cookie %q does not contain %q", setCookie, expected)
		}
	}
	request := httptest.NewRequest(http.MethodGet, "https://example.test/omc/", nil)
	request.AddCookie(response.Result().Cookies()[0])
	if _, ok := manager.Session(request); !ok {
		t.Fatal("issued cookie was not valid")
	}
	request = httptest.NewRequest(http.MethodGet, "https://example.test/omc/", nil)
	request.AddCookie(&http.Cookie{Name: CookieName, Value: "v2.invalid.invalid.invalid"})
	if _, ok := manager.Session(request); ok {
		t.Fatal("invalid cookie was accepted")
	}
}

func TestManagerAcceptsShortCpaKeys(t *testing.T) {
	t.Parallel()
	// CPA owns the strength policy for its management key; short keys such as
	// "admin" are legitimate local credentials and must still work.
	manager, err := New("admin", "/omc", "")
	if err != nil {
		t.Fatal(err)
	}
	if !manager.KeyMatches("admin") || manager.KeyMatches("Admin") || manager.KeyMatches("") {
		t.Fatal("short key matching failed")
	}
	response := httptest.NewRecorder()
	if err := manager.Issue(response, SessionLifetime); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "http://example.test/omc/", nil)
	request.AddCookie(response.Result().Cookies()[0])
	if _, ok := manager.Session(request); !ok {
		t.Fatal("session issued for a short key was not valid")
	}
}

func TestManagerRejectsEmptyConfiguration(t *testing.T) {
	t.Parallel()
	if _, err := New("", "/omc", ""); err == nil {
		t.Fatal("empty management key unexpectedly accepted")
	}
	if _, err := New("   ", "/omc", ""); err == nil {
		t.Fatal("blank management key unexpectedly accepted")
	}
}

func TestManagerExpiry(t *testing.T) {
	t.Parallel()
	manager, err := New("cpa-management-key", "/omc", "")
	if err != nil {
		t.Fatal(err)
	}
	current := time.Now().UTC()
	manager.now = func() time.Time { return current }
	response := httptest.NewRecorder()
	if err := manager.Issue(response, SessionLifetime); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "http://example.test/omc/", nil)
	request.AddCookie(response.Result().Cookies()[0])
	if _, ok := manager.Session(request); !ok {
		t.Fatal("fresh cookie was not valid")
	}
	manager.now = func() time.Time { return current.Add(13 * time.Hour) }
	if _, ok := manager.Session(request); ok {
		t.Fatal("expired cookie was accepted")
	}

	// "Keep me signed in" outlives the working day and still ends: the expiry is in the signed
	// payload, so a browser that ignores the cookie's own expiry gains nothing.
	manager.now = func() time.Time { return current }
	remembered := httptest.NewRecorder()
	if err := manager.Issue(remembered, RememberedSessionLifetime); err != nil {
		t.Fatal(err)
	}
	cookie := remembered.Result().Cookies()[0]
	if !cookie.Expires.Equal(current.Add(RememberedSessionLifetime).Truncate(time.Second)) {
		t.Fatalf("remembered cookie expires %v, want %v", cookie.Expires, current.Add(RememberedSessionLifetime))
	}
	request = httptest.NewRequest(http.MethodGet, "http://example.test/omc/", nil)
	request.AddCookie(cookie)
	manager.now = func() time.Time { return current.Add(29 * 24 * time.Hour) }
	if _, ok := manager.Session(request); !ok {
		t.Fatal("remembered session ended before its lifetime")
	}
	manager.now = func() time.Time { return current.Add(RememberedSessionLifetime + time.Second) }
	if _, ok := manager.Session(request); ok {
		t.Fatal("remembered session outlived its lifetime")
	}
}

func TestManagerRotationInvalidatesSessions(t *testing.T) {
	t.Parallel()
	old, err := New("old-cpa-key", "/omc", "")
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	if err := old.Issue(response, SessionLifetime); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "http://example.test/omc/", nil)
	request.AddCookie(response.Result().Cookies()[0])

	rotated, err := New("new-cpa-key", "/omc", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rotated.Session(request); ok {
		t.Fatal("session survived a management key rotation")
	}
	if rotated.KeyMatches("old-cpa-key") {
		t.Fatal("rotated manager accepted the previous key")
	}
}

func TestSessionNamesAPerson(t *testing.T) {
	t.Parallel()
	manager, err := New("cpa-management-key", "/omc", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := New("another-key", "/omc", "")
	if err != nil {
		t.Fatal(err)
	}
	start := time.UnixMilli(1_800_000_000_123)
	manager.now = func() time.Time { return start }
	other.now = manager.now
	cookieOf := func(issue func(http.ResponseWriter) error) string {
		t.Helper()
		recorder := httptest.NewRecorder()
		if err := issue(recorder); err != nil {
			t.Fatal(err)
		}
		return recorder.Result().Cookies()[0].Value
	}
	person := cookieOf(func(w http.ResponseWriter) error { return manager.IssuePerson(w, "ana") })
	foreign := cookieOf(func(w http.ResponseWriter) error { return other.IssuePerson(w, "ana") })
	nobody := cookieOf(func(w http.ResponseWriter) error { return manager.IssuePerson(w, "") })
	key := cookieOf(func(w http.ResponseWriter) error { return manager.Issue(w, SessionLifetime) })
	for name, probe := range map[string]struct {
		cookie string
		after  time.Duration
		want   Session
		isOK   bool
	}{
		"management key":    {key, 0, Session{}, true},
		"stored by v1.12.0": {"v2.1800003600.AAAAAAAAAAAAAAAAAAAAAA.xYSjj0hmIeDyDZoHozXKPc_SQQpl4uxGpWjE_4Zz0NQ", 0, Session{}, true},
		"person":            {person, 0, Session{PersonID: "ana", StartedAt: start.UnixMilli()}, true},
		// Not a session of the management key.
		"person without an ID": {nobody, 0, Session{}, false},
		"changed ID":           {strings.Replace(person, ".ana.", ".bob.", 1), 0, Session{}, false},
		"signed by another":    {foreign, 0, Session{}, false},
		"person, 12 hours on":  {person, SessionLifetime, Session{}, false},
		// A key session must not become one of a person, or the reverse, by changing the version.
		"relabelled": {strings.Replace(person, "v3.", "v2.", 1), 0, Session{}, false},
	} {
		manager.now = func() time.Time { return start.Add(probe.after) }
		request := httptest.NewRequest(http.MethodGet, "http://example.test/omc/", nil)
		request.AddCookie(&http.Cookie{Name: CookieName, Value: probe.cookie})
		session, ok := manager.Session(request)
		if ok != probe.isOK || (ok && session != probe.want) {
			t.Errorf("%s: %+v, %t; want %+v, %t", name, session, ok, probe.want, probe.isOK)
		}
	}
}

func TestSealedValuesOpenOnlyAsTheyWereSealed(t *testing.T) {
	t.Parallel()
	manager, err := New("cpa-management-key", "/omc", "")
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := manager.Seal("attempt", "/omc/")
	if err != nil {
		t.Fatal(err)
	}
	other, err := manager.Seal("attempt", "https://evil.example")
	if err != nil {
		t.Fatal(err)
	}
	payload, _, _ := strings.Cut(other, ".")
	_, signature, _ := strings.Cut(sealed, ".")
	for name, probe := range map[string]struct {
		purpose, sealed string
		isOK            bool
	}{
		"as sealed":       {"attempt", sealed, true},
		"another purpose": {"error", sealed, false},
		"another payload": {"attempt", payload + "." + signature, false},
		"no signature":    {"attempt", payload, false},
	} {
		var value string
		if ok := manager.Open(probe.purpose, probe.sealed, &value); ok != probe.isOK || (ok && value != "/omc/") {
			t.Errorf("%s: %q, %t", name, value, ok)
		}
	}
}
