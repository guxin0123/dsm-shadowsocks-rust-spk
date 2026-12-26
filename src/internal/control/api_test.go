package control

import (
	"encoding/base64"
	"net"
	"strings"
	"testing"

	"dsm-ss-rust/internal/config"
)

func TestValidateShareHost(t *testing.T) {
	cases := []struct {
		input   string
		display string
		uriHost string
		ok      bool
	}{
		{"192.168.1.20", "192.168.1.20", "192.168.1.20", true},
		{"[2001:db8::1]", "2001:db8::1", "[2001:db8::1]", true},
		{"nas.example.test", "nas.example.test", "nas.example.test", true},
		{"0.0.0.0", "", "", false},
		{"::", "", "", false},
		{"bad host", "", "", false},
		{"-bad.example", "", "", false},
		{"中文.example", "", "", false},
		{"nas_1.example", "", "", false},
	}
	for _, tc := range cases {
		display, uriHost, err := validateShareHost(tc.input)
		if tc.ok {
			if err != nil || display != tc.display || uriHost != tc.uriHost {
				t.Errorf("validateShareHost(%q) = %q, %q, %v", tc.input, display, uriHost, err)
			}
		} else if err == nil {
			t.Errorf("validateShareHost(%q) unexpectedly succeeded", tc.input)
		}
	}
}

func TestShareLinkAndDisabledConfig(t *testing.T) {
	app, err := New(Options{VarDir: t.TempDir(), TargetDir: t.TempDir(), Version: "test", UpstreamVersion: "1.25.0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	input := config.DefaultInput()
	input.Port = 18388
	input.ListenAddress = "127.0.0.1"
	input.Password = "test-password-1234"
	input.Method = "chacha20-ietf-poly1305"
	input.Mode = "tcp_only"
	status, apiErr := app.ApplyConfig(input)
	if apiErr != nil {
		t.Fatalf("ApplyConfig: %+v", apiErr)
	}
	if !status.Configured || status.Enabled || status.Proxy.State != StateDisabled {
		t.Fatalf("unexpected status: %+v", status)
	}
	link, apiErr := app.ShareLink("192.168.1.20")
	if apiErr != nil {
		t.Fatalf("ShareLink: %+v", apiErr)
	}
	userInfo := base64.RawURLEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:test-password-1234"))
	want := "ss://" + userInfo + "@192.168.1.20:18388#ShadowsocksRust"
	if link.URI != want {
		t.Fatalf("URI = %q, want %q", link.URI, want)
	}
	if !strings.Contains(link.URI, "@192.168.1.20:18388") {
		t.Fatalf("unexpected IPv4 authority: %s", link.URI)
	}
	link, apiErr = app.ShareLink("[2001:db8::1]")
	if apiErr != nil {
		t.Fatalf("ShareLink IPv6: %+v", apiErr)
	}
	if !strings.Contains(link.URI, "@[2001:db8::1]:18388#") {
		t.Fatalf("unexpected IPv6 authority: %s", link.URI)
	}
	if _, _, err := net.SplitHostPort("[2001:db8::1]:18388"); err != nil {
		t.Fatal(err)
	}
}
