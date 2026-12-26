// Package config owns the persisted service configuration and its validation.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	SchemaVersion     = 1
	DefaultListen     = "0.0.0.0"
	DefaultPort       = 8388
	DefaultMethod     = "aes-256-gcm"
	DefaultMode       = "tcp_and_udp"
	MinPasswordRunes  = 12
	MaxPasswordRunes  = 128
	maxPersistedBytes = 64 << 10
	defaultTCPTimeout = 300
	defaultUDPTimeout = 60
)

var allowedMethods = map[string]bool{
	"aes-256-gcm":            true,
	"aes-128-gcm":            true,
	"chacha20-ietf-poly1305": true,
}

var allowedModes = map[string]bool{
	"tcp_and_udp": true,
	"tcp_only":    true,
	"udp_only":    true,
}

var reservedPorts = map[int]bool{
	80: true, 137: true, 138: true, 139: true, 443: true, 445: true,
	2222: true, 5000: true, 5001: true, 6690: true, 5357: true,
	50001: true, 50002: true,
}

// Config is both the persisted format and the validated in-memory form.
type Config struct {
	Schema        int    `json:"schema"`
	Enabled       bool   `json:"enabled"`
	ListenAddress string `json:"listen_address"`
	Port          int    `json:"port"`
	Method        string `json:"method"`
	Password      string `json:"password"`
	Mode          string `json:"mode"`
}

// Input is accepted from the management CGI. An empty Password keeps the
// existing password when a previous configuration exists.
type Input struct {
	Enabled       bool   `json:"enabled"`
	ListenAddress string `json:"listen_address"`
	Port          int    `json:"port"`
	Method        string `json:"method"`
	Password      string `json:"password"`
	Mode          string `json:"mode"`
}

// RuntimeConfig is the deliberately small allow-listed upstream schema.
type RuntimeConfig struct {
	Server     string `json:"server"`
	ServerPort int    `json:"server_port"`
	Password   string `json:"password"`
	Method     string `json:"method"`
	Mode       string `json:"mode"`
	Timeout    int    `json:"timeout"`
	UDPTimeout int    `json:"udp_timeout"`
}

// DefaultInput is returned to a first-run management window.
func DefaultInput() Input {
	return Input{
		Enabled:       false,
		ListenAddress: DefaultListen,
		Port:          DefaultPort,
		Method:        DefaultMethod,
		Mode:          DefaultMode,
	}
}

// PublicConfig is safe to return to the management UI.
type PublicConfig struct {
	Configured     bool   `json:"configured"`
	Enabled        bool   `json:"enabled"`
	ListenAddress  string `json:"listen_address"`
	Port           int    `json:"port"`
	Method         string `json:"method"`
	Mode           string `json:"mode"`
	PasswordSet    bool   `json:"password_set"`
	PasswordLength int    `json:"password_length,omitempty"`
}

func Public(c *Config) PublicConfig {
	if c == nil {
		in := DefaultInput()
		return PublicConfig{
			Configured: false, Enabled: in.Enabled, ListenAddress: in.ListenAddress,
			Port: in.Port, Method: in.Method, Mode: in.Mode,
		}
	}
	return PublicConfig{
		Configured: true, Enabled: c.Enabled, ListenAddress: c.ListenAddress,
		Port: c.Port, Method: c.Method, Mode: c.Mode,
		PasswordSet: c.Password != "", PasswordLength: utf8.RuneCountInString(c.Password),
	}
}

// Build combines a management request with an existing configuration and
// returns field-level validation errors.
func Build(in Input, previous *Config) (Config, map[string]string) {
	fields := map[string]string{}
	cfg := Config{
		Schema: SchemaVersion, Enabled: in.Enabled,
		ListenAddress: strings.TrimSpace(in.ListenAddress),
		Port:          in.Port, Method: in.Method, Mode: in.Mode, Password: in.Password,
	}
	if cfg.Password == "" && previous != nil {
		cfg.Password = previous.Password
	}
	if cfg.Password == "" {
		fields["password"] = "请输入至少 12 个字符的密码，或生成随机密码"
	}
	for field, message := range Validate(cfg) {
		fields[field] = message
	}
	if len(fields) > 0 {
		return Config{}, fields
	}
	return cfg, nil
}

// Validate checks all security-relevant fields and returns Chinese field errors.
func Validate(cfg Config) map[string]string {
	fields := map[string]string{}
	if cfg.Schema != SchemaVersion {
		fields["schema"] = "不支持的配置版本"
	}
	if !validListenAddress(cfg.ListenAddress) {
		fields["listen_address"] = "监听地址必须是 0.0.0.0、::、127.0.0.1 或本机已有的单播 IP 地址"
	}
	if cfg.Port < 1024 || cfg.Port > 65535 {
		fields["port"] = "端口必须在 1024 到 65535 之间"
	} else if reservedPorts[cfg.Port] {
		fields["port"] = "该端口是 DSM 管理或系统服务端口，请换一个端口"
	}
	if !allowedMethods[cfg.Method] {
		fields["method"] = "只支持已测试的 AEAD 加密方式：aes-256-gcm、aes-128-gcm 或 chacha20-ietf-poly1305"
	}
	if !allowedModes[cfg.Mode] {
		fields["mode"] = "传输模式必须是 tcp_and_udp、tcp_only 或 udp_only"
	}
	if message := passwordProblem(cfg.Password); message != "" {
		fields["password"] = message
	}
	return fields
}

func passwordProblem(password string) string {
	if !utf8.ValidString(password) {
		return "密码必须是有效的 UTF-8 文本"
	}
	count := utf8.RuneCountInString(password)
	if count < MinPasswordRunes {
		return "密码至少需要 12 个字符"
	}
	if count > MaxPasswordRunes {
		return "密码不能超过 128 个字符"
	}
	for _, r := range password {
		if unicode.IsControl(r) {
			return "密码不能包含控制字符或换行"
		}
	}
	return ""
}

func validListenAddress(address string) bool {
	if address == "" || strings.ContainsAny(address, "%/ ") {
		return false
	}
	ip := net.ParseIP(address)
	if ip == nil || ip.IsMulticast() || ip.IsUnspecified() || ip.IsLoopback() {
		return ip != nil && !ip.IsMulticast()
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if ok && ipNet.IP.IsGlobalUnicast() && ipNet.IP.Equal(ip) {
			return true
		}
	}
	return false
}

// Runtime strips persisted-only fields and never includes arbitrary JSON.
func Runtime(cfg Config) RuntimeConfig {
	return RuntimeConfig{
		Server: cfg.ListenAddress, ServerPort: cfg.Port, Password: cfg.Password,
		Method: cfg.Method, Mode: cfg.Mode, Timeout: defaultTCPTimeout, UDPTimeout: defaultUDPTimeout,
	}
}

// Load reads a persisted configuration. A missing file means unconfigured.
func Load(path string) (*Config, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open configuration: %w", err)
	}
	defer file.Close()
	limited := io.LimitReader(file, maxPersistedBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("read configuration: %w", err)
	}
	if len(data) > maxPersistedBytes {
		return nil, errors.New("configuration file is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var cfg Config
	if err := decoder.Decode(&cfg); err != nil {
		return nil, errors.New("configuration file is invalid JSON for this version")
	}
	if err := ensureEOF(decoder); err != nil {
		return nil, errors.New("configuration file contains trailing data")
	}
	if fields := Validate(cfg); len(fields) > 0 {
		for _, key := range sortedKeys(fields) {
			return nil, fmt.Errorf("stored configuration is invalid: %s: %s", key, fields[key])
		}
	}
	return &cfg, nil
}

func ensureEOF(decoder *json.Decoder) error {
	var extra interface{}
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("unexpected extra JSON value")
	}
	return err
}

// Save atomically writes the private persisted configuration.
func Save(path string, cfg Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode configuration: %w", err)
	}
	data = append(data, '\n')
	return writeAtomic(path, data)
}

// SaveRuntime atomically writes the private upstream configuration.
func SaveRuntime(path string, cfg Config) error {
	data, err := json.MarshalIndent(Runtime(cfg), "", "  ")
	if err != nil {
		return fmt.Errorf("encode runtime configuration: %w", err)
	}
	data = append(data, '\n')
	return writeAtomic(path, data)
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create configuration directory: %w", err)
	}
	_ = os.Chmod(dir, 0o700)
	temp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary configuration: %w", err)
	}
	tempName := temp.Name()
	committed := false
	defer func() {
		_ = temp.Close()
		if !committed {
			_ = os.Remove(tempName)
		}
	}()
	if err := temp.Chmod(0o600); err != nil {
		return fmt.Errorf("protect temporary configuration: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		return fmt.Errorf("write temporary configuration: %w", err)
	}
	if err := temp.Sync(); err != nil {
		return fmt.Errorf("sync temporary configuration: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temporary configuration: %w", err)
	}
	if err := os.Rename(tempName, path); err != nil {
		return fmt.Errorf("replace configuration: %w", err)
	}
	committed = true
	_ = os.Chmod(path, 0o600)
	return nil
}

func sortedKeys(fields map[string]string) []string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
