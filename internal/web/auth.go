package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	sessionCookie = "taskfleets_session"
	sessionTTL    = 12 * time.Hour
	visitor       = "visitor"
)

// Auth checks the single admin account and signs session cookies. In demo
// mode there is no login: everyone is the visitor.
type Auth struct {
	Username string
	Password string
	Demo     bool
	key      []byte
	now      func() time.Time
}

// NewAuth builds the authenticator. Without a session key, a random one is
// made, so sessions end when the process restarts.
func NewAuth(username, password string, sessionKey []byte, demo bool) (*Auth, error) {
	if !demo && password == "" {
		return nil, errors.New("set an admin password (TASKFLEETS_ADMIN_PASSWORD) or run with --demo")
	}
	if len(sessionKey) == 0 {
		sessionKey = make([]byte, 32)
		if _, err := rand.Read(sessionKey); err != nil {
			return nil, err
		}
	}
	return &Auth{Username: username, Password: password, Demo: demo, key: sessionKey, now: time.Now}, nil
}

// Check reports whether the credentials are the admin's, in constant time.
func (a *Auth) Check(username, password string) bool {
	userOK := subtle.ConstantTimeCompare([]byte(username), []byte(a.Username)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(password), []byte(a.Password)) == 1
	return userOK && passOK
}

// Issue writes a signed session cookie for the user.
func (a *Auth) Issue(w http.ResponseWriter, r *http.Request, user string) {
	expires := a.now().Add(sessionTTL)
	payload := base64.RawURLEncoding.EncodeToString([]byte(user + "|" + strconv.FormatInt(expires.Unix(), 10)))
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    payload + "." + a.sign(payload),
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   secureRequest(r),
		SameSite: http.SameSiteStrictMode,
	})
}

// Clear removes the session cookie.
func (a *Auth) Clear(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteStrictMode,
	})
}

// User returns who made the request, or "" when nobody is logged in.
func (a *Auth) User(r *http.Request) string {
	if a.Demo {
		return visitor
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	payload, sig, ok := strings.Cut(c.Value, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(a.sign(payload))) {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return ""
	}
	user, exp, ok := strings.Cut(string(raw), "|")
	if !ok {
		return ""
	}
	unix, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || a.now().Unix() > unix {
		return ""
	}
	return user
}

func (a *Auth) sign(payload string) string {
	mac := hmac.New(sha256.New, a.key)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func secureRequest(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}
