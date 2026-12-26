// ssprobe is a deliberately small DSM 7 package-integration probe.
//
// Invoked without arguments it behaves as a CGI program. Invoked as
// "ssprobe daemon" it serves status JSON over a private Unix domain socket.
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
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"dsm-ss-rust/internal/localauth"
)

const (
	packageName          = "ShadowsocksRust"
	defaultSocketPath    = "/var/packages/ShadowsocksRust/var/run/probe.sock"
	dsmAuthenticateCGI   = "/usr/syno/synoman/webman/modules/authenticate.cgi"
	maxDaemonReplyBytes  = 64 << 10
	daemonStartedLayout  = "2006-01-02T15:04:05Z"
	defaultSocketTimeout = 2 * time.Second
)

var version = "dev"

type daemonStatus struct {
	State     string `json:"state"`
	PID       int    `json:"pid"`
	UID       int    `json:"uid"`
	GID       int    `json:"gid"`
	StartedAt string `json:"started_at"`
	Version   string `json:"version"`
}

type probeResult struct {
	Package             string        `json:"package"`
	Version             string        `json:"version"`
	AuthenticatedUser   string        `json:"authenticated_user"`
	LocalAdministrator  bool          `json:"local_administrator"`
	AuthorizationSource string        `json:"authorization_source"`
	EffectiveUID        int           `json:"effective_uid"`
	EffectiveGID        int           `json:"effective_gid"`
	ControlAvailable    bool          `json:"control_available"`
	Control             *daemonStatus `json:"control,omitempty"`
	CheckedAt           string        `json:"checked_at"`
}

type errorEnvelope struct {
	OK    bool         `json:"ok"`
	Error *errorDetail `json:"error,omitempty"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "daemon" {
		os.Exit(runDaemon())
	}
	os.Exit(runCGI())
}

func runDaemon() int {
	logger := log.New(os.Stderr, "ssprobe: ", log.LstdFlags|log.LUTC)
	socketPath := os.Getenv("SSPROBE_SOCKET")
	if socketPath == "" {
		socketPath = defaultSocketPath
	}
	runDir := filepath.Dir(socketPath)
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		logger.Printf("create runtime directory: %v", err)
		return 1
	}
	if err := os.Chmod(runDir, 0o700); err != nil {
		logger.Printf("set runtime directory permissions: %v", err)
		return 1
	}
	_ = os.Remove(socketPath)
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		logger.Printf("listen on control socket: %v", err)
		return 1
	}
	defer os.Remove(socketPath)
	if err := os.Chmod(socketPath, 0o600); err != nil {
		listener.Close()
		logger.Printf("set control socket permissions: %v", err)
		return 1
	}

	started := time.Now().UTC().Format(daemonStartedLayout)
	mux := http.NewServeMux()
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeJSON(w, http.StatusMethodNotAllowed, errorEnvelope{
				OK:    false,
				Error: &errorDetail{Code: "method_not_allowed", Message: "仅支持 GET"},
			})
			return
		}
		writeJSON(w, http.StatusOK, daemonStatus{
			State:     "running",
			PID:       os.Getpid(),
			UID:       os.Geteuid(),
			GID:       os.Getegid(),
			StartedAt: started,
			Version:   version,
		})
	})
	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       3 * time.Second,
		WriteTimeout:      3 * time.Second,
		IdleTimeout:       15 * time.Second,
	}
	serveResult := make(chan error, 1)
	go func() {
		serveResult <- server.Serve(listener)
	}()
	logger.Printf("listening uid=%d gid=%d socket=%s version=%s", os.Geteuid(), os.Getegid(), socketPath, version)

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(signals)
	select {
	case err := <-serveResult:
		if !errors.Is(err, http.ErrServerClosed) {
			logger.Printf("control server stopped unexpectedly: %v", err)
			return 1
		}
	case <-signals:
		logger.Printf("shutdown requested")
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultSocketTimeout)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		logger.Printf("graceful shutdown: %v", err)
		_ = server.Close()
	}
	logger.Printf("stopped")
	return 0
}

func runCGI() int {
	if os.Getenv("REQUEST_METHOD") != "GET" {
		os.Stdout.WriteString("Allow: GET\r\n")
		writeCGIError(http.StatusMethodNotAllowed, "method_not_allowed", "仅支持 GET")
		return 0
	}
	if strings.TrimSpace(os.Getenv("HTTP_COOKIE")) == "" {
		writeCGIError(http.StatusUnauthorized, "unauthenticated", "DSM 登录会话无效或已过期")
		return 0
	}
	if strings.TrimSpace(os.Getenv("HTTP_X_SYNO_TOKEN")) == "" {
		writeCGIError(http.StatusForbidden, "csrf_token_required", "缺少 DSM 会话令牌，请刷新页面后重试")
		return 0
	}

	user, authErr := authenticatedDSMUser()
	if authErr != nil {
		log.Printf("DSM authentication unavailable: %v", authErr)
		writeCGIError(http.StatusServiceUnavailable, "authentication_unavailable", "无法验证 DSM 登录会话")
		return 0
	}
	if user == "" {
		writeCGIError(http.StatusUnauthorized, "unauthenticated", "DSM 登录会话无效或已过期")
		return 0
	}

	isAdmin, err := localauth.IsAdministrator(user, "/etc/passwd", "/etc/group")
	if err != nil {
		log.Printf("local administrator check unavailable: %v", err)
		writeCGIError(http.StatusInternalServerError, "authorization_unavailable", "无法完成管理员授权检查")
		return 0
	}
	if !isAdmin {
		writeCGIError(http.StatusForbidden, "administrator_required", "需要一个 DSM 本地管理员账号")
		return 0
	}

	result := probeResult{
		Package:             packageName,
		Version:             version,
		AuthenticatedUser:   user,
		LocalAdministrator:  true,
		AuthorizationSource: "local /etc/passwd and /etc/group",
		EffectiveUID:        os.Geteuid(),
		EffectiveGID:        os.Getegid(),
		CheckedAt:           time.Now().UTC().Format(daemonStartedLayout),
	}
	status, err := readDaemonStatus()
	if err == nil {
		result.ControlAvailable = true
		result.Control = &status
	} else {
		log.Printf("probe control socket unavailable: %v", err)
	}
	writeCGIJSON(http.StatusOK, struct {
		OK   bool        `json:"ok"`
		Data probeResult `json:"data"`
	}{OK: true, Data: result})
	return 0
}

func authenticatedDSMUser() (string, error) {
	output, err := exec.Command(dsmAuthenticateCGI).Output()
	if err != nil {
		// DSM 7.4.1 returns exit status 5 with no output when the request has
		// no valid DSM session. Treat that specific, observed result as
		// unauthenticated. Other failures remain server-side errors so an
		// authentication helper outage is not silently mislabeled as logout.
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

func readDaemonStatus() (daemonStatus, error) {
	var status daemonStatus
	socketPath := os.Getenv("SSPROBE_SOCKET")
	if socketPath == "" {
		socketPath = defaultSocketPath
	}
	dialer := &net.Dialer{Timeout: defaultSocketTimeout}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: defaultSocketTimeout}
	ctx, cancel := context.WithTimeout(context.Background(), defaultSocketTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/status", nil)
	if err != nil {
		return status, err
	}
	response, err := client.Do(request)
	if err != nil {
		return status, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return status, fmt.Errorf("control socket returned HTTP %d", response.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxDaemonReplyBytes))
	if err := decoder.Decode(&status); err != nil {
		return status, fmt.Errorf("decode control reply: %w", err)
	}
	if status.State != "running" || status.PID <= 0 || status.Version != version {
		return status, errors.New("unexpected control reply")
	}
	return status, nil
}

func setCommonHeaders() {
	os.Stdout.WriteString("Content-Type: application/json; charset=utf-8\r\n")
	os.Stdout.WriteString("Cache-Control: no-store\r\n")
	os.Stdout.WriteString("X-Content-Type-Options: nosniff\r\n")
	os.Stdout.WriteString("Connection: close\r\n")
}

func writeCGIJSON(statusCode int, payload interface{}) {
	setCommonHeaders()
	os.Stdout.WriteString(fmt.Sprintf("Status: %d %s\r\n\r\n", statusCode, http.StatusText(statusCode)))
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(payload)
}

func writeCGIError(statusCode int, code, message string) {
	writeCGIJSON(statusCode, errorEnvelope{
		OK:    false,
		Error: &errorDetail{Code: code, Message: message},
	})
}

func writeJSON(w http.ResponseWriter, statusCode int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(statusCode)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(payload)
}
