package github

import (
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
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newKey(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k, string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
}

// fakeGitHub answers the few endpoints the App uses.
func fakeGitHub(t *testing.T, key *rsa.PublicKey, tokenCalls *atomic.Int32) *httptest.Server {
	mux := http.NewServeMux()
	checkJWT := func(w http.ResponseWriter, r *http.Request) bool {
		parts := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
		if len(parts) != 3 {
			http.Error(w, `{"message":"bad jwt"}`, http.StatusUnauthorized)
			return false
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig) != nil {
			http.Error(w, `{"message":"bad signature"}`, http.StatusUnauthorized)
			return false
		}
		claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
		if !strings.Contains(string(claims), `"iss":"42"`) {
			http.Error(w, `{"message":"bad issuer"}`, http.StatusUnauthorized)
			return false
		}
		return true
	}
	mux.HandleFunc("GET /repos/acme/runbooks/installation", func(w http.ResponseWriter, r *http.Request) {
		if checkJWT(w, r) {
			_, _ = w.Write([]byte(`{"id":7}`))
		}
	})
	mux.HandleFunc("GET /repos/acme/other/installation", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"Not Found"}`, 404)
	})
	mux.HandleFunc("POST /app/installations/7/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		if !checkJWT(w, r) {
			return
		}
		tokenCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "ghs_test", "expires_at": time.Now().Add(time.Hour)})
	})
	authed := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "token ghs_test" {
				http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /repos/acme/runbooks/contents/ops/hello.yaml", authed(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ref") != "main" {
			t.Errorf("ref = %q", r.URL.Query().Get("ref"))
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"type": "file", "encoding": "base64", "sha": "blob1",
			"content": base64.StdEncoding.EncodeToString([]byte("kind: Runbook\n"))[:8] + "\n" + base64.StdEncoding.EncodeToString([]byte("kind: Runbook\n"))[8:],
		})
	}))
	mux.HandleFunc("GET /repos/acme/runbooks/pulls", authed(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"number":1,"title":"mine","head":{"ref":"taskfleets/ana/x"}},{"number":2,"title":"theirs","head":{"ref":"feature"}}]`))
	}))
	mux.HandleFunc("PUT /repos/acme/runbooks/contents/ops/new.yaml", authed(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["branch"] != "taskfleets/x" || body["sha"] != "" {
			t.Errorf("put body = %v", body)
		}
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{}`))
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestAppTokensFilesAndPullRequests(t *testing.T) {
	key, pemKey := newKey(t)
	var calls atomic.Int32
	srv := fakeGitHub(t, &key.PublicKey, &calls)
	app, err := NewApp(42, pemKey)
	if err != nil {
		t.Fatal(err)
	}
	app.API = srv.URL
	ctx := context.Background()
	repo := Repo{"acme", "runbooks"}

	f, err := app.GetFile(ctx, repo, "ops/hello.yaml", "main")
	if err != nil || string(f.Content) != "kind: Runbook\n" || f.SHA != "blob1" {
		t.Fatalf("file = %q %q %v", f.Content, f.SHA, err)
	}
	prs, err := app.OpenPullRequests(ctx, repo, "main")
	if err != nil || len(prs) != 1 || prs[0].Number != 1 {
		t.Fatalf("prs = %+v %v", prs, err)
	}
	if err := app.PutFile(ctx, repo, "ops/new.yaml", "taskfleets/x", "add", []byte("x"), ""); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Errorf("the token should be fetched once and cached, got %d", calls.Load())
	}
	if _, err := app.Token(ctx, Repo{"acme", "other"}); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("not installed: %v", err)
	}
	if _, err := app.GetFile(ctx, repo, "missing.yaml", "main"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing file: %v", err)
	}
}

func TestParseURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/acme/runbooks":      "acme/runbooks",
		"https://github.com/acme/runbooks.git":  "acme/runbooks",
		"https://github.com/acme/runbooks/":     "acme/runbooks",
		"http://github.com/acme/runbooks":       "",
		"https://gitlab.com/acme/runbooks":      "",
		"https://github.com/acme":               "",
		"https://github.com/acme/runbooks/tree": "",
	} {
		r, err := ParseURL(in)
		if want == "" && err == nil || want != "" && (err != nil || r.String() != want) {
			t.Errorf("ParseURL(%q) = %v, %v", in, r, err)
		}
	}
}

func TestNewAppRejectsBadKeys(t *testing.T) {
	if _, err := NewApp(1, "not pem"); err == nil {
		t.Error("want an error")
	}
}
