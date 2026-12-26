package firewall

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderModes(t *testing.T) {
	cases := []struct {
		mode string
		want string
	}{
		{"tcp_and_udp", "dst.ports=\"18388/tcp,udp\""},
		{"tcp_only", "dst.ports=\"18388/tcp\""},
		{"udp_only", "dst.ports=\"18388/udp\""},
	}
	for _, tc := range cases {
		got, err := Render(18388, tc.mode)
		if err != nil {
			t.Fatalf("Render(%q): %v", tc.mode, err)
		}
		text := string(got)
		for _, want := range []string{
			"[shadowsocksrust]",
			"title=\"Shadowsocks Rust\"",
			"desc=\"Shadowsocks Rust Proxy\"",
			"port_forward=\"no\"",
			tc.want,
		} {
			if !strings.Contains(text, want) {
				t.Errorf("Render(%q) missing %q in %q", tc.mode, want, text)
			}
		}
	}
}

func TestRenderRejectsInvalidValues(t *testing.T) {
	for _, item := range []struct {
		port int
		mode string
	}{
		{0, "tcp_only"}, {65536, "tcp_only"}, {8388, "invalid"},
	} {
		if _, err := Render(item.port, item.mode); err == nil {
			t.Errorf("Render(%d, %q) unexpectedly succeeded", item.port, item.mode)
		}
	}
}

func TestWriteIfChangedIsAtomicAndIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "port_conf", ServiceFileName)
	first, err := Render(8388, "tcp_and_udp")
	if err != nil {
		t.Fatal(err)
	}
	changed, err := WriteIfChanged(path, first)
	if err != nil || !changed {
		t.Fatalf("first write: changed=%v err=%v", changed, err)
	}
	if !Matches(path, first) {
		t.Fatal("written definition does not match")
	}
	if info, err := os.Stat(path); err != nil || info.Size() != int64(len(first)) {
		t.Fatalf("unexpected written file: info=%v err=%v", info, err)
	}
	changed, err = WriteIfChanged(path, first)
	if err != nil || changed {
		t.Fatalf("repeat write should be a no-op: changed=%v err=%v", changed, err)
	}
	second, err := Render(18389, "udp_only")
	if err != nil {
		t.Fatal(err)
	}
	changed, err = WriteIfChanged(path, second)
	if err != nil || !changed || !Matches(path, second) {
		t.Fatalf("updated write failed: changed=%v err=%v", changed, err)
	}
}
