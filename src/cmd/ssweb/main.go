// ssweb is the authenticated CGI adapter for the ShadowsocksRust DSM package.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"dsm-ss-rust/internal/localauth"
)

const (
	dsmAuthenticateCGI = "/usr/syno/synoman/webman/modules/authenticate.cgi"
	defaultSocketPath  = "/var/packages/ShadowsocksRust/var/run/control.sock"
	maxRequestBody     = 16 << 10
	maxResponseBody    = 1 << 20
)

type apiError struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

type apiEnvelope struct {
	OK    bool        `json:"ok"`
	Data  interface{} `json:"data,omitempty"`
	Error *apiError   `json:"error,omitempty"`
}

type route struct {
	daemonPath string
	methods    map[string]bool
}

var routes = map[string]route{
	"status":     {daemonPath: "/status", methods: map[string]bool{http.MethodGet: true}},
	"config":     {daemonPath: "/config", methods: map[string]bool{http.MethodGet: true, http.MethodPost: true}},
	"action":     {daemonPath: "/action", methods: map[string]bool{http.MethodPost: true}},
	"logs":       {daemonPath: "/logs", methods: map[string]bool{http.MethodGet: true}},
	"share-link": {daemonPath: "/share-link", methods: map[string]bool{http.MethodPost: true}},
}

func main() {
	if err := run(); err != nil {
		log.Printf("ssweb fatal: %v", err)
		os.Exit(1)
	}
}

func run() error {
	method := os.Getenv("REQUEST_METHOD")
	if method != http.MethodGet && method != http.MethodPost {
		writeJSON(http.StatusMethodNotAllowed, apiEnvelope{OK: false, Error: &apiError{Code: "method_not_allowed", Message: "请求方法不受支持。"}})
		return nil
	}
	if strings.TrimSpace(os.Getenv("HTTP_COOKIE")) == "" {
		writeError(http.StatusUnauthorized, "unauthenticated", "DSM 登录会话无效或已过期")
		return nil
	}
	if strings.TrimSpace(os.Getenv("HTTP_X_SYNO_TOKEN")) == "" {
		writeError(http.StatusForbidden, "csrf_token_required", "缺少 DSM 会话令牌，请刷新页面后重试")
		return nil
	}

	values, err := url.ParseQuery(os.Getenv("QUERY_STRING"))
	if err != nil {
		writeError(http.StatusOK, "invalid_request", "请求参数无效。")
		return nil
	}
	op := values.Get("op")
	selected, ok := routes[op]
	if !ok || !selected.methods[method] {
		writeError(http.StatusOK, "invalid_operation", "不支持的管理操作。")
		return nil
	}
	if method == http.MethodPost && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(os.Getenv("CONTENT_TYPE"))), "application/json") {
		writeError(http.StatusOK, "invalid_content_type", "请求必须使用 JSON。")
		return nil
	}

	user, err := authenticatedDSMUser()
	if err != nil {
		log.Printf("DSM authentication unavailable: %v", err)
		writeError(http.StatusOK, "authentication_unavailable", "无法验证 DSM 登录会话，请稍后重试。")
		return nil
	}
	if user == "" {
		writeError(http.StatusUnauthorized, "unauthenticated", "DSM 登录会话无效或已过期")
		return nil
	}
	isAdmin, err := localauth.IsAdministrator(user, "/etc/passwd", "/etc/group")
	if err != nil {
		log.Printf("local administrator check unavailable: %v", err)
		writeError(http.StatusOK, "authorization_unavailable", "无法完成管理员授权检查，请查看系统日志。")
		return nil
	}
	if !isAdmin {
		writeError(http.StatusForbidden, "administrator_required", "需要 DSM 本地管理员权限。")
		return nil
	}

	var body []byte
	if method == http.MethodPost {
		lengthText := strings.TrimSpace(os.Getenv("CONTENT_LENGTH"))
		length := 0
		if lengthText != "" {
			length, err = strconv.Atoi(lengthText)
		}
		if err != nil || length < 0 {
			writeError(http.StatusOK, "invalid_request", "请求长度无效。")
			return nil
		}
		if length > maxRequestBody {
			writeError(http.StatusOK, "request_too_large", "请求数据过大。")
			return nil
		}
		body = make([]byte, length)
		if length > 0 {
			_, readErr := io.ReadFull(os.Stdin, body)
			if readErr != nil {
				writeError(http.StatusOK, "request_read_failed", "无法读取请求内容。")
				return nil
			}
		}
	}
	status, response, err := callDaemon(method, selected.daemonPath, body)
	if err != nil {
		log.Printf("control socket unavailable: %v", err)
		writeError(http.StatusOK, "control_unavailable", "控制服务未运行，请先在 Package Center 启动 ShadowsocksRust 套件。")
		return nil
	}
	if status != http.StatusOK {
		log.Printf("control socket returned HTTP %d", status)
		writeError(http.StatusOK, "control_error", "控制服务返回了异常响应，请查看套件日志。")
		return nil
	}
	writeJSON(http.StatusOK, json.RawMessage(response))
	return nil
}

func authenticatedDSMUser() (string, error) {
	output, err := exec.Command(dsmAuthenticateCGI).Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 5 {
			return "", nil
		}
		return "", fmt.Errorf("run authenticate.cgi: %w", err)
	}
	user := strings.TrimSpace(string(output))
	if user == "" {
		return "", nil
	}
	if strings.ContainsAny(user, "\r\n\x00") {
		return "", errors.New("authenticate.cgi returned an invalid user name")
	}
	return user, nil
}

func callDaemon(method, path string, body []byte) (int, []byte, error) {
	socketPath := os.Getenv("SS_SOCKET")
	if socketPath == "" {
		socketPath = defaultSocketPath
	}
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 25 * time.Second}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	var reader io.Reader
	if len(body) > 0 {
		reader = strings.NewReader(string(body))
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, reader)
	if err != nil {
		return 0, nil, err
	}
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBody+1))
	if err != nil {
		return 0, nil, err
	}
	if len(payload) > maxResponseBody {
		return 0, nil, errors.New("control response is too large")
	}
	return response.StatusCode, payload, nil
}

func writeError(status int, code, message string) {
	writeJSON(status, apiEnvelope{OK: false, Error: &apiError{Code: code, Message: message}})
}

func writeJSON(status int, payload interface{}) {
	var data []byte
	switch value := payload.(type) {
	case json.RawMessage:
		data = value
	default:
		data, _ = json.Marshal(payload)
	}
	if len(data) == 0 {
		data = []byte(`{"ok":false,"error":{"code":"empty_response","message":"控制服务没有返回数据。"}}`)
	}
	fmt.Fprintf(os.Stdout, "Content-Type: application/json; charset=utf-8\r\n")
	fmt.Fprintf(os.Stdout, "Cache-Control: no-store\r\n")
	fmt.Fprintf(os.Stdout, "X-Content-Type-Options: nosniff\r\n")
	fmt.Fprintf(os.Stdout, "Status: %d %s\r\n\r\n", status, http.StatusText(status))
	_, _ = os.Stdout.Write(data)
	if data[len(data)-1] != '\n' {
		_, _ = os.Stdout.Write([]byte("\n"))
	}
}
