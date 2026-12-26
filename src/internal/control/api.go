package control

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"dsm-ss-rust/internal/config"
)

const (
	packageName    = "ShadowsocksRust"
	maxAPIRequest  = 16 << 10
	logTailLines   = 250
	logTailMaxLine = 4096
)

type ControlInfo struct {
	PID       int    `json:"pid"`
	UID       int    `json:"uid"`
	GID       int    `json:"gid"`
	StartedAt string `json:"started_at"`
}

type ProxyStatus struct {
	State     string `json:"state"`
	PID       int    `json:"pid,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
	LastError string `json:"last_error,omitempty"`
}

type AppStatus struct {
	Package           string               `json:"package"`
	Version           string               `json:"version"`
	UpstreamVersion   string               `json:"upstream_version"`
	Control           ControlInfo          `json:"control"`
	Configured        bool                 `json:"configured"`
	Enabled           bool                 `json:"enabled"`
	Config            *config.PublicConfig `json:"config,omitempty"`
	ConfigError       string               `json:"config_error,omitempty"`
	Proxy             ProxyStatus          `json:"proxy"`
	Failures          int                  `json:"failures,omitempty"`
	DetectedAddresses []string             `json:"detected_addresses,omitempty"`
}

type APIError struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

type APIResponse struct {
	OK    bool        `json:"ok"`
	Data  interface{} `json:"data,omitempty"`
	Error *APIError   `json:"error,omitempty"`
}

type LogsData struct {
	Service []string `json:"service"`
	Control []string `json:"control"`
}

type ShareLinkData struct {
	URI    string `json:"uri"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Method string `json:"method"`
	Mode   string `json:"mode"`
}

type runtimeSnapshot struct {
	cfg       *config.Config
	configErr string
	state     string
	lastError string
	startedAt time.Time
	failures  int
	hadChild  bool
}

func (a *App) snapshotLocked() runtimeSnapshot {
	snap := runtimeSnapshot{
		configErr: a.configErr, state: a.state, lastError: a.lastError,
		startedAt: a.startedAt, failures: a.failures, hadChild: a.child != nil,
	}
	if a.cfg != nil {
		copyCfg := *a.cfg
		snap.cfg = &copyCfg
	}
	return snap
}

// restoreSnapshotLocked restores the previous runtime state after a failed
// transaction. If saveConfig is true, the persisted config is restored too.
func (a *App) restoreSnapshotLocked(snap runtimeSnapshot, saveConfig bool) error {
	a.stopChildLocked()
	a.cfg = snap.cfg
	a.configErr = snap.configErr
	a.failures = snap.failures
	a.lastError = snap.lastError
	a.startedAt = time.Time{}
	if saveConfig {
		if snap.cfg == nil {
			if err := os.Remove(a.configPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				a.state = StateError
				a.lastError = "无法恢复上一份配置，请检查日志"
				return err
			}
		} else if err := config.Save(a.configPath, *snap.cfg); err != nil {
			a.logf("restore previous configuration failed: %v", err)
			a.state = StateError
			a.lastError = "无法恢复上一份配置，请检查日志"
			return err
		}
	}
	if snap.hadChild && snap.cfg != nil && snap.cfg.Enabled {
		a.failures = 0
		if err := a.startAttemptLocked(); err != nil {
			a.logf("restore previous service failed: %v", err)
			a.lastError = "回滚后无法重新启动上一份服务，请查看日志"
			return err
		}
		return nil
	}
	a.state = snap.state
	if snap.state == StateBackoff && snap.cfg != nil && snap.cfg.Enabled {
		if a.failures < 1 {
			a.failures = 1
		}
		a.scheduleRetryLocked()
	}
	return nil
}

func (a *App) ApplyConfig(in config.Input) (AppStatus, *APIError) {
	a.mu.Lock()
	defer a.mu.Unlock()
	candidate, fields := config.Build(in, a.cfg)
	if len(fields) > 0 {
		return AppStatus{}, &APIError{
			Code: "validation_error", Message: "请检查配置字段。", Fields: fields,
		}
	}
	if a.cfg != nil && *a.cfg == candidate {
		if !candidate.Enabled {
			if a.child == nil {
				a.state = StateDisabled
				a.lastError = ""
			}
			a.syncFirewallLocked()
			return a.statusLocked(), nil
		}
		if a.child != nil && a.state == StateRunning {
			a.syncFirewallLocked()
			return a.statusLocked(), nil
		}
	}

	snap := a.snapshotLocked()
	a.stopChildLocked()
	if err := config.Save(a.configPath, candidate); err != nil {
		a.logf("persist configuration failed: %v", err)
		_ = a.restoreSnapshotLocked(snap, false)
		if snap.hadChild && snap.cfg != nil && snap.cfg.Enabled && a.state != StateRunning {
			return AppStatus{}, &APIError{Code: "config_save_failed", Message: "无法保存配置，且上一服务未能恢复，请查看日志。"}
		}
		return AppStatus{}, &APIError{Code: "config_save_failed", Message: "无法保存配置，请检查套件数据目录权限或磁盘空间。"}
	}
	a.cfg = &candidate
	a.configErr = ""
	if candidate.Enabled {
		a.failures = 0
		if err := a.startAttemptLocked(); err != nil {
			a.logf("apply configuration failed, rolling back: %v", err)
			rollbackErr := a.restoreSnapshotLocked(snap, true)
			if rollbackErr != nil {
				return AppStatus{}, &APIError{
					Code:    "apply_failed_rollback_failed",
					Message: "新配置启动失败，且上一份配置或服务未能恢复，请查看日志后手动处理。",
				}
			}
			if snap.cfg == nil {
				a.lastError = "首次启用失败：" + err.Error()
			}
			return AppStatus{}, &APIError{
				Code:    "apply_failed_rolled_back",
				Message: "新配置启动失败，已恢复上一份可用配置：" + err.Error(),
			}
		}
		a.syncFirewallLocked()
		return a.statusLocked(), nil
	}
	a.state = StateDisabled
	a.lastError = ""
	a.failures = 0
	a.startedAt = time.Time{}
	a.syncFirewallLocked()
	return a.statusLocked(), nil
}

func (a *App) Enable() (AppStatus, *APIError) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg == nil {
		if a.configErr != "" {
			return AppStatus{}, &APIError{Code: "config_error", Message: "配置文件损坏或版本不兼容，请重新保存配置。"}
		}
		return AppStatus{}, &APIError{Code: "not_configured", Message: "请先保存一份有效配置。"}
	}
	if a.cfg.Enabled && a.child != nil && a.state == StateRunning {
		a.syncFirewallLocked()
		return a.statusLocked(), nil
	}
	snap := a.snapshotLocked()
	a.stopChildLocked()
	candidate := *a.cfg
	candidate.Enabled = true
	a.cfg = &candidate
	a.failures = 0
	if err := a.startAttemptLocked(); err != nil {
		a.logf("enable failed, restoring previous state: %v", err)
		_ = a.restoreSnapshotLocked(snap, false)
		return AppStatus{}, &APIError{Code: "enable_failed", Message: "无法启动代理服务：" + err.Error()}
	}
	if err := config.Save(a.configPath, candidate); err != nil {
		a.logf("persist enabled state failed: %v", err)
		_ = a.restoreSnapshotLocked(snap, false)
		return AppStatus{}, &APIError{Code: "config_save_failed", Message: "代理已启动但无法保存启用状态，已停止并恢复原状态。"}
	}
	a.syncFirewallLocked()
	return a.statusLocked(), nil
}

func (a *App) Disable() (AppStatus, *APIError) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg == nil {
		return AppStatus{}, &APIError{Code: "not_configured", Message: "尚未配置代理。"}
	}
	if !a.cfg.Enabled && a.child == nil {
		a.stopChildLocked()
		a.state = StateDisabled
		a.lastError = ""
		a.failures = 0
		return a.statusLocked(), nil
	}
	snap := a.snapshotLocked()
	a.stopChildLocked()
	candidate := *a.cfg
	candidate.Enabled = false
	a.cfg = &candidate
	a.failures = 0
	a.state = StateDisabled
	a.lastError = ""
	if err := config.Save(a.configPath, candidate); err != nil {
		a.logf("persist disabled state failed: %v", err)
		_ = a.restoreSnapshotLocked(snap, false)
		return AppStatus{}, &APIError{Code: "config_save_failed", Message: "无法保存停用状态，请查看日志。"}
	}
	return a.statusLocked(), nil
}

func (a *App) restartLocked() (AppStatus, *APIError) {
	if a.cfg == nil || !a.cfg.Enabled {
		return AppStatus{}, &APIError{Code: "not_enabled", Message: "代理尚未配置或未启用。"}
	}
	a.stopChildLocked()
	a.failures = 0
	a.lastError = ""
	if err := a.startAttemptLocked(); err != nil {
		return AppStatus{}, &APIError{Code: "restart_failed", Message: "重启失败：" + err.Error()}
	}
	return a.statusLocked(), nil
}

func (a *App) Restart() (AppStatus, *APIError) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.restartLocked()
}

func (a *App) Retry() (AppStatus, *APIError) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.restartLocked()
}

func (a *App) ClearLogs() (AppStatus, *APIError) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.serviceLog.Clear(); err != nil {
		a.logf("clear service log failed: %v", err)
		return AppStatus{}, &APIError{Code: "log_clear_failed", Message: "无法清空服务日志。"}
	}
	if err := a.controlLog.Clear(); err != nil {
		return AppStatus{}, &APIError{Code: "log_clear_failed", Message: "无法清空控制日志。"}
	}
	a.logf("logs cleared")
	return a.statusLocked(), nil
}

func (a *App) Logs() LogsData {
	service, _ := a.serviceLog.Tail(logTailLines, logTailMaxLine)
	control, _ := a.controlLog.Tail(logTailLines, logTailMaxLine)
	if service == nil {
		service = []string{}
	}
	if control == nil {
		control = []string{}
	}
	return LogsData{Service: service, Control: control}
}

func (a *App) Action(action string) (AppStatus, *APIError) {
	switch action {
	case "enable":
		return a.Enable()
	case "disable":
		return a.Disable()
	case "restart":
		return a.Restart()
	case "retry":
		return a.Retry()
	case "clear_logs":
		return a.ClearLogs()
	default:
		return AppStatus{}, &APIError{Code: "unknown_action", Message: "不支持的操作。"}
	}
}

func validateShareHost(raw string) (string, string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", "", errors.New("请填写客户端实际连接的 NAS 地址或域名")
	}
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		value = value[1 : len(value)-1]
	}
	if ip := net.ParseIP(value); ip != nil {
		if ip.IsUnspecified() || ip.IsMulticast() {
			return "", "", errors.New("连接地址不能是 0.0.0.0 或 ::，请填写客户端可访问的 NAS 地址")
		}
		text := ip.String()
		if ip.To4() == nil {
			return text, "[" + text + "]", nil
		}
		return text, text, nil
	}
	host := strings.TrimSuffix(value, ".")
	if len(host) < 1 || len(host) > 253 {
		return "", "", errors.New("请输入有效的 IPv4、IPv6 地址或 ASCII 域名")
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) < 1 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", "", errors.New("请输入有效的 IPv4、IPv6 地址或 ASCII 域名")
		}
		for _, ch := range label {
			if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-') {
				return "", "", errors.New("域名只支持 ASCII 字母、数字、连字符和点；IDN 请先转换为 Punycode")
			}
		}
	}
	return host, host, nil
}

func buildShareURI(cfg *config.Config, hostPort string) string {
	userInfo := base64.RawURLEncoding.EncodeToString([]byte(cfg.Method + ":" + cfg.Password))
	return "ss://" + userInfo + "@" + hostPort + "#ShadowsocksRust"
}

func (a *App) ShareLink(host string) (ShareLinkData, *APIError) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg == nil {
		return ShareLinkData{}, &APIError{Code: "not_configured", Message: "请先保存配置后再生成连接链接。"}
	}
	if strings.TrimSpace(host) == "" {
		for _, address := range detectedAddresses() {
			if ip := net.ParseIP(address); ip != nil && ip.To4() != nil {
				host = address
				break
			}
		}
	}
	displayHost, uriHost, err := validateShareHost(host)
	if err != nil {
		return ShareLinkData{}, &APIError{Code: "invalid_host", Message: err.Error(), Fields: map[string]string{"host": err.Error()}}
	}
	hostPort := net.JoinHostPort(uriHost, fmt.Sprintf("%d", a.cfg.Port))
	if strings.HasPrefix(uriHost, "[") && strings.HasSuffix(uriHost, "]") {
		hostPort = uriHost + ":" + fmt.Sprintf("%d", a.cfg.Port)
	}
	return ShareLinkData{
		URI: buildShareURI(a.cfg, hostPort), Host: displayHost, Port: a.cfg.Port,
		Method: a.cfg.Method, Mode: a.cfg.Mode,
	}, nil
}

func writeAPI(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(APIResponse{OK: true, Data: data})
}

func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(APIResponse{OK: false, Error: &APIError{Code: code, Message: message}})
}

func writeAppError(w http.ResponseWriter, apiErr *APIError) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(APIResponse{OK: false, Error: apiErr})
}

func decodeStrict(w http.ResponseWriter, r *http.Request, destination interface{}) *APIError {
	r.Body = http.MaxBytesReader(w, r.Body, maxAPIRequest)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return &APIError{Code: "request_too_large", Message: "请求数据过大。"}
		}
		return &APIError{Code: "invalid_json", Message: "请求数据格式无效。"}
	}
	var extra interface{}
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return &APIError{Code: "invalid_json", Message: "请求数据格式无效。"}
	}
	return nil
}

func requireMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	w.Header().Set("Allow", method)
	writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "请求方法不受支持。")
	return false
}

// Handler returns the management HTTP API served only over the private Unix
// domain socket. The CGI adapter performs DSM authentication before proxying.
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		a.mu.Lock()
		status := a.statusLocked()
		a.mu.Unlock()
		writeAPI(w, http.StatusOK, status)
	})
	mux.HandleFunc("/config", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			a.mu.Lock()
			public := config.Public(a.cfg)
			a.mu.Unlock()
			writeAPI(w, http.StatusOK, public)
		case http.MethodPost:
			var input config.Input
			if apiErr := decodeStrict(w, r, &input); apiErr != nil {
				writeAppError(w, apiErr)
				return
			}
			status, apiErr := a.ApplyConfig(input)
			if apiErr != nil {
				writeAppError(w, apiErr)
				return
			}
			writeAPI(w, http.StatusOK, status)
		default:
			requireMethod(w, r, http.MethodGet)
		}
	})
	mux.HandleFunc("/action", func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		var request struct {
			Action string `json:"action"`
		}
		if apiErr := decodeStrict(w, r, &request); apiErr != nil {
			writeAppError(w, apiErr)
			return
		}
		status, apiErr := a.Action(request.Action)
		if apiErr != nil {
			writeAppError(w, apiErr)
			return
		}
		writeAPI(w, http.StatusOK, status)
	})
	mux.HandleFunc("/logs", func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		writeAPI(w, http.StatusOK, a.Logs())
	})
	mux.HandleFunc("/share-link", func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		var request struct {
			Host string `json:"host"`
		}
		if apiErr := decodeStrict(w, r, &request); apiErr != nil {
			writeAppError(w, apiErr)
			return
		}
		data, apiErr := a.ShareLink(request.Host)
		if apiErr != nil {
			writeAppError(w, apiErr)
			return
		}
		writeAPI(w, http.StatusOK, data)
	})
	return mux
}
