// Package gitsync reads runbooks from a Git repository and turns them into
// the objects a GitSource applies.
package gitsync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/go-git/go-billy/v5/memfs"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"
)

// Limits keep a huge or hostile repository from exhausting the controller.
const (
	MaxFiles    = 1000
	MaxFileSize = 1 << 20
)

// File is a YAML file of the repository.
type File struct {
	// Path from the repository root.
	Path    string
	Content []byte
}

// Fetcher reads repositories over HTTPS. Token, when set, gives the
// credentials for private repositories.
type Fetcher struct {
	Token func(ctx context.Context, url string) (string, error)
}

func (f *Fetcher) auth(ctx context.Context, url string) (transport.AuthMethod, error) {
	if f.Token == nil {
		return nil, nil
	}
	tok, err := f.Token(ctx, url)
	if err != nil {
		return nil, err
	}
	if tok == "" {
		return nil, nil
	}
	return &githttp.BasicAuth{Username: "x-access-token", Password: tok}, nil
}

// Read clones the tip of a branch and returns its commit and the YAML files
// under dir.
func (f *Fetcher) Read(ctx context.Context, url, branch, dir string) (string, []File, error) {
	auth, err := f.auth(ctx, url)
	if err != nil {
		return "", nil, err
	}
	fs := memfs.New()
	repo, err := git.CloneContext(ctx, memory.NewStorage(), fs, &git.CloneOptions{
		URL:           url,
		Auth:          auth,
		ReferenceName: plumbing.NewBranchReferenceName(branch),
		SingleBranch:  true,
		Depth:         1,
		Tags:          git.NoTags,
	})
	if err != nil {
		if errors.Is(err, transport.ErrAuthenticationRequired) || errors.Is(err, transport.ErrRepositoryNotFound) {
			return "", nil, fmt.Errorf("cannot read %s: it does not exist, or it is private and the taskfleets GitHub App is not installed on it", url)
		}
		if strings.Contains(err.Error(), "couldn't find remote ref") {
			return "", nil, fmt.Errorf("branch %q does not exist in %s", branch, url)
		}
		return "", nil, fmt.Errorf("cloning %s: %w", url, err)
	}
	head, err := repo.Head()
	if err != nil {
		return "", nil, err
	}
	root := CleanDir(dir)
	var files []File
	var walk func(p string) error
	walk = func(p string) error {
		entries, err := fs.ReadDir(p)
		if err != nil {
			return err
		}
		for _, e := range entries {
			full := path.Join(p, e.Name())
			switch {
			case e.IsDir():
				if strings.HasPrefix(e.Name(), ".") {
					continue
				}
				if err := walk(full); err != nil {
					return err
				}
			case strings.HasSuffix(e.Name(), ".yaml") || strings.HasSuffix(e.Name(), ".yml"):
				if len(files) >= MaxFiles {
					return fmt.Errorf("more than %d YAML files under %q", MaxFiles, dir)
				}
				if e.Size() > MaxFileSize {
					files = append(files, File{Path: strings.TrimPrefix(full, "/"), Content: nil})
					continue
				}
				fh, err := fs.Open(full)
				if err != nil {
					return err
				}
				b, err := io.ReadAll(io.LimitReader(fh, MaxFileSize+1))
				_ = fh.Close()
				if err != nil {
					return err
				}
				files = append(files, File{Path: strings.TrimPrefix(full, "/"), Content: b})
			}
		}
		return nil
	}
	start := "/" + root
	if _, err := fs.Stat(start); err != nil {
		return "", nil, fmt.Errorf("path %q does not exist in branch %s", dir, branch)
	}
	if err := walk(start); err != nil {
		return "", nil, err
	}
	return head.Hash().String(), files, nil
}

// CleanDir normalizes a directory inside the repository: no leading or
// trailing slashes, no "." or "..".
func CleanDir(dir string) string {
	c := path.Clean("/" + strings.TrimSpace(dir))
	return strings.TrimPrefix(c, "/")
}
