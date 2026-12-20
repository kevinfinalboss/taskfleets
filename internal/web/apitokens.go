package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/kevinfinalboss/taskfleets/internal/config"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
	"github.com/kevinfinalboss/taskfleets/internal/tokens"
)

// TokensSecret holds the hashes of personal API tokens, in the namespace
// taskfleets runs in. Its Role, in config/rbac, names only this Secret.
const TokensSecret = "taskfleets-tokens"

// Limits on tokens.
const (
	maxTokensPerUser = 20
	maxTokenName     = 64
	// lastUsedEvery is how stale the last-used time may get before a
	// request writes it again.
	lastUsedEvery = time.Hour
)

// tokenRecord is one token in the Secret, under its id.
type tokenRecord struct {
	User      string     `json:"user"`
	Name      string     `json:"name"`
	Hash      string     `json:"hash"`
	CreatedAt time.Time  `json:"createdAt"`
	LastUsed  *time.Time `json:"lastUsed,omitempty"`
}

// APIToken is a token as its owner sees it: never the token itself.
type APIToken struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	CreatedAt time.Time  `json:"createdAt"`
	LastUsed  *time.Time `json:"lastUsed,omitempty"`
}

// NewTokenResponse carries a new token, shown this once.
type NewTokenResponse struct {
	APIToken
	Token string `json:"token"`
}

type viaTokenKey struct{}

func viaToken(r *http.Request) bool {
	v, _ := r.Context().Value(viaTokenKey{}).(bool)
	return v
}

func (s *Server) tokensEnabled() bool {
	return s.TokenNamespace != "" && s.Reader != nil && !s.Auth.Demo
}

// readTokens reads the Secret straight from the API server: secrets are
// never cached, so taskfleets does not watch every Secret in the cluster.
func (s *Server) readTokens(ctx context.Context) (*corev1.Secret, map[string]tokenRecord, error) {
	var sec corev1.Secret
	err := s.Reader.Get(ctx, client.ObjectKey{Namespace: s.TokenNamespace, Name: TokensSecret}, &sec)
	if apierrors.IsNotFound(err) {
		return nil, map[string]tokenRecord{}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	out := map[string]tokenRecord{}
	for id, raw := range sec.Data {
		var rec tokenRecord
		if json.Unmarshal(raw, &rec) == nil {
			out[id] = rec
		}
	}
	return &sec, out, nil
}

// writeTokens saves the records; a conflict means someone else wrote first.
func (s *Server) writeTokens(ctx context.Context, sec *corev1.Secret, recs map[string]tokenRecord) error {
	data := map[string][]byte{}
	for id, rec := range recs {
		b, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		data[id] = b
	}
	if sec == nil {
		return s.Client.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name: TokensSecret, Namespace: s.TokenNamespace,
				Labels: map[string]string{executor.LabelManagedBy: executor.ManagedBy},
			},
			Type: corev1.SecretTypeOpaque,
			Data: data,
		})
	}
	sec.Data = data
	return s.Client.Update(ctx, sec)
}

// changeTokens reads, changes and writes the records, again on conflicts.
func (s *Server) changeTokens(ctx context.Context, change func(map[string]tokenRecord) error) error {
	var err error
	for range 3 {
		sec, recs, rerr := s.readTokens(ctx)
		if rerr != nil {
			return rerr
		}
		if err = change(recs); err != nil {
			return err
		}
		err = s.writeTokens(ctx, sec, recs)
		if !apierrors.IsConflict(err) && !apierrors.IsAlreadyExists(err) {
			return err
		}
	}
	return err
}

// tokenUser is the user a Bearer token belongs to. Their role comes from
// the config as for a login, so a removed user's tokens stop working.
func (s *Server) tokenUser(ctx context.Context, token string) (config.User, bool) {
	if !s.tokensEnabled() {
		return config.User{}, false
	}
	id, err := tokens.ParseAPIToken(token)
	if err != nil {
		return config.User{}, false
	}
	_, recs, err := s.readTokens(ctx)
	if err != nil {
		logf.FromContext(ctx).Error(err, "reading API tokens")
		return config.User{}, false
	}
	rec, ok := recs[id]
	if !ok || !tokens.Matches(token, rec.Hash) {
		return config.User{}, false
	}
	user, ok := s.Auth.lookup(rec.User)
	if !ok {
		return config.User{}, false
	}
	if rec.LastUsed == nil || time.Since(*rec.LastUsed) > lastUsedEvery {
		now := time.Now().UTC().Truncate(time.Second)
		_ = s.changeTokens(ctx, func(recs map[string]tokenRecord) error {
			if r, ok := recs[id]; ok {
				r.LastUsed = &now
				recs[id] = r
			}
			return nil
		})
	}
	return user, true
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	if !s.tokenManagement(w, r) {
		return
	}
	_, recs, err := s.readTokens(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	out := []APIToken{}
	for id, rec := range recs {
		if rec.User == userOf(r).Name {
			out = append(out, APIToken{ID: id, Name: rec.Name, CreatedAt: rec.CreatedAt, LastUsed: rec.LastUsed})
		}
	}
	slices.SortFunc(out, func(a, b APIToken) int { return b.CreatedAt.Compare(a.CreatedAt) })
	writeJSON(w, http.StatusOK, out)
}

type newTokenRequest struct {
	Name string `json:"name"`
}

var errTooManyTokens = errors.New("you have too many tokens; delete some first")

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	if !s.tokenManagement(w, r) {
		return
	}
	var req newTokenRequest
	if !readJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > maxTokenName {
		writeError(w, http.StatusBadRequest, "give the token a name of up to 64 characters, such as what uses it")
		return
	}
	user := userOf(r).Name
	tok, id := tokens.NewAPIToken()
	rec := tokenRecord{User: user, Name: req.Name, Hash: tokens.Hash(tok), CreatedAt: time.Now().UTC().Truncate(time.Second)}
	err := s.changeTokens(r.Context(), func(recs map[string]tokenRecord) error {
		n := 0
		for _, x := range recs {
			if x.User == user {
				n++
			}
		}
		if n >= maxTokensPerUser {
			return errTooManyTokens
		}
		recs[id] = rec
		return nil
	})
	if errors.Is(err, errTooManyTokens) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	audit(r, "token-create", id, "ok", "name", req.Name)
	writeJSON(w, http.StatusCreated, NewTokenResponse{
		APIToken: APIToken{ID: id, Name: rec.Name, CreatedAt: rec.CreatedAt},
		Token:    tok,
	})
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request) {
	if !s.tokenManagement(w, r) {
		return
	}
	id := r.PathValue("id")
	user := userOf(r)
	found := false
	err := s.changeTokens(r.Context(), func(recs map[string]tokenRecord) error {
		rec, ok := recs[id]
		// admins can revoke anyone's token, such as one that leaked
		found = ok && (rec.User == user.Name || user.Role == config.RoleAdmin)
		if found {
			delete(recs, id)
		}
		return nil
	})
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "no such token")
		return
	}
	audit(r, "token-delete", id, "ok")
	w.WriteHeader(http.StatusNoContent)
}

// tokenManagement refuses token requests made with a token, so a leaked
// token cannot make more of itself, and when tokens are off.
func (s *Server) tokenManagement(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case !s.tokensEnabled():
		writeError(w, http.StatusNotFound, "API tokens are not available here")
		return false
	case viaToken(r):
		writeError(w, http.StatusForbidden, "log in to manage tokens; a token cannot")
		return false
	}
	return true
}
