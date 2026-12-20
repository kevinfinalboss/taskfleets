package github

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// BranchPrefix starts the name of every branch taskfleets pushes, so it can
// find its own pull requests.
const BranchPrefix = "taskfleets/"

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// BranchSHA is the commit a branch points to.
func (a *App) BranchSHA(ctx context.Context, repo Repo, branch string) (string, error) {
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	err := a.repoCall(ctx, repo, http.MethodGet, "/git/ref/heads/"+escapePath(branch), nil, &ref)
	return ref.Object.SHA, err
}

// CreateBranch makes a branch at a commit.
func (a *App) CreateBranch(ctx context.Context, repo Repo, branch, sha string) error {
	return a.repoCall(ctx, repo, http.MethodPost, "/git/refs", map[string]string{"ref": "refs/heads/" + branch, "sha": sha}, nil)
}

// File is a file's content and its blob SHA, which updates need.
type File struct {
	Content []byte
	SHA     string
}

// GetFile reads a file at a branch. A missing file is ErrNotFound.
func (a *App) GetFile(ctx context.Context, repo Repo, path, branch string) (File, error) {
	var f struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
		SHA      string `json:"sha"`
		Type     string `json:"type"`
	}
	err := a.repoCall(ctx, repo, http.MethodGet, "/contents/"+escapePath(path)+"?ref="+url.QueryEscape(branch), nil, &f)
	if err != nil {
		return File{}, err
	}
	if f.Type != "file" || f.Encoding != "base64" {
		return File{}, errors.New(path + " is not a file")
	}
	b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
	return File{Content: b, SHA: f.SHA}, err
}

// PutFile commits a file to a branch; sha is the blob being replaced, or
// empty for a new file.
func (a *App) PutFile(ctx context.Context, repo Repo, path, branch, message string, content []byte, sha string) error {
	body := map[string]string{
		"message": message,
		"content": base64.StdEncoding.EncodeToString(content),
		"branch":  branch,
	}
	if sha != "" {
		body["sha"] = sha
	}
	return a.repoCall(ctx, repo, http.MethodPut, "/contents/"+escapePath(path), body, nil)
}

// PullRequest is a pull request on GitHub.
type PullRequest struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"html_url"`
	Body   string `json:"body"`
	Head   struct {
		Ref string `json:"ref"`
	} `json:"head"`
}

// OpenPullRequest opens a pull request from head into base.
func (a *App) OpenPullRequest(ctx context.Context, repo Repo, head, base, title, body string) (PullRequest, error) {
	var pr PullRequest
	err := a.repoCall(ctx, repo, http.MethodPost, "/pulls",
		map[string]any{"title": title, "head": head, "base": base, "body": body, "maintainer_can_modify": true}, &pr)
	return pr, err
}

// OpenPullRequests lists the open pull requests into base that taskfleets
// opened.
func (a *App) OpenPullRequests(ctx context.Context, repo Repo, base string) ([]PullRequest, error) {
	var all []PullRequest
	if err := a.repoCall(ctx, repo, http.MethodGet, "/pulls?state=open&per_page=100&base="+url.QueryEscape(base), nil, &all); err != nil {
		return nil, err
	}
	out := all[:0]
	for _, pr := range all {
		if strings.HasPrefix(pr.Head.Ref, BranchPrefix) {
			out = append(out, pr)
		}
	}
	return out, nil
}

var authorMarker = regexp.MustCompile(`<!-- taskfleets-author: ([A-Za-z0-9._@-]+) -->`)

// AuthorMarker records in a pull request body who asked for it.
func AuthorMarker(user string) string { return "<!-- taskfleets-author: " + user + " -->" }

// AuthorOf reads the user AuthorMarker recorded, if any.
func AuthorOf(body string) string {
	if m := authorMarker.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	return ""
}
