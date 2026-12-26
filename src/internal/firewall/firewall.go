// Package firewall renders and writes the DSM service definition used by the
// firewall's built-in application picker. It does not change firewall rules.
package firewall

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	ServiceFileName = "ShadowsocksRust.sc"
	HelperPath      = "/usr/syno/sbin/synopkghelper"
	InstalledPath   = "/usr/local/etc/services.d/" + ServiceFileName
	ResourceID      = "port-config"
)

// Render returns a complete DSM .sc definition for the current port and mode.
func Render(port int, mode string) ([]byte, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("firewall service port is out of range")
	}
	var protocols string
	switch mode {
	case "tcp_and_udp":
		protocols = "tcp,udp"
	case "tcp_only":
		protocols = "tcp"
	case "udp_only":
		protocols = "udp"
	default:
		return nil, fmt.Errorf("unsupported firewall service mode %q", mode)
	}
	return []byte(fmt.Sprintf(
		"[shadowsocksrust]\n"+
			"title=\"Shadowsocks Rust\"\n"+
			"desc=\"Shadowsocks Rust Proxy\"\n"+
			"port_forward=\"no\"\n"+
			"dst.ports=\"%d/%s\"\n",
		port, protocols,
	)), nil
}

// TargetPath is the resource source path relative to the package target.
func TargetPath(targetDir string) string {
	return filepath.Join(targetDir, "port_conf", ServiceFileName)
}

// Matches reports whether path already contains exactly expected.
func Matches(path string, expected []byte) bool {
	current, err := os.ReadFile(path)
	return err == nil && bytes.Equal(current, expected)
}

// WriteIfChanged atomically replaces path with content when it differs.
// It returns true only when the file was written.
func WriteIfChanged(path string, content []byte) (bool, error) {
	if Matches(path, content) {
		return false, nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, fmt.Errorf("create firewall definition directory: %w", err)
	}
	_ = os.Chmod(dir, 0o755)
	temp, err := os.CreateTemp(dir, ".firewall-*.tmp")
	if err != nil {
		return false, fmt.Errorf("create temporary firewall definition: %w", err)
	}
	tempName := temp.Name()
	committed := false
	defer func() {
		_ = temp.Close()
		if !committed {
			_ = os.Remove(tempName)
		}
	}()
	if err := temp.Chmod(0o644); err != nil {
		return false, fmt.Errorf("set firewall definition permissions: %w", err)
	}
	if _, err := temp.Write(content); err != nil {
		return false, fmt.Errorf("write firewall definition: %w", err)
	}
	if err := temp.Sync(); err != nil {
		return false, fmt.Errorf("sync firewall definition: %w", err)
	}
	if err := temp.Close(); err != nil {
		return false, fmt.Errorf("close firewall definition: %w", err)
	}
	if err := os.Rename(tempName, path); err != nil {
		return false, fmt.Errorf("replace firewall definition: %w", err)
	}
	committed = true
	_ = os.Chmod(path, 0o644)
	return true, nil
}
