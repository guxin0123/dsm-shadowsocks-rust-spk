package localauth

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFixture(t *testing.T, passwd, group string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	passwdPath := filepath.Join(dir, "passwd")
	groupPath := filepath.Join(dir, "group")
	if err := os.WriteFile(passwdPath, []byte(passwd), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(groupPath, []byte(group), 0o600); err != nil {
		t.Fatal(err)
	}
	return passwdPath, groupPath
}

func TestIsAdministrator(t *testing.T) {
	passwd, group := writeFixture(t,
		"root:x:0:0::/root:/bin/sh\ntester:x:1026:100::/home/tester:/bin/sh\nother:x:1027:100::/home/other:/bin/sh\nprimary:x:1028:101::/home/primary:/bin/sh\n",
		"root:x:0:root\nusers:x:100:\nadministrators:x:101:tester\n")
	for _, tc := range []struct {
		user string
		want bool
	}{
		{"tester", true},
		{"primary", true},
		{"other", false},
		{"unknown", false},
		{"tester\n", false},
		{"tester,other", false},
		{"", false},
	} {
		got, err := IsAdministrator(tc.user, passwd, group)
		if err != nil {
			t.Fatalf("%q returned error: %v", tc.user, err)
		}
		if got != tc.want {
			t.Errorf("IsAdministrator(%q) = %v, want %v", tc.user, got, tc.want)
		}
	}
}

func TestAdministratorsGroupMustExist(t *testing.T) {
	passwd, group := writeFixture(t, "tester:x:1026:100::/home/tester:/bin/sh\n", "users:x:100:tester\n")
	if _, err := IsAdministrator("tester", passwd, group); err == nil {
		t.Fatal("missing administrators group should return an error")
	}
}

func TestMissingDatabaseFailsClosed(t *testing.T) {
	dir := t.TempDir()
	passwd := filepath.Join(dir, "passwd")
	group := filepath.Join(dir, "group")
	if err := os.WriteFile(passwd, []byte("tester:x:1026:100::/home/tester:/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := IsAdministrator("tester", passwd, group); err == nil || got {
		t.Fatalf("missing group database must fail closed, got=%v err=%v", got, err)
	}
}
