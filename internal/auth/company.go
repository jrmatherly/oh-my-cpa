package auth

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
	"golang.org/x/oauth2"
)

const (
	AttemptLifetime = 10 * time.Minute
	providerTimeout = 10 * time.Second
	// discoveryRetry keeps an outage from making every click wait for the provider.
	discoveryRetry = 10 * time.Second
)

// Why a sign-in with a company account ended. The browser has a text for each.
const (
	CodeUnavailable     = "provider_unavailable"
	CodeExpired         = "sign_in_expired"
	CodeRefused         = "provider_refused"
	CodeTokenInvalid    = "token_invalid"
	CodeGroupsMissing   = "groups_missing"
	CodeGroupsOverage   = "groups_overage"
	CodeNoRole          = "no_role"
	CodePersonDisabled  = "person_disabled"
	CodeTooManyAttempts = "too_many_attempts"
	CodeInternal        = "internal"
)

// Attempt is what the browser keeps while a person is at the provider.
type Attempt struct {
	State     string `json:"s"`
	Nonce     string `json:"n"`
	Verifier  string `json:"v"`
	ReturnTo  string `json:"r"`
	ExpiresAt int64  `json:"e"` // Unix seconds
}

type Identity struct {
	Issuer, Subject, Email, Name string
	Groups                       []string
	Role                         access.Role // empty: no group matched
}

// SignInError is a sign-in that ended without an answer from the token. Cause is for the log.
// It never repeats a text of the provider, which can name a person.
type SignInError struct {
	Code  string
	Cause error
}

func (e *SignInError) Error() string { return e.Code + ": " + e.Cause.Error() }
func (e *SignInError) Unwrap() error { return e.Cause }

// CodeOf gives the code of a failed sign-in, or none without a failure.
func CodeOf(err error) string {
	var failure *SignInError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &failure):
		return failure.Code
	}
	return CodeInternal
}

func signInError(code, format string, args ...any) *SignInError {
	return &SignInError{Code: code, Cause: fmt.Errorf(format, args...)}
}

// Company signs people in with one OpenID Connect provider.
type Company struct {
	cfg         config.CompanyConfig
	redirectURL string
	transport   func() http.RoundTripper
	timeout     time.Duration
	now         func() time.Time
	settings    string

	mu         sync.Mutex // held during discovery, so that one request at a time asks
	exchange   *exchange
	failure    *SignInError
	retryAfter time.Time
}

// exchange is what discovery gives. The oauth2 configuration stays one value, because it
// remembers how this provider wants the client secret.
type exchange struct {
	oauth    *oauth2.Config
	verifier *oidc.IDTokenVerifier
}

// NewCompany asks nothing of the provider yet. The transport is read at each discovery,
// because the console sets its own after it built its handler.
func NewCompany(cfg config.CompanyConfig, redirectURL string, transport func() http.RoundTripper) *Company {
	return &Company{cfg: cfg, redirectURL: redirectURL, transport: transport, timeout: providerTimeout, now: time.Now, settings: settingsOf(cfg)}
}

// Settings names the settings that decide who gets which role. A role that other settings gave
// must not outlive them. The client secret decides nothing, so a new one ends no session.
func (c *Company) Settings() string { return c.settings }

func settingsOf(cfg config.CompanyConfig) string {
	settings := []any{cfg.Issuer, cfg.ClientID, cfg.GroupsClaim, cfg.AdminGroups, cfg.OperatorGroups, cfg.AuditorGroups}
	// Added only when set, so that an upgrade ends no session of an install without Users.
	if len(cfg.UserGroups) > 0 {
		settings = append(settings, cfg.UserGroups)
	}
	encoded, _ := json.Marshal(settings)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:16])
}

// client has its limit on the client and not on a request: go-oidc removes the limit of the
// request that asks for the signing keys, and everybody after it waits for the same request.
func (c *Company) client(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, &http.Client{Transport: c.transport(), Timeout: c.timeout})
}

func (c *Company) discover(ctx context.Context) (*exchange, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.exchange != nil {
		return c.exchange, nil
	}
	if c.failure != nil && c.now().Before(c.retryAfter) {
		return nil, c.failure
	}
	// A visitor who leaves must not cancel what the next one waits for.
	provider, err := oidc.NewProvider(c.client(context.WithoutCancel(ctx)), c.cfg.Issuer)
	if err != nil {
		c.failure = &SignInError{Code: CodeUnavailable, Cause: providerFailure("the discovery", err)}
		c.retryAfter = c.now().Add(discoveryRetry)
		return nil, c.failure
	}
	c.exchange = &exchange{
		oauth: &oauth2.Config{
			ClientID: c.cfg.ClientID, ClientSecret: c.cfg.ClientSecret, Endpoint: provider.Endpoint(),
			RedirectURL: c.redirectURL, Scopes: c.cfg.Scopes,
		},
		verifier: provider.Verifier(&oidc.Config{ClientID: c.cfg.ClientID}),
	}
	return c.exchange, nil
}

// Begin returns where to send the browser, and what it must bring back.
func (c *Company) Begin(ctx context.Context, returnTo string) (location string, attempt Attempt, err error) {
	provider, err := c.discover(ctx)
	if err != nil {
		return "", Attempt{}, err
	}
	attempt = Attempt{
		State: randomText(), Nonce: randomText(), Verifier: oauth2.GenerateVerifier(),
		ReturnTo: returnTo, ExpiresAt: c.now().Add(AttemptLifetime).Unix(),
	}
	return provider.oauth.AuthCodeURL(attempt.State, oidc.Nonce(attempt.Nonce), oauth2.S256ChallengeOption(attempt.Verifier)), attempt, nil
}

// Finish turns the callback into a person. With an error after the token was checked, the
// identity still names who it was.
func (c *Company) Finish(ctx context.Context, attempt Attempt, callback url.Values) (Identity, error) {
	if attempt.State == "" || subtle.ConstantTimeCompare([]byte(attempt.State), []byte(callback.Get("state"))) != 1 {
		return Identity{}, signInError(CodeExpired, "the callback belongs to no sign-in of this browser")
	}
	if c.now().Unix() >= attempt.ExpiresAt {
		return Identity{}, signInError(CodeExpired, "the sign-in took longer than %s", AttemptLifetime)
	}
	if callback.Get("error") != "" {
		return Identity{}, signInError(CodeRefused, "the provider answered %s", errorCode(callback.Get("error")))
	}
	provider, err := c.discover(ctx)
	if err != nil {
		return Identity{}, err
	}
	token, err := provider.oauth.Exchange(c.client(ctx), callback.Get("code"), oauth2.VerifierOption(attempt.Verifier))
	if err != nil {
		code := CodeUnavailable
		var answer *oauth2.RetrieveError
		if errors.As(err, &answer) && answer.Response != nil && answer.Response.StatusCode < http.StatusInternalServerError {
			code = CodeRefused
		}
		return Identity{}, &SignInError{Code: code, Cause: providerFailure("the token request", err)}
	}
	raw, _ := token.Extra("id_token").(string)
	if raw == "" {
		return Identity{}, signInError(CodeTokenInvalid, "the provider sent no ID token")
	}
	verified, err := provider.verifier.Verify(ctx, raw)
	if err != nil {
		if strings.Contains(err.Error(), "fetching keys") {
			return Identity{}, signInError(CodeUnavailable, "the signing keys of the provider could not be read (%s)", keysFailure(err))
		}
		return Identity{}, &SignInError{Code: CodeTokenInvalid, Cause: err}
	}
	if verified.Nonce != attempt.Nonce {
		return Identity{}, signInError(CodeTokenInvalid, "the ID token belongs to another sign-in")
	}
	// go-oidc does not ask for one, and everybody without a subject would be the same person.
	if verified.Subject == "" {
		return Identity{}, signInError(CodeTokenInvalid, "the ID token has no subject")
	}
	var claims map[string]json.RawMessage
	if err := verified.Claims(&claims); err != nil {
		return Identity{}, signInError(CodeTokenInvalid, "the claims of the ID token could not be read")
	}
	return c.identify(verified, claims)
}

func (c *Company) identify(token *oidc.IDToken, claims map[string]json.RawMessage) (Identity, error) {
	identity := Identity{Issuer: token.Issuer, Subject: token.Subject, Name: textClaim(claims["name"])}
	// Some providers send this as a text, and some never send it.
	if verified := strings.Trim(string(claims["email_verified"]), `"`); !strings.EqualFold(verified, "false") {
		identity.Email = textClaim(claims[c.cfg.EmailClaim])
	}
	groups, isPresent := listClaim(claims[c.cfg.GroupsClaim])
	if !isPresent {
		var elsewhere map[string]json.RawMessage
		_ = json.Unmarshal(claims["_claim_names"], &elsewhere)
		if _, isElsewhere := elsewhere[c.cfg.GroupsClaim]; isElsewhere {
			return identity, signInError(CodeGroupsOverage, "the person has more groups than the provider puts into a token")
		}
		return identity, signInError(CodeGroupsMissing, "the ID token has no claim %q", c.cfg.GroupsClaim)
	}
	identity.Groups = groups
	identity.Role = c.roleOf(groups)
	return identity, nil
}

func (c *Company) roleOf(groups []string) access.Role {
	for _, candidate := range []struct {
		role  access.Role
		names []string
	}{
		{access.RoleAdmin, c.cfg.AdminGroups},
		{access.RoleOperator, c.cfg.OperatorGroups},
		{access.RoleAuditor, c.cfg.AuditorGroups},
		{access.RoleUser, c.cfg.UserGroups},
	} {
		if slices.ContainsFunc(groups, func(group string) bool { return slices.Contains(candidate.names, group) }) {
			return candidate.role
		}
	}
	return ""
}

func textClaim(raw json.RawMessage) string {
	var text string
	_ = json.Unmarshal(raw, &text)
	return strings.TrimSpace(text)
}

// listClaim reads a list of texts, or a single one.
func listClaim(raw json.RawMessage) (values []string, isPresent bool) {
	if text := textClaim(raw); text != "" {
		return []string{text}, true
	}
	if err := json.Unmarshal(raw, &values); err != nil || values == nil {
		return nil, false
	}
	return values, true
}

var errorCodePattern = regexp.MustCompile(`^[a-z_]{1,64}$`)

// errorCode lets through only what looks like one of the codes that OAuth defines.
func errorCode(value string) string {
	if errorCodePattern.MatchString(value) {
		return value
	}
	return "an unknown error"
}

// providerFailure says what failed without the body of the provider's answer.
func providerFailure(step string, err error) error {
	var answer *oauth2.RetrieveError
	if errors.As(err, &answer) && answer.Response != nil {
		return fmt.Errorf("%s got HTTP %d, %s", step, answer.Response.StatusCode, errorCode(answer.ErrorCode))
	}
	var mismatch *oidc.IssuerMismatchError
	var connection *url.Error
	switch {
	case errors.As(err, &mismatch):
		return mismatch
	case errors.As(err, &connection):
		return fmt.Errorf("%s failed: %w", step, connection.Err)
	}
	// go-oidc starts the text of such an error with the HTTP status.
	status, _, _ := strings.Cut(err.Error(), ":")
	return fmt.Errorf("%s got an unusable answer (%s)", step, cmp.Or(statusPattern.FindString(status), "no HTTP error"))
}

var statusPattern = regexp.MustCompile(`^\d{3}\b`)

// keysPattern finds the HTTP status, the failed connection or the ended context. go-oidc gives
// only a text here, and after a status it repeats the provider's answer.
var keysPattern = regexp.MustCompile(`fetching keys (?:oidc: get keys failed:? )?(\d{3}\b|Get .*|context .*)`)

func keysFailure(err error) string {
	if found := keysPattern.FindStringSubmatch(err.Error()); found != nil {
		return found[1]
	}
	return "an unusable answer"
}

func randomText() string {
	value := make([]byte, 32)
	_, _ = rand.Read(value) // never fails, it ends the program instead
	return base64.RawURLEncoding.EncodeToString(value)
}
