package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	CookieName           = "omc_session"
	sessionVersion       = "v2" // the management key
	personSessionVersion = "v3" // a person
)

// How long a session lasts. An ordinary sign-in ends after a working day; an operator who ticks
// "keep me signed in" asked not to paste the key again for a month. The expiry is signed into the
// cookie, so the browser's own expiry is a convenience rather than the check, and rotating the
// management key still ends every session at once.
const (
	SessionLifetime           = 12 * time.Hour
	RememberedSessionLifetime = 30 * 24 * time.Hour
)

// ErrKeyRequired is returned when no CPA management key is configured. The
// application still starts so the UI can explain that CPA must be configured
// before anybody can sign in.
var ErrKeyRequired = errors.New("CPA management key is required")

// Session is what a valid cookie says. Whether a person's session still counts is not in it:
// that depends on their stored row.
type Session struct {
	PersonID  string // empty for the management key
	StartedAt int64  // Unix milliseconds, 0 for the management key
}

// Manager implements stateless sessions for the CPA management key and for people. Oh My CPA
// has no separate admin password: entering the management key in the UI is exactly how the
// bundled CPA panel works. The key never leaves the server process; the browser only
// receives an HMAC-signed, expiring cookie.
//
// The signing secret is derived from the management key, so rotating the key
// in CPA immediately invalidates every previously issued session.
type Manager struct {
	secret     []byte
	cookiePath string
	isSecure   bool
	now        func() time.Time
}

// New builds a session manager for the given CPA management key. The key must
// be non-empty, but its strength policy belongs to CPA, not here: keys like
// "admin" remain valid local credentials.
func New(managementKey, basePath, publicURL string) (*Manager, error) {
	managementKey = strings.TrimSpace(managementKey)
	if managementKey == "" {
		return nil, ErrKeyRequired
	}
	// HMAC-SHA256 over a fixed label: a dedicated signing secret without a
	// second configured value.
	mac := hmac.New(sha256.New, []byte(managementKey))
	mac.Write([]byte("oh-my-cpa session signing secret v2"))
	derived := mac.Sum(nil)
	return &Manager{
		secret:     derived,
		cookiePath: cookiePath(basePath),
		isSecure:   isHTTPS(publicURL),
		now:        time.Now,
	}, nil
}

// KeyMatches reports whether the provided password is the CPA management key.
func (m *Manager) KeyMatches(key string) bool {
	if m == nil {
		return false
	}
	provided := hmac.New(sha256.New, []byte(strings.TrimSpace(key)))
	provided.Write([]byte("oh-my-cpa session signing secret v2"))
	return subtle.ConstantTimeCompare(provided.Sum(nil), m.secret) == 1
}

// Issue opens a session for the management key.
func (m *Manager) Issue(w http.ResponseWriter, lifetime time.Duration) error {
	if m == nil {
		return ErrKeyRequired
	}
	expires := m.now().UTC().Add(lifetime)
	return m.issue(w, expires, sessionVersion, strconv.FormatInt(expires.Unix(), 10))
}

// IssuePerson opens a session for a person. Its lifetime never varies, so that the start of the
// session follows from its expiry.
func (m *Manager) IssuePerson(w http.ResponseWriter, personID string) error {
	if m == nil {
		return ErrKeyRequired
	}
	expires := m.now().UTC().Add(SessionLifetime)
	// Milliseconds: whole seconds would refuse a person who signs in again within the second
	// that ended their last session.
	return m.issue(w, expires, personSessionVersion, strconv.FormatInt(expires.UnixMilli(), 10), personID)
}

func (m *Manager) issue(w http.ResponseWriter, expires time.Time, version, expiry string, subject ...string) error {
	if len(m.secret) < 32 {
		return ErrKeyRequired
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return fmt.Errorf("generate session nonce: %w", err)
	}
	payload := strings.Join(append([]string{version, expiry, base64.RawURLEncoding.EncodeToString(nonce)}, subject...), ".")
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    payload + "." + base64.RawURLEncoding.EncodeToString(m.sign(payload)),
		Path:     m.cookiePath,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   m.isSecure,
		Expires:  expires,
	})
	w.Header().Add("Cache-Control", "no-store")
	return nil
}

func (m *Manager) Clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     m.cookiePath,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   m.isSecure,
		Expires:  time.Unix(0, 0),
	})
	w.Header().Add("Cache-Control", "no-store")
}

// Session reads the cookie of a request. It does not say who may do what: ask the handler's
// actorOf for that.
func (m *Manager) Session(request *http.Request) (Session, bool) {
	if m == nil || len(m.secret) < 32 || request == nil {
		return Session{}, false
	}
	cookie, err := request.Cookie(CookieName)
	if err != nil {
		return Session{}, false
	}
	end := strings.LastIndexByte(cookie.Value, '.')
	if end < 0 {
		return Session{}, false
	}
	payload := cookie.Value[:end]
	signature, err := base64.RawURLEncoding.DecodeString(cookie.Value[end+1:])
	if err != nil || !verifyHMAC(m.secret, payload, signature) {
		return Session{}, false
	}
	parts := strings.Split(payload, ".")
	if len(parts) < 3 {
		return Session{}, false
	}
	expires, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return Session{}, false
	}
	now := m.now().UTC()
	switch {
	case parts[0] == sessionVersion && len(parts) == 3:
		return Session{}, now.Unix() < expires
	case parts[0] == personSessionVersion && len(parts) == 4 && parts[3] != "":
		return Session{PersonID: parts[3], StartedAt: expires - SessionLifetime.Milliseconds()}, now.UnixMilli() < expires
	}
	return Session{}, false
}

// IsSecure says whether browsers reach the console over HTTPS.
func (m *Manager) IsSecure() bool { return m.isSecure }

// Seal signs a value that the browser keeps for the server. It does not hide it. The purpose
// keeps one kind of value from being accepted as another, or as a session.
func (m *Manager) Seal(purpose string, value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(encoded)
	return payload + "." + base64.RawURLEncoding.EncodeToString(m.sign(purpose+"\x00"+payload)), nil
}

// Open reads what Seal made for the same purpose, and nothing else.
func (m *Manager) Open(purpose, sealed string, value any) bool {
	payload, encodedSignature, _ := strings.Cut(sealed, ".")
	signature, err := base64.RawURLEncoding.DecodeString(encodedSignature)
	if err != nil || !verifyHMAC(m.secret, purpose+"\x00"+payload, signature) {
		return false
	}
	encoded, err := base64.RawURLEncoding.DecodeString(payload)
	return err == nil && json.Unmarshal(encoded, value) == nil
}

func (m *Manager) sign(payload string) []byte {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}

func verifyHMAC(secret []byte, payload string, signature []byte) bool {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payload))
	return subtle.ConstantTimeCompare(mac.Sum(nil), signature) == 1
}

func cookiePath(basePath string) string {
	basePath = strings.TrimSpace(basePath)
	if basePath == "" {
		return "/"
	}
	if !strings.HasPrefix(basePath, "/") {
		basePath = "/" + basePath
	}
	return strings.TrimRight(basePath, "/") + "/"
}

func isHTTPS(publicURL string) bool {
	if strings.TrimSpace(publicURL) == "" {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(publicURL))
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Scheme, "https")
}

// CapabilityIdentity binds pending external operations to the configured authority without retaining its credential.
func (m *Manager) CapabilityIdentity() string {
	if m == nil {
		return ""
	}
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte("oh-my-cpa capability authority"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
