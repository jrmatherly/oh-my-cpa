package auth

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/auth/oidctest"
	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
)

func newTestCompany(provider *oidctest.Provider) *Company {
	return NewCompany(config.CompanyConfig{
		Issuer: provider.URL, ClientID: oidctest.ClientID, ClientSecret: oidctest.ClientSecret,
		Scopes: []string{"openid", "email"}, GroupsClaim: "groups", EmailClaim: "email",
		AdminGroups: []string{"admins"}, OperatorGroups: []string{"ops"}, AuditorGroups: []string{"auditors"}, UserGroups: []string{"staff"},
	}, "https://omc.example.test/omc/api/auth/oidc/callback", func() http.RoundTripper { return http.DefaultTransport })
}

// codeOf returns the code of a sign-in error, and fails when its cause repeats what the provider wrote.
func codeOf(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		return ""
	}
	var failure *SignInError
	if !errors.As(err, &failure) {
		t.Fatalf("not a sign-in error: %v", err)
	}
	if strings.Contains(err.Error(), "ada@example.test") {
		t.Errorf("the error repeats the provider's text: %v", err)
	}
	return failure.Code
}

func TestCompanySignIn(t *testing.T) {
	groups := func(names ...string) map[string]any { return map[string]any{"groups": append([]string{}, names...)} }
	for name, test := range map[string]struct {
		says   map[string]any
		change func(attempt *Attempt, callback url.Values)
		code   string
		role   access.Role
		groups []string
		email  string
	}{
		"the highest role counts": {says: groups("ops", "admins"), role: access.RoleAdmin, groups: []string{"ops", "admins"}},
		"groups in a single text": {says: map[string]any{"groups": "auditors"}, role: access.RoleAuditor, groups: []string{"auditors"}},
		"a User and an Auditor":   {says: groups("staff", "auditors"), role: access.RoleAuditor, groups: []string{"staff", "auditors"}},
		"a User alone":            {says: groups("staff"), role: access.RoleUser, groups: []string{"staff"}},
		"no matching group":       {says: groups("Admins", "sales"), groups: []string{"Admins", "sales"}},
		"an empty list of groups": {says: groups()},
		"no groups claim":         {says: nil, code: CodeGroupsMissing},
		"too many groups for the token": {says: map[string]any{
			"_claim_names": map[string]string{"groups": "src1"}, "_claim_sources": map[string]any{"src1": map[string]string{"endpoint": "https://graph.example.test"}},
		}, code: CodeGroupsOverage},
		"an email nobody spoke about":    {says: map[string]any{"groups": "ops", "email": "ada@example.test"}, role: access.RoleOperator, groups: []string{"ops"}, email: "ada@example.test"},
		"a verified email, as a text":    {says: map[string]any{"groups": "ops", "email": "ada@example.test", "email_verified": "true"}, role: access.RoleOperator, groups: []string{"ops"}, email: "ada@example.test"},
		"an unverified email":            {says: map[string]any{"groups": "ops", "email": "ada@example.test", "email_verified": false}, role: access.RoleOperator, groups: []string{"ops"}},
		"an unverified email, as a text": {says: map[string]any{"groups": "ops", "email": "ada@example.test", "email_verified": "false"}, role: access.RoleOperator, groups: []string{"ops"}},
		"another state":                  {says: groups("ops"), change: func(_ *Attempt, callback url.Values) { callback.Set("state", "other") }, code: CodeExpired},
		"an expired attempt":             {says: groups("ops"), change: func(attempt *Attempt, _ url.Values) { attempt.ExpiresAt = time.Now().Unix() - 1 }, code: CodeExpired},
		"no attempt":                     {says: groups("ops"), change: func(attempt *Attempt, callback url.Values) { *attempt = Attempt{}; callback.Del("state") }, code: CodeExpired},
		"another nonce":                  {says: map[string]any{"groups": "ops", "nonce": "other"}, code: CodeTokenInvalid},
		"another audience":               {says: map[string]any{"groups": "ops", "aud": "other"}, code: CodeTokenInvalid},
		"another issuer":                 {says: map[string]any{"groups": "ops", "iss": "https://other.example.test"}, code: CodeTokenInvalid},
		"no subject":                     {says: map[string]any{"groups": "ops", "sub": nil}, code: CodeTokenInvalid},
		"an expired token":               {says: map[string]any{"groups": "ops", "exp": 1}, code: CodeTokenInvalid},
		"a refusal by the provider": {says: groups("ops"), change: func(_ *Attempt, callback url.Values) {
			callback.Del("code")
			callback.Set("error", "access_denied")
			callback.Set("error_description", "ada@example.test may not")
		}, code: CodeRefused},
		"a code the provider does not know": {says: groups("ops"), change: func(_ *Attempt, callback url.Values) { callback.Set("code", "junk") }, code: CodeRefused},
	} {
		t.Run(name, func(t *testing.T) {
			provider := oidctest.New(t)
			provider.Says(test.says)
			company := newTestCompany(provider)
			location, attempt, err := company.Begin(t.Context(), "/omc/dashboard")
			if err != nil {
				t.Fatal(err)
			}
			callback := provider.Authorize(t, location)
			if test.change != nil {
				test.change(&attempt, callback)
			}
			identity, err := company.Finish(t.Context(), attempt, callback)
			if code := codeOf(t, err); code != test.code {
				t.Fatalf("code = %q (%v), want %q", code, err, test.code)
			}
			if test.code == CodeExpired && provider.Hits("/token") != 0 {
				t.Error("the token route was called")
			}
			if identity.Role != test.role || !slices.Equal(identity.Groups, test.groups) || identity.Email != test.email {
				t.Errorf("identity = %+v", identity)
			}
			isKnown := test.code == "" || test.code == CodeGroupsMissing || test.code == CodeGroupsOverage
			if isKnown != (identity.Subject == "subject-1" && identity.Issuer == provider.URL) {
				t.Errorf("who it was: %+v", identity)
			}
		})
	}
}

// An upgrade must not end the sessions of an install that names no group for Users. The text is
// what v1.13.0 computed for these settings.
func TestSettingsWithoutUserGroupsAreThoseOfV1130(t *testing.T) {
	cfg := config.CompanyConfig{
		Issuer: "https://id.example.test", ClientID: "console", GroupsClaim: "groups",
		AdminGroups: []string{"admins"}, OperatorGroups: []string{"ops"},
	}
	const before = "8928d5549f9fa72dccfe4cb9cdbb8642"
	if got := settingsOf(cfg); got != before {
		t.Errorf("settings = %s", got)
	}
	cfg.UserGroups = []string{"staff"}
	staff := settingsOf(cfg)
	cfg.UserGroups = []string{"contractors"}
	if staff == before || settingsOf(cfg) == staff {
		t.Error("other User groups keep the old sessions")
	}
}

func TestCompanyRefusesAForgedToken(t *testing.T) {
	provider := oidctest.New(t)
	provider.Says(map[string]any{"groups": "admins"})
	provider.Forge(t)
	company := newTestCompany(provider)
	location, attempt, err := company.Begin(t.Context(), "/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := company.Finish(t.Context(), attempt, provider.Authorize(t, location)); codeOf(t, err) != CodeTokenInvalid {
		t.Errorf("err = %v", err)
	}
}

func TestCompanySurvivesAProviderOutage(t *testing.T) {
	provider := oidctest.New(t)
	provider.Says(map[string]any{"groups": "ops"})
	company := newTestCompany(provider)
	now := time.Now()
	company.now = func() time.Time { return now }

	provider.Intercept(func(w http.ResponseWriter, _ *http.Request) bool {
		http.Error(w, "ada@example.test", http.StatusBadGateway)
		return true
	})
	for range 3 {
		if _, _, err := company.Begin(t.Context(), "/"); codeOf(t, err) != CodeUnavailable {
			t.Fatalf("err = %v", err)
		}
	}
	if hits := provider.Hits("/.well-known/openid-configuration"); hits != 1 {
		t.Errorf("an outage was asked about %d times", hits)
	}
	provider.Intercept(nil)
	now = now.Add(discoveryRetry)
	location, attempt, err := company.Begin(t.Context(), "/")
	if err != nil {
		t.Fatal(err)
	}

	// The console can restart while the person is at the provider.
	if _, err := newTestCompany(provider).Finish(t.Context(), attempt, provider.Authorize(t, location)); err != nil {
		t.Errorf("a sign-in did not survive a restart: %v", err)
	}
}

// go-oidc shares one request for the signing keys between everybody and takes the caller's
// time limit off it, so only the limit of the HTTP client ends a request that hangs.
func TestAHangingKeyRequestDoesNotBlockTheNextSignIn(t *testing.T) {
	provider := oidctest.New(t)
	provider.Says(map[string]any{"groups": "ops"})
	provider.Intercept(func(_ http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/keys" || provider.Hits("/keys") > 1 {
			return false
		}
		<-r.Context().Done()
		return true
	})
	company := newTestCompany(provider)
	company.timeout = 200 * time.Millisecond
	for _, want := range []string{CodeUnavailable, ""} {
		location, attempt, err := company.Begin(t.Context(), "/")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := company.Finish(t.Context(), attempt, provider.Authorize(t, location)); codeOf(t, err) != want {
			t.Fatalf("err = %v, want %q", err, want)
		} else if want != "" && !strings.Contains(err.Error(), "deadline exceeded") {
			t.Errorf("the error does not say why: %v", err)
		}
	}
}

func TestAFailedKeyRequestSaysWhy(t *testing.T) {
	provider := oidctest.New(t)
	provider.Says(map[string]any{"groups": "ops"})
	provider.Intercept(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/keys" {
			return false
		}
		http.Error(w, "ada@example.test", http.StatusNotFound)
		return true
	})
	company := newTestCompany(provider)
	location, attempt, err := company.Begin(t.Context(), "/")
	if err != nil {
		t.Fatal(err)
	}
	_, err = company.Finish(t.Context(), attempt, provider.Authorize(t, location))
	if codeOf(t, err) != CodeUnavailable || !strings.Contains(err.Error(), "404") {
		t.Errorf("err = %v", err)
	}
}
