package api

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/auth"
	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
	"github.com/oh-my-cpa/oh-my-cpa/internal/security"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

const (
	signInCookie      = "omc_sign_in"       // what the browser brings back from the provider
	signInErrorCookie = "omc_sign_in_error" // why it came back without a session

	companyStartPath    = "/api/auth/oidc/start"
	companyCallbackPath = "/api/auth/oidc/callback"

	// Browsers drop a cookie above 4096 bytes, and both limits keep one well below.
	maxReturnToBytes    = 1024
	maxErrorGroupsBytes = 2048
)

// SignInErrorDTO says why a company sign-in ended without a session.
type SignInErrorDTO struct {
	Code string `json:"code"`
	// Groups are the first ones the provider sent, when none of them has a role.
	Groups []string `json:"groups,omitempty"`
}

func (h *Handler) setUpCompanySignIn() {
	if h.cfg.Company == nil || h.auth == nil {
		return
	}
	h.companySlots = make(chan struct{}, 4)
	h.companyLimiter = newLoginLimiter()
	h.company = auth.NewCompany(*h.cfg.Company, publicConsoleURL(h.cfg, companyCallbackPath), func() http.RoundTripper {
		if h.outboundTransport == nil {
			return http.DefaultTransport
		}
		return h.outboundTransport
	})
}

// publicConsoleURL never looks at the request: its Host is the visitor's to choose.
func publicConsoleURL(cfg config.Config, path string) string {
	public, err := url.Parse(cfg.PublicURL)
	if err != nil {
		return ""
	}
	return public.Scheme + "://" + public.Host + strings.TrimRight(cfg.BasePath, "/") + path
}

// companySignInURL has the public address, because the cookie of a sign-in belongs to one host
// and the provider returns to that one.
func companySignInURL(cfg config.Config) string {
	if cfg.Company == nil {
		return ""
	}
	return publicConsoleURL(cfg, companyStartPath)
}

// consoleReturnPath accepts a path of the console's own pages, and gives the first page for
// everything else. A browser drops tabs and resolves dots before it follows an address.
func consoleReturnPath(basePath, value string) string {
	base := strings.TrimRight(basePath, "/")
	parsed, err := url.Parse(value)
	if err != nil || len(value) > maxReturnToBytes || parsed.IsAbs() || parsed.Host != "" || strings.HasPrefix(value, "//") ||
		strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r == 0x7f || r == '\\' }) ||
		slices.ContainsFunc(strings.Split(parsed.Path, "/"), func(part string) bool { return part == "." || part == ".." }) {
		return base + "/"
	}
	page, isInside := strings.CutPrefix(parsed.Path, base)
	if !isInside || (page != "" && page[0] != '/') || (page == "" && base == "") || page == "/api" || strings.HasPrefix(page, "/api/") {
		return base + "/"
	}
	return value
}

func (h *Handler) setSignInCookie(writer http.ResponseWriter, name, path, value string, lifetime time.Duration, sameSite http.SameSite) {
	cookie := &http.Cookie{
		Name: name, Value: value, Path: strings.TrimRight(h.cfg.BasePath, "/") + path,
		HttpOnly: true, Secure: h.auth.IsSecure(), SameSite: sameSite, MaxAge: int(lifetime.Seconds()),
	}
	if value == "" {
		cookie.MaxAge = -1
	}
	http.SetCookie(writer, cookie)
}

func (h *Handler) setAttemptCookie(writer http.ResponseWriter, value string) {
	// The provider is another site, and a browser does not send a Strict cookie on the way back.
	h.setSignInCookie(writer, signInCookie, "/api/auth/oidc/", value, auth.AttemptLifetime, http.SameSiteLaxMode)
}

func (h *Handler) setSignInErrorCookie(writer http.ResponseWriter, value string) {
	h.setSignInCookie(writer, signInErrorCookie, "/api/auth/", value, time.Minute, http.SameSiteStrictMode)
}

// @Summary Start a company sign-in
// @Description Send the browser to the OpenID Connect provider. The return address must be a page of this console.
// @Tags Auth
// @Param return_to query string false "Console path to open afterwards"
// @Success 302 {string} string "Redirect to the provider"
// @Success 303 {string} string "Redirect to the console, which then shows why the sign-in could not start"
// @Failure 404 {object} ErrorResponseDTO
// @Router /auth/oidc/start [get]
func (h *Handler) startCompanySignIn(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if h.company == nil {
		writeError(writer, http.StatusNotFound, "company sign-in is not set up")
		return
	}
	returnTo := consoleReturnPath(h.cfg.BasePath, request.URL.Query().Get("return_to"))
	location, attempt, err := h.company.Begin(request.Context(), returnTo)
	if err != nil {
		h.refuseCompanySignIn(writer, request, returnTo, err, auth.Identity{})
		return
	}
	sealed, err := h.auth.Seal(signInCookie, attempt)
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	h.setAttemptCookie(writer, sealed)
	http.Redirect(writer, request, location, http.StatusFound)
}

// @Summary Complete a company sign-in
// @Description Receive the answer of the OpenID Connect provider and open a session. The page it returns leads to the console.
// @Tags Auth
// @Produce html
// @Param state query string true "State of the sign-in"
// @Param code query string false "Authorization code"
// @Param error query string false "Error code of the provider"
// @Success 200 {string} string "Signed in, and the page leads to the console"
// @Success 303 {string} string "Redirect to the console, which then shows why the sign-in failed"
// @Failure 404 {object} ErrorResponseDTO
// @Router /auth/oidc/callback [get]
func (h *Handler) finishCompanySignIn(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if h.company == nil {
		writeError(writer, http.StatusNotFound, "company sign-in is not set up")
		return
	}
	// Discovery, the token and the keys can each take the provider ten seconds.
	if err := http.NewResponseController(writer).SetWriteDeadline(time.Now().Add(time.Minute)); err != nil {
		h.logger.Warn("company sign-in response deadline not applied", "error", err)
	}
	ctx, cancel := context.WithTimeout(request.Context(), 45*time.Second)
	defer cancel()

	callback := request.URL.Query()
	returnTo := consoleReturnPath(h.cfg.BasePath, "")
	var attempt auth.Attempt
	if cookie, err := request.Cookie(signInCookie); err == nil && h.auth.Open(signInCookie, cookie.Value, &attempt) && attempt.State == callback.Get("state") {
		// Another state belongs to a second sign-in in this browser, which keeps its cookie.
		h.setAttemptCookie(writer, "")
		returnTo = attempt.ReturnTo
	}
	select {
	case h.companySlots <- struct{}{}:
		defer func() { <-h.companySlots }()
	case <-ctx.Done():
		h.refuseCompanySignIn(writer, request, returnTo, &auth.SignInError{Code: auth.CodeUnavailable, Cause: ctx.Err()}, auth.Identity{})
		return
	}
	identity, err := h.company.Finish(ctx, attempt, callback)
	if err == nil || identity.Subject != "" {
		err = h.admitPerson(writer, request.WithContext(ctx), identity, err)
	}
	if err != nil {
		h.refuseCompanySignIn(writer, request, returnTo, err, identity)
		return
	}
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	// A redirect would still count as coming from the provider's site, and the browser would
	// keep the new Strict cookie to itself. A page that leads on starts anew.
	target := html.EscapeString(returnTo)
	_, _ = writer.Write([]byte(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Oh My CPA</title>` +
		`<meta http-equiv="refresh" content="0;url=` + target + `"></head><body><a href="` + target + `">Continue</a></body></html>`))
}

// admitPerson opens a session for somebody the provider named, or records why not. The token
// can have named them and still not say enough, which is the failure it gets.
func (h *Handler) admitPerson(writer http.ResponseWriter, request *http.Request, identity auth.Identity, failure error) error {
	if h.people == nil {
		return &auth.SignInError{Code: auth.CodeInternal, Cause: errors.New("the people could not be loaded at the start")}
	}
	id := access.PersonID(identity.Issuer, identity.Subject)
	ip := security.MaskIP(resolveClientIP(request, h.trustedProxies))
	record := func(request *http.Request, result string, details map[string]any) error {
		details["ip"], details["method"] = ip, "company"
		return h.recordAudit(request, "auth.login", "auth", id, result, details)
	}

	// Without a groups claim there is no role either, and the open sessions of the person end.
	// Too many groups say nothing about the role.
	if auth.CodeOf(failure) != auth.CodeGroupsOverage {
		isLinked := false
		_, err := h.people.SignIn(request.Context(), access.Person{
			Issuer: identity.Issuer, Subject: identity.Subject, Email: identity.Email, Name: identity.Name, Role: identity.Role,
			Settings: h.company.Settings(),
		}, h.gatewayCaller(identity.Email), func(person access.Person) error {
			actor := access.Actor{Kind: access.KindPerson, ID: person.ID, Role: person.Role, Name: person.Name}
			details := map[string]any{}
			if known, _ := h.people.Person(person.ID); !slices.Equal(person.Callers, known.Callers) {
				isLinked = true
				details["gateway_linked"] = true
			}
			return record(request.WithContext(access.WithActor(request.Context(), actor)), "success", details)
		})
		if err == nil && isLinked {
			h.repo.CallerNamesChanged()
		}
		switch {
		case errors.Is(err, access.ErrPersonDisabled):
			failure = &auth.SignInError{Code: auth.CodePersonDisabled, Cause: err}
		case errors.Is(err, access.ErrNoRole) && failure == nil:
			failure = &auth.SignInError{Code: auth.CodeNoRole, Cause: err}
		case err != nil && !errors.Is(err, access.ErrNoRole):
			_ = record(request, "failure", map[string]any{"code": auth.CodeInternal})
			return &auth.SignInError{Code: auth.CodeInternal, Cause: err}
		}
	}
	if failure != nil {
		if h.companyLimiter.isLocked(id) {
			return &auth.SignInError{Code: auth.CodeTooManyAttempts, Cause: errors.New("the person failed too often")}
		}
		h.companyLimiter.recordFailure(id)
		_ = record(request, "failure", map[string]any{"code": auth.CodeOf(failure)})
		return failure
	}
	h.companyLimiter.reset(id)
	if err := h.auth.IssuePerson(writer, id); err != nil {
		return &auth.SignInError{Code: auth.CodeInternal, Cause: err}
	}
	return nil
}

// gatewayCaller names the requests that the Claude apps gateway sends for an email. It is empty
// when there is nothing to link.
func (h *Handler) gatewayCaller(email string) string {
	// An email that reads like a subject would name somebody else, and the plugin refuses it too.
	if strings.HasPrefix(usage.GatewayCallerName(email), "subject:") {
		return ""
	}
	id, err := h.operationsService().GatewayCallerID(email)
	if err != nil {
		h.logger.Warn("the gateway requests of a person could not be linked", "error", err)
		return ""
	}
	return id
}

// refuseCompanySignIn returns to the console, whose next session check says what went wrong.
// The address and the log never name a group.
func (h *Handler) refuseCompanySignIn(writer http.ResponseWriter, request *http.Request, returnTo string, failure error, identity auth.Identity) {
	reply := SignInErrorDTO{Code: auth.CodeOf(failure)}
	if reply.Code == auth.CodeNoRole {
		reply.Groups = firstGroups(identity.Groups)
	}
	isKnown := identity.Subject != ""
	// Anybody can cause a failure before the provider named a person, so those are not all logged.
	now := h.now().UnixMilli()
	last := h.companyLoggedAt.Load()
	if isKnown || (reply.Code != auth.CodeExpired && now-last >= 10_000 && h.companyLoggedAt.CompareAndSwap(last, now)) {
		h.logger.Warn("company sign-in failed", "code", reply.Code, "error", failure)
	}
	if sealed, err := h.auth.Seal(signInErrorCookie, reply); err == nil {
		h.setSignInErrorCookie(writer, sealed)
	}
	http.Redirect(writer, request, returnTo, http.StatusSeeOther)
}

func firstGroups(groups []string) []string {
	var first []string
	size := 0
	for _, group := range groups[:min(len(groups), 20)] {
		if name := []rune(group); len(name) > 64 {
			group = string(name[:64])
		}
		encoded, _ := json.Marshal(group)
		if size += len(encoded); size > maxErrorGroupsBytes {
			break
		}
		first = append(first, group)
	}
	return first
}

// takeSignInError returns what refuseCompanySignIn left, once.
func (h *Handler) takeSignInError(writer http.ResponseWriter, request *http.Request) *SignInErrorDTO {
	cookie, err := request.Cookie(signInErrorCookie)
	if err != nil || h.auth == nil {
		return nil
	}
	h.setSignInErrorCookie(writer, "")
	var reply SignInErrorDTO
	if !h.auth.Open(signInErrorCookie, cookie.Value, &reply) {
		return nil
	}
	return &reply
}
