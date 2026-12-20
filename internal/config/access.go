package config

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// rank orders roles from least to most access.
var rank = map[Role]int{RoleNone: 0, RoleViewer: 1, RoleOperator: 2, RoleAdmin: 3}

// Valid reports whether the role is one taskfleets knows.
func (r Role) Valid() bool {
	_, ok := rank[r]
	return ok
}

// AtLeast reports whether the role gives at least the access of other.
func (r Role) AtLeast(other Role) bool { return rank[r] >= rank[other] }

// CanSee reports whether the role may see runbooks and runs.
func (r Role) CanSee() bool { return r.AtLeast(RoleViewer) }

// AllProjects in a grant matches every project.
const AllProjects = "*"

// Grant gives users and groups a role in a project, or in a folder of it.
type Grant struct {
	// Project is the namespace, or "*" for every project.
	Project string `json:"project"`
	// Folder limits the grant to a folder and the folders under it.
	Folder string   `json:"folder,omitempty"`
	Role   Role     `json:"role"`
	Users  []string `json:"users,omitempty"`
	Groups []string `json:"groups,omitempty"`
}

var (
	groupName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,62}$`)
	namespace = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
)

func (c *Config) validateGrants() []error {
	var errs []error
	for i, g := range c.Grants {
		at := fmt.Sprintf("grants[%d]", i)
		if g.Project != AllProjects && !namespace.MatchString(g.Project) {
			errs = append(errs, fmt.Errorf("%s: project %q must be a namespace or \"*\"", at, g.Project))
		}
		if !g.Role.Valid() {
			errs = append(errs, fmt.Errorf("%s: role %q must be none, viewer, operator or admin", at, g.Role))
		}
		if len(g.Users) == 0 && len(g.Groups) == 0 {
			errs = append(errs, fmt.Errorf("%s: name at least one user or group", at))
		}
		for _, u := range g.Users {
			if _, ok := c.User(u); !ok && !userName.MatchString(u) {
				errs = append(errs, fmt.Errorf("%s: user %q is not a valid name", at, u))
			}
		}
		for _, gr := range g.Groups {
			if !groupName.MatchString(gr) {
				errs = append(errs, fmt.Errorf("%s: group %q must be letters, digits, '.', '_' or '-'", at, gr))
			}
		}
	}
	return errs
}

// CleanFolder trims each part of a folder path and drops empty ones, so
// "a//b/" and "a/b" are the same folder.
func CleanFolder(folder string) string {
	parts := strings.Split(folder, "/")
	out := parts[:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "/")
}

// folderDepth says how deep grant folder g is if it contains folder f, or -1.
func folderDepth(g, f string) int {
	g, f = CleanFolder(g), CleanFolder(f)
	if g == "" {
		return 0
	}
	if f != g && !strings.HasPrefix(f, g+"/") {
		return -1
	}
	return strings.Count(g, "/") + 1
}

// RoleFor is the user's role for a runbook in a project and folder. The
// most specific matching grant wins: a named project beats "*", and a deeper
// folder beats a shallower one, so a grant can also take access away. Among
// equally specific grants the highest role wins. Without any, the user's own
// role applies.
func (c *Config) RoleFor(u User, project, folder string) Role {
	if c == nil {
		return u.Role
	}
	best, bestScore := u.Role, -1
	for _, g := range c.Grants {
		if !slices.Contains(g.Users, u.Name) && !slices.ContainsFunc(g.Groups, func(gr string) bool { return slices.Contains(u.Groups, gr) }) {
			continue
		}
		score := 0
		switch g.Project {
		case project:
			score = 1000
		case AllProjects:
		default:
			continue
		}
		d := folderDepth(g.Folder, folder)
		if d < 0 {
			continue
		}
		score += d
		if score > bestScore || score == bestScore && g.Role.AtLeast(best) {
			best, bestScore = g.Role, score
		}
	}
	return best
}

// SeesAnything reports whether the user can see something in the project:
// the project itself, or any folder a grant opens to them.
func (c *Config) SeesAnything(u User, project string) bool {
	if c.RoleFor(u, project, "").CanSee() {
		return true
	}
	if c == nil {
		return false
	}
	for _, g := range c.Grants {
		if (g.Project == project || g.Project == AllProjects) && g.Folder != "" && c.RoleFor(u, project, g.Folder).CanSee() {
			return true
		}
	}
	return false
}
