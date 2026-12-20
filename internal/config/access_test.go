package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoleFor(t *testing.T) {
	c := &Config{Grants: []Grant{
		{Project: "*", Role: RoleViewer, Groups: []string{"staff"}},
		{Project: "homelab", Role: RoleOperator, Users: []string{"bob"}},
		{Project: "homelab", Folder: "kubernetes", Role: RoleAdmin, Users: []string{"bob"}},
		{Project: "homelab", Folder: "kubernetes/secrets", Role: RoleNone, Users: []string{"bob"}},
		{Project: "platform", Folder: "database", Role: RoleOperator, Groups: []string{"dba"}},
		// two grants at the same level: the higher role wins
		{Project: "shared", Role: RoleViewer, Users: []string{"carol"}},
		{Project: "shared", Role: RoleOperator, Groups: []string{"dba"}},
	}}
	bob := User{Name: "bob", Role: RoleNone, Groups: []string{"staff"}}
	carol := User{Name: "carol", Role: RoleNone, Groups: []string{"dba"}}
	dave := User{Name: "dave", Role: RoleAdmin}

	for _, tc := range []struct {
		user            User
		project, folder string
		want            Role
	}{
		{bob, "homelab", "", RoleOperator},
		{bob, "homelab", "basics", RoleOperator},
		{bob, "homelab", "kubernetes", RoleAdmin},
		{bob, "homelab", "kubernetes/deployments", RoleAdmin},
		{bob, "homelab", "kubernetes/secrets", RoleNone},
		{bob, "homelab", "kubernetes/secrets/tls", RoleNone},
		{bob, "homelab", "kubernetes-old", RoleOperator}, // a prefix of the name is not the folder
		{bob, "homelab", " kubernetes / deployments ", RoleAdmin},
		{bob, "platform", "database", RoleViewer}, // only staff's "*"
		{bob, "other", "", RoleViewer},
		{carol, "platform", "", RoleNone},
		{carol, "platform", "database/backups", RoleOperator},
		{carol, "shared", "", RoleOperator},
		{dave, "anything", "x", RoleAdmin}, // no grants: own role
	} {
		if got := c.RoleFor(tc.user, tc.project, tc.folder); got != tc.want {
			t.Errorf("%s in %s/%q = %s, want %s", tc.user.Name, tc.project, tc.folder, got, tc.want)
		}
	}

	if !c.SeesAnything(carol, "platform") {
		t.Error("carol should see platform through its database folder")
	}
	if c.SeesAnything(carol, "homelab") {
		t.Error("carol should not see homelab")
	}
	var none *Config
	if none.RoleFor(dave, "x", "") != RoleAdmin {
		t.Error("a nil config should fall back to the user's role")
	}
}

func TestGrantsAreValidated(t *testing.T) {
	c := &Config{Grants: []Grant{
		{Project: "Not_A_Namespace", Role: RoleViewer, Users: []string{"bob"}},
		{Project: "ok", Role: "boss", Users: []string{"bob"}},
		{Project: "ok", Role: RoleViewer},
		{Project: "ok", Role: RoleViewer, Groups: []string{"bad group"}},
	}}
	err := c.Validate()
	for _, want := range []string{"grants[0]: project", "grants[1]: role", "grants[2]: name at least one", "grants[3]: group"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
}

func TestGitHubAppIsChecked(t *testing.T) {
	for _, tc := range []struct {
		app  GitHubApp
		want string
	}{
		{GitHubApp{AppID: 0, PrivateKey: "-----BEGIN RSA PRIVATE KEY-----"}, "appID"},
		{GitHubApp{AppID: 1, PrivateKey: "not a key"}, "privateKey"},
	} {
		c := &Config{GitHub: &tc.app}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v, want it to mention %s", tc.app, err, tc.want)
		}
	}
	ok := &Config{GitHub: &GitHubApp{AppID: 1, PrivateKey: "-----BEGIN RSA PRIVATE KEY-----\nx\n-----END RSA PRIVATE KEY-----"}}
	if err := ok.Validate(); err != nil {
		t.Error(err)
	}
}

func TestGitHubKeyFromAFile(t *testing.T) {
	dir := t.TempDir()
	key := "-----BEGIN RSA PRIVATE KEY-----\nx\n-----END RSA PRIVATE KEY-----\n"
	_ = os.WriteFile(filepath.Join(dir, "key.pem"), []byte(key), 0o600)
	cfg := filepath.Join(dir, "config.yaml")
	_ = os.WriteFile(cfg, []byte("github:\n  appID: 7\n  privateKeyFile: "+filepath.Join(dir, "key.pem")+"\n"), 0o600)
	c, err := Load(cfg)
	if err != nil || c.GitHub.PrivateKey != key {
		t.Fatalf("Load = %v, %v", c, err)
	}
	_ = os.WriteFile(cfg, []byte("github:\n  appID: 7\n  privateKeyFile: "+filepath.Join(dir, "missing.pem")+"\n"), 0o600)
	if _, err := Load(cfg); err == nil || !strings.Contains(err.Error(), "privateKeyFile") {
		t.Errorf("missing file: %v", err)
	}
}
