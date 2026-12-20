// Package github talks to GitHub as a GitHub App: it reads private
// repositories and opens pull requests for edits made in the UI.
package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultAPI is GitHub's REST API.
const DefaultAPI = "https://api.github.com"

// ErrNotFound is a repository, branch or file that does not exist, or that
// the App cannot see.
var ErrNotFound = errors.New("not found on GitHub")

// App is a GitHub App installed on the repositories taskfleets reads.
type App struct {
	ID  int64
	key *rsa.PrivateKey
	// API is the REST API base URL; tests point it elsewhere.
	API  string
	HTTP *http.Client
	now  func() time.Time

	mu     sync.Mutex
	tokens map[string]token // by owner/repo
}

type token struct {
	value   string
	expires time.Time
}

// NewApp parses the App's private key, as GitHub gives it in PEM.
func NewApp(id int64, privateKeyPEM string) (*App, error) {
	block, _ := pem.Decode([]byte(privateKeyPEM))
	if block == nil {
		return nil, errors.New("the GitHub App private key is not PEM")
	}
	var key *rsa.PrivateKey
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		key = k
	} else if k8, err2 := x509.ParsePKCS8PrivateKey(block.Bytes); err2 == nil {
		rk, ok := k8.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("the GitHub App private key is not an RSA key")
		}
		key = rk
	} else {
		return nil, fmt.Errorf("reading the GitHub App private key: %w", err)
	}
	return &App{ID: id, key: key, API: DefaultAPI, HTTP: &http.Client{Timeout: 30 * time.Second},
		now: time.Now, tokens: map[string]token{}}, nil
}

// jwt signs the short-lived token that authenticates the App itself.
func (a *App) jwt() (string, error) {
	now := a.now()
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{
		// a minute back, for clocks that run ahead of GitHub's
		"iat": now.Add(-time.Minute).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": strconv.FormatInt(a.ID, 10),
	})
	unsigned := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return unsigned + "." + enc.EncodeToString(sig), nil
}

// Repo is an owner/name pair.
type Repo struct{ Owner, Name string }

func (r Repo) String() string { return r.Owner + "/" + r.Name }

// ParseURL reads a https://github.com/owner/repo URL.
func ParseURL(raw string) (Repo, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" {
		return Repo{}, fmt.Errorf("%q is not a https://github.com/owner/repo URL", raw)
	}
	parts := strings.Split(strings.Trim(strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git"), "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return Repo{}, fmt.Errorf("%q is not a https://github.com/owner/repo URL", raw)
	}
	return Repo{Owner: parts[0], Name: parts[1]}, nil
}

// Token is an installation token for the repository, cached until shortly
// before it expires.
func (a *App) Token(ctx context.Context, repo Repo) (string, error) {
	a.mu.Lock()
	t, ok := a.tokens[repo.String()]
	a.mu.Unlock()
	if ok && a.now().Before(t.expires.Add(-5*time.Minute)) {
		return t.value, nil
	}
	jwt, err := a.jwt()
	if err != nil {
		return "", err
	}
	var inst struct {
		ID int64 `json:"id"`
	}
	if err := a.call(ctx, "Bearer "+jwt, http.MethodGet, "/repos/"+repo.String()+"/installation", nil, &inst); err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", fmt.Errorf("the taskfleets GitHub App is not installed on %s", repo)
		}
		return "", err
	}
	var tok struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	body := map[string]any{"repositories": []string{repo.Name}}
	if err := a.call(ctx, "Bearer "+jwt, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", inst.ID), body, &tok); err != nil {
		return "", err
	}
	a.mu.Lock()
	a.tokens[repo.String()] = token{value: tok.Token, expires: tok.ExpiresAt}
	a.mu.Unlock()
	return tok.Token, nil
}

// APIError is an error answer from GitHub.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("GitHub answered %d: %s", e.Status, e.Message) }

func (a *App) call(ctx context.Context, auth, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(a.API, "/")+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := a.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if res.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(b, &e)
		if e.Message == "" {
			e.Message = http.StatusText(res.StatusCode)
		}
		return &APIError{Status: res.StatusCode, Message: e.Message}
	}
	if out != nil && len(b) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

// repoCall calls the API with the repository's installation token.
func (a *App) repoCall(ctx context.Context, repo Repo, method, path string, in, out any) error {
	tok, err := a.Token(ctx, repo)
	if err != nil {
		return err
	}
	return a.call(ctx, "token "+tok, method, "/repos/"+repo.String()+path, in, out)
}
