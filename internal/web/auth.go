package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/kevinfinalboss/taskfleets/internal/config"
)

const (
	sessionCookie = "taskfleets_session"
	sessionTTL    = 12 * time.Hour
	visitor       = "visitor"
)

// Auth checks logins against the configured users and signs session cookies.
// In demo mode there is no login: everyone is the visitor, an admin.
type Auth struct {
	Demo bool

	users     []config.User
	adminName string
	adminPass string
	key       []byte
	now       func() time.Time
}

// a hash to compare against when the user does not exist, so both cases take
// the same time
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("taskfleets-no-such-user"), 12)

// NewAuth builds the authenticator from the configured users, plus an admin
// whose password comes from the environment, if set. Without a session key, a
// random one is made, so sessions end when the process restarts.
func NewAuth(users []config.User, adminName, adminPassword string, sessionKey []byte, demo bool) (*Auth, error) {
	if !demo && len(users) == 0 && adminPassword == "" {
		return nil, errors.New("add users to the config file, set TASKFLEETS_ADMIN_PASSWORD, or run with --demo")
	}
	if adminPassword != "" {
		for _, u := range users {
			if u.Name == adminName {
				return nil, fmt.Errorf("user %q is both in the config file and set by TASKFLEETS_ADMIN_PASSWORD", adminName)
			}
		}
	}
	if len(sessionKey) == 0 {
		sessionKey = make([]byte, 32)
		if _, err := rand.Read(sessionKey); err != nil {
			return nil, err
		}
	}
	return &Auth{Demo: demo, users: users, adminName: adminName, adminPass: adminPassword, key: sessionKey, now: time.Now}, nil
}

// Check returns the user if the credentials are right.
func (a *Auth) Check(username, password string) (config.User, bool) {
	if a.adminPass != "" && subtle.ConstantTimeCompare([]byte(username), []byte(a.adminName)) == 1 {
		if subtle.ConstantTimeCompare([]byte(password), []byte(a.adminPass)) == 1 {
			return config.User{Name: a.adminName, Role: config.RoleAdmin}, true
		}
		return config.User{}, false
	}
	u, found := a.lookup(username)
	hash := dummyHash
	if found {
		hash = []byte(u.PasswordHash)
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil || !found {
		return config.User{}, false
	}
	return u, true
}

func (a *Auth) lookup(name string) (config.User, bool) {
	if a.adminPass != "" && name == a.adminName {
		return config.User{Name: a.adminName, Role: config.RoleAdmin}, true
	}
	for _, u := range a.users {
		if u.Name == name {
			return u, true
		}
	}
	return config.User{}, false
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

// User returns who made the request; ok is false when nobody is logged in.
// The role is read from the config at each request, so changes apply at once
// and removed users are logged out.
func (a *Auth) User(r *http.Request) (config.User, bool) {
	if a.Demo {
		return config.User{Name: visitor, Role: config.RoleAdmin}, true
	}
	name := a.session(r)
	if name == "" {
		return config.User{}, false
	}
	return a.lookup(name)
}

func (a *Auth) session(r *http.Request) string {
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
