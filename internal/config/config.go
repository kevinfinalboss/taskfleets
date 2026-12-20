// Package config loads the taskfleets config file: who can log in, with which
// role, and where notifications go. It is meant to be mounted from a Secret.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/crypto/bcrypt"
	"sigs.k8s.io/yaml"
)

// Role is what a user may do.
type Role string

const (
	// RoleNone sees nothing; grants can still give access to some
	// projects or folders.
	RoleNone Role = "none"
	// RoleViewer sees runbooks, runs and logs.
	RoleViewer Role = "viewer"
	// RoleOperator also starts runs and cancels their own.
	RoleOperator Role = "operator"
	// RoleAdmin also approves runs and cancels anyone's.
	RoleAdmin Role = "admin"
)

// CanRun reports whether the role may start runs.
func (r Role) CanRun() bool { return r == RoleOperator || r == RoleAdmin }

// User is an account that can log in.
type User struct {
	Name string `json:"name"`
	// PasswordHash is a bcrypt hash, as printed by `taskfleets hash-password`.
	PasswordHash string `json:"passwordHash"`
	// Role applies wherever no grant is more specific.
	Role Role `json:"role"`
	// Groups the user belongs to, for grants.
	Groups []string `json:"groups,omitempty"`
}

// ChannelType is the format messages are sent in.
type ChannelType string

const (
	ChannelDiscord ChannelType = "discord"
	ChannelSlack   ChannelType = "slack"
	// ChannelWebhook posts the event as JSON, for anything else.
	ChannelWebhook ChannelType = "webhook"
)

// Channel is somewhere notifications go.
type Channel struct {
	Type ChannelType `json:"type"`
	URL  string      `json:"url"`
}

// GitHubApp identifies the GitHub App taskfleets acts as.
type GitHubApp struct {
	AppID      int64  `json:"appID"`
	PrivateKey string `json:"privateKey,omitempty"`
	// PrivateKeyFile reads the key from a file instead, such as a Secret
	// mounted on its own.
	PrivateKeyFile string `json:"privateKeyFile,omitempty"`
}

// Config is the whole file.
type Config struct {
	Users  []User  `json:"users"`
	Grants []Grant `json:"grants,omitempty"`
	// GitHub is the GitHub App GitSources use for private repositories
	// and pull requests.
	GitHub   *GitHubApp         `json:"github,omitempty"`
	Channels map[string]Channel `json:"channels"`
	// ExternalURL is where people reach the UI, used for links in
	// notifications, such as https://taskfleets.example.com.
	ExternalURL string `json:"externalURL"`
}

var userName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._@-]{0,62}$`)

// Load reads and checks the config file. An empty path gives an empty config.
func Load(path string) (*Config, error) {
	c := &Config{}
	if path == "" {
		return c, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := yaml.UnmarshalStrict(b, c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if g := c.GitHub; g != nil && g.PrivateKeyFile != "" {
		if g.PrivateKey != "" {
			return nil, fmt.Errorf("%s: set github.privateKey or github.privateKeyFile, not both", path)
		}
		key, err := os.ReadFile(g.PrivateKeyFile)
		if err != nil {
			return nil, fmt.Errorf("%s: github.privateKeyFile: %w", path, err)
		}
		g.PrivateKey = string(key)
	}
	if err := c.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Validate reports every problem in the config.
func (c *Config) Validate() error {
	var errs []error
	seen := map[string]bool{}
	for i, u := range c.Users {
		at := fmt.Sprintf("users[%d]", i)
		if !userName.MatchString(u.Name) {
			errs = append(errs, fmt.Errorf("%s: name %q must be letters, digits, '.', '_', '@' or '-'", at, u.Name))
		}
		if strings.HasPrefix(u.Name, "schedule") {
			errs = append(errs, fmt.Errorf("%s: names starting with \"schedule\" are reserved", at))
		}
		if seen[u.Name] {
			errs = append(errs, fmt.Errorf("%s: %q appears twice", at, u.Name))
		}
		seen[u.Name] = true
		if _, err := bcrypt.Cost([]byte(u.PasswordHash)); err != nil {
			errs = append(errs, fmt.Errorf("%s: passwordHash is not a bcrypt hash; make one with `taskfleets hash-password`", at))
		}
		if !u.Role.Valid() {
			errs = append(errs, fmt.Errorf("%s: role %q must be none, viewer, operator or admin", at, u.Role))
		}
		for _, g := range u.Groups {
			if !groupName.MatchString(g) {
				errs = append(errs, fmt.Errorf("%s: group %q must be letters, digits, '.', '_' or '-'", at, g))
			}
		}
	}
	errs = append(errs, c.validateGrants()...)
	if g := c.GitHub; g != nil {
		if g.AppID <= 0 {
			errs = append(errs, errors.New("github.appID must be the App's numeric ID"))
		}
		if !strings.Contains(g.PrivateKey, "PRIVATE KEY-----") {
			errs = append(errs, errors.New("github.privateKey must be the App's private key in PEM, as GitHub gives it"))
		}
	}
	for name, ch := range c.Channels {
		at := fmt.Sprintf("channels.%s", name)
		if !slices.Contains([]ChannelType{ChannelDiscord, ChannelSlack, ChannelWebhook}, ch.Type) {
			errs = append(errs, fmt.Errorf("%s: type %q must be discord, slack or webhook", at, ch.Type))
		}
		if u, err := url.Parse(ch.URL); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
			errs = append(errs, fmt.Errorf("%s: url must be an http(s) URL", at))
		}
	}
	if c.ExternalURL != "" {
		if u, err := url.Parse(c.ExternalURL); err != nil || u.Host == "" {
			errs = append(errs, errors.New("externalURL must be a full URL"))
		}
	}
	return errors.Join(errs...)
}

// User finds a user by name.
func (c *Config) User(name string) (User, bool) {
	for _, u := range c.Users {
		if u.Name == name {
			return u, true
		}
	}
	return User{}, false
}

// HashPassword makes a bcrypt hash for the config file.
func HashPassword(password string) (string, error) {
	if len(password) < 12 {
		return "", errors.New("use at least 12 characters")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	return string(h), err
}
