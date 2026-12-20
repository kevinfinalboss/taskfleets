package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadAGoodConfig(t *testing.T) {
	hash, err := HashPassword("a long enough password")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load(write(t, `
users:
  - name: kevin
    passwordHash: "`+hash+`"
    role: admin
channels:
  ops:
    type: discord
    url: https://discord.com/api/webhooks/1/abc
externalURL: https://taskfleets.example.com
`))
	if err != nil {
		t.Fatal(err)
	}
	u, ok := c.User("kevin")
	if !ok || u.Role != RoleAdmin || c.Channels["ops"].Type != ChannelDiscord {
		t.Errorf("config = %+v", c)
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := Load(write(t, `
users:
  - name: "bad name"
    passwordHash: plain
    role: root
  - name: schedule-bot
    passwordHash: x
    role: admin
channels:
  ops:
    type: teams
    url: ftp://x
externalURL: nope
`))
	if err == nil {
		t.Fatal("want errors")
	}
	for _, want := range []string{"must be letters", "not a bcrypt hash", "role \"root\"", "reserved",
		"type \"teams\"", "http(s) URL", "externalURL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
}

func TestUnknownFieldsAreRejected(t *testing.T) {
	if _, err := Load(write(t, "users: []\npasswords: oops\n")); err == nil {
		t.Error("a typo in a field name must not be ignored")
	}
}

func TestDuplicateUsers(t *testing.T) {
	hash, _ := HashPassword("a long enough password")
	_, err := Load(write(t, `users:
  - {name: ana, passwordHash: "`+hash+`", role: viewer}
  - {name: ana, passwordHash: "`+hash+`", role: admin}
`))
	if err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("err = %v", err)
	}
}

func TestNoPathMeansNoConfig(t *testing.T) {
	c, err := Load("")
	if err != nil || len(c.Users) != 0 {
		t.Errorf("c=%+v err=%v", c, err)
	}
}

func TestShortPasswordsAreRefused(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Error("want an error")
	}
}

func TestRoles(t *testing.T) {
	if RoleViewer.CanRun() || !RoleOperator.CanRun() || !RoleAdmin.CanRun() {
		t.Error("only operators and admins run")
	}
}
