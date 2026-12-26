package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func validInput() Input {
	return Input{
		Enabled: true, ListenAddress: "127.0.0.1", Port: 18388,
		Method: "aes-256-gcm", Password: "a-long-and-random-password", Mode: "tcp_and_udp",
	}
}

func TestBuildValid(t *testing.T) {
	cfg, fields := Build(validInput(), nil)
	if len(fields) != 0 {
		t.Fatalf("unexpected field errors: %v", fields)
	}
	if cfg.Schema != SchemaVersion || !cfg.Enabled || cfg.Password != validInput().Password {
		t.Fatalf("unexpected built config: %+v", cfg)
	}
	rt := Runtime(cfg)
	if rt.Server != "127.0.0.1" || rt.ServerPort != 18388 || rt.Password != cfg.Password {
		t.Fatalf("unexpected runtime config: %+v", rt)
	}
}

func TestBuildKeepsExistingPassword(t *testing.T) {
	previous := &Config{
		Schema: 1, ListenAddress: "0.0.0.0", Port: 8388, Method: "aes-256-gcm",
		Password: "existing-long-password", Mode: "tcp_only",
	}
	in := Input{ListenAddress: "0.0.0.0", Port: 9000, Method: "aes-128-gcm", Mode: "tcp_and_udp"}
	cfg, fields := Build(in, previous)
	if len(fields) != 0 {
		t.Fatalf("unexpected field errors: %v", fields)
	}
	if cfg.Password != previous.Password || cfg.Port != 9000 {
		t.Fatalf("password not preserved or fields not applied: %+v", cfg)
	}
}

func TestValidationRejectsUnsafeInput(t *testing.T) {
	cases := []struct {
		name  string
		input Input
		field string
	}{
		{"short password", func() Input { i := validInput(); i.Password = "short"; return i }(), "password"},
		{"control in password", func() Input { i := validInput(); i.Password = "long-password\nwith-newline"; return i }(), "password"},
		{"privileged port", func() Input { i := validInput(); i.Port = 80; return i }(), "port"},
		{"reserved port", func() Input { i := validInput(); i.Port = 5000; return i }(), "port"},
		{"unknown cipher", func() Input { i := validInput(); i.Method = "rc4-md5"; return i }(), "method"},
		{"unknown mode", func() Input { i := validInput(); i.Mode = "everything"; return i }(), "mode"},
		{"bad address", func() Input { i := validInput(); i.ListenAddress = "not a host"; return i }(), "listen_address"},
		{"wildcard v6 allowed", func() Input { i := validInput(); i.ListenAddress = "::"; return i }(), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, fields := Build(tc.input, nil)
			if tc.field == "" {
				if len(fields) != 0 {
					t.Fatalf("wanted valid, got %v", fields)
				}
				return
			}
			if fields[tc.field] == "" {
				t.Fatalf("wanted error for %s, got %v", tc.field, fields)
			}
		})
	}
}

func TestSaveLoadRoundTripAndPrivacy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config", "config.json")
	cfg, fields := Build(validInput(), nil)
	if len(fields) != 0 {
		t.Fatal(fields)
	}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o, want 600", info.Mode().Perm())
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded == nil || *loaded != cfg {
		t.Fatalf("loaded = %+v, want %+v", loaded, cfg)
	}
	missing, err := Load(filepath.Join(dir, "absent.json"))
	if err != nil || missing != nil {
		t.Fatalf("missing config = %+v, %v", missing, err)
	}
}

func TestLoadRejectsUnknownField(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	data := `{"schema":1,"enabled":false,"listen_address":"0.0.0.0","port":8388,"method":"aes-256-gcm","password":"a-long-and-random-password","mode":"tcp_and_udp","plugin":"evil"}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("expected unknown-field rejection, got %v", err)
	}
}
