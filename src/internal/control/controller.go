// Package control owns the Shadowsocks configuration, child process and
// loopback-only Unix socket management API.
package control

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"dsm-ss-rust/internal/config"
	"dsm-ss-rust/internal/sslog"
)

const (
	StateUnconfigured = "unconfigured"
	StateDisabled     = "disabled"
	StateStarting     = "starting"
	StateRunning      = "running"
	StateStopping     = "stopping"
	StateBackoff      = "backoff"
	StateError        = "error"

	maxAutoRestarts   = 5
	maxBackoff        = 30 * time.Second
	stopGracePeriod   = 5 * time.Second
	startReadyTimeout = 4 * time.Second
	serviceLogBytes   = 1 << 20
	serviceLogBackups = 3
	controlLogBytes   = 256 << 10
	controlLogBackups = 2
)

type Options struct {
	VarDir          string
	TargetDir       string
	SocketPath      string
	Version         string
	UpstreamVersion string
	SSServerPath    string
}

type childProcess struct {
	cmd  *exec.Cmd
	pid  int
	done chan struct{}
	err  error
}

// App is the single owner of configuration and ssserver lifecycle.
type App struct {
	mu sync.Mutex

	opts      Options
	cfg       *config.Config
	configErr string
	logger    *log.Logger

	serviceLog *sslog.Rotating
	controlLog *sslog.Rotating

	state      string
	child      *childProcess
	startedAt  time.Time
	lastError  string
	failures   int
	retryTimer *time.Timer
	closing    bool

	configPath  string
	runtimePath string
	pidPath     string
	daemonSince time.Time
}

func New(opts Options) (*App, error) {
	if opts.VarDir == "" {
		opts.VarDir = "/var/packages/ShadowsocksRust/var"
	}
	if opts.TargetDir == "" {
		opts.TargetDir = "/var/packages/ShadowsocksRust/target"
	}
	if opts.SocketPath == "" {
		opts.SocketPath = filepath.Join(opts.VarDir, "run", "control.sock")
	}
	if opts.SSServerPath == "" {
		opts.SSServerPath = filepath.Join(opts.TargetDir, "bin", "ssserver")
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.UpstreamVersion == "" {
		opts.UpstreamVersion = "1.25.0"
	}
	logDir := filepath.Join(opts.VarDir, "logs")
	configDir := filepath.Join(opts.VarDir, "config")
	runDir := filepath.Join(opts.VarDir, "run")
	for _, dir := range []string{logDir, configDir, runDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create package data directory: %w", err)
		}
		_ = os.Chmod(dir, 0o700)
	}
	serviceLog, err := sslog.Open(logDir, "ssserver.log", serviceLogBytes, serviceLogBackups)
	if err != nil {
		return nil, fmt.Errorf("open service log: %w", err)
	}
	controlLog, err := sslog.Open(logDir, "control.log", controlLogBytes, controlLogBackups)
	if err != nil {
		serviceLog.Close()
		return nil, fmt.Errorf("open control log: %w", err)
	}
	app := &App{
		opts: opts, serviceLog: serviceLog, controlLog: controlLog,
		state: StateUnconfigured, daemonSince: time.Now().UTC(),
		configPath:  filepath.Join(configDir, "config.json"),
		runtimePath: filepath.Join(runDir, "ssserver.json"),
		pidPath:     filepath.Join(runDir, "ssserver.pid"),
	}
	app.logger = log.New(controlLog, "", log.LstdFlags|log.LUTC)
	cfg, loadErr := config.Load(app.configPath)
	if loadErr != nil {
		app.configErr = "配置文件损坏或版本不兼容，请重新保存一份有效配置。"
		app.state = StateError
		app.lastError = app.configErr
		app.logf("configuration load failed: %v", loadErr)
	} else if cfg != nil {
		app.cfg = cfg
		app.state = StateDisabled
	}
	app.logf("control initializing version=%s uid=%d socket=%s", opts.Version, os.Geteuid(), opts.SocketPath)
	return app, nil
}

// Start begins the configured service, if any. A failure leaves the control
// plane available so the administrator can inspect logs or repair config.
func (a *App) Start() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.removeStaleChildLocked()
	a.syncFirewallLocked()
	if a.cfg != nil && a.cfg.Enabled {
		a.failures = 0
		if err := a.startAttemptLocked(); err != nil {
			a.logf("initial service start failed: %v", err)
		}
	}
}

func (a *App) Close() {
	a.mu.Lock()
	if a.closing {
		a.mu.Unlock()
		return
	}
	a.closing = true
	a.stopChildLocked()
	a.logf("control stopping")
	a.mu.Unlock()
	_ = a.serviceLog.Close()
	_ = a.controlLog.Close()
}

func (a *App) logf(format string, values ...interface{}) {
	if a.logger != nil {
		a.logger.Printf(format, values...)
	}
}

// startAttemptLocked starts and health-checks one ssserver process. Caller
// holds a.mu and owns retry/failure policy.
func (a *App) startAttemptLocked() error {
	if a.cfg == nil {
		return errors.New("尚未配置")
	}
	if a.child != nil {
		return errors.New("ssserver 已在运行")
	}
	if a.retryTimer != nil {
		a.retryTimer.Stop()
		a.retryTimer = nil
	}
	if err := config.SaveRuntime(a.runtimePath, *a.cfg); err != nil {
		a.logf("write runtime configuration failed: %v", err)
		a.state = StateError
		a.lastError = "无法写入 ssserver 运行配置"
		return errors.New(a.lastError)
	}
	a.state = StateStarting
	a.lastError = ""
	cmd := exec.Command(a.opts.SSServerPath, "-c", a.runtimePath)
	cmd.Stdout = a.serviceLog
	cmd.Stderr = a.serviceLog
	cmd.Dir = a.opts.VarDir
	if err := cmd.Start(); err != nil {
		a.logf("start ssserver failed: %v", err)
		a.state = StateError
		a.lastError = "无法启动 ssserver，请查看服务日志"
		_ = os.Remove(a.runtimePath)
		return errors.New(a.lastError)
	}
	child := &childProcess{cmd: cmd, pid: cmd.Process.Pid, done: make(chan struct{})}
	a.child = child
	_ = os.WriteFile(a.pidPath, []byte(strconv.Itoa(child.pid)+"\n"), 0o600)
	go func() {
		err := cmd.Wait()
		child.err = err
		close(child.done)
		a.onChildExit(child, err)
	}()
	a.logf("ssserver started pid=%d mode=%s port=%d", child.pid, a.cfg.Mode, a.cfg.Port)

	if err := a.waitReadyLocked(child); err != nil {
		a.logf("ssserver readiness check failed pid=%d: %v", child.pid, err)
		a.stopChildLocked()
		a.state = StateError
		a.lastError = err.Error()
		return err
	}
	a.startedAt = time.Now().UTC()
	a.state = StateRunning
	a.lastError = ""
	a.logf("ssserver ready pid=%d", child.pid)
	return nil
}

func (a *App) waitReadyLocked(child *childProcess) error {
	requiredTCP := a.cfg.Mode == "tcp_only" || a.cfg.Mode == "tcp_and_udp"
	requiredUDP := a.cfg.Mode == "udp_only" || a.cfg.Mode == "tcp_and_udp"
	deadline := time.Now().Add(startReadyTimeout)
	for {
		select {
		case <-child.done:
			return errors.New("ssserver 提前退出，请查看服务日志")
		default:
		}
		tcpReady := true
		udpReady := true
		if requiredTCP {
			ready, err := hasListener(child.pid, a.cfg.Port, "tcp")
			if err != nil {
				a.logf("inspect TCP listener failed: %v", err)
			}
			tcpReady = ready
		}
		if requiredUDP {
			ready, err := hasListener(child.pid, a.cfg.Port, "udp")
			if err != nil {
				a.logf("inspect UDP listener failed: %v", err)
			}
			udpReady = ready
		}
		if tcpReady && udpReady {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("ssserver 未在预期时间内开始监听，请查看服务日志")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (a *App) onChildExit(child *childProcess, exitErr error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.child != child {
		return
	}
	a.child = nil
	_ = os.Remove(a.pidPath)
	_ = os.Remove(a.runtimePath)
	a.startedAt = time.Time{}
	if a.closing {
		return
	}
	a.failures++
	if exitErr != nil {
		a.lastError = "ssserver 意外退出，请查看服务日志"
	} else {
		a.lastError = "ssserver 意外退出，请查看服务日志"
	}
	a.logf("ssserver exited unexpectedly pid=%d error=%v failures=%d", child.pid, exitErr, a.failures)
	a.scheduleRetryLocked()
}

func (a *App) scheduleRetryLocked() {
	if a.closing || a.cfg == nil || !a.cfg.Enabled {
		a.state = StateDisabled
		return
	}
	if a.retryTimer != nil {
		a.retryTimer.Stop()
		a.retryTimer = nil
	}
	if a.failures >= maxAutoRestarts {
		a.state = StateError
		a.lastError = "ssserver 连续异常退出，已停止自动重试，请查看日志后手动重试"
		a.logf("automatic restart limit reached failures=%d", a.failures)
		return
	}
	delay := time.Second << (a.failures - 1)
	if delay > maxBackoff {
		delay = maxBackoff
	}
	a.state = StateBackoff
	a.logf("automatic retry scheduled in %s attempt=%d", delay, a.failures)
	a.retryTimer = time.AfterFunc(delay, a.retryCallback)
}

func (a *App) retryCallback() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing || a.retryTimer == nil {
		return
	}
	a.retryTimer = nil
	if a.cfg == nil || !a.cfg.Enabled || a.child != nil {
		return
	}
	a.logf("automatic restart attempt failures=%d", a.failures)
	if err := a.startAttemptLocked(); err != nil {
		a.logf("automatic restart failed: %v", err)
		a.failures++
		a.scheduleRetryLocked()
	}
}

func (a *App) stopChildLocked() {
	if a.retryTimer != nil {
		a.retryTimer.Stop()
		a.retryTimer = nil
	}
	child := a.child
	if child == nil {
		return
	}
	a.child = nil
	a.state = StateStopping
	_ = child.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-child.done:
	case <-time.After(stopGracePeriod):
		a.logf("ssserver did not exit after SIGTERM; killing pid=%d", child.pid)
		_ = child.cmd.Process.Kill()
		<-child.done
	}
	_ = os.Remove(a.pidPath)
	_ = os.Remove(a.runtimePath)
	a.startedAt = time.Time{}
}

func (a *App) hasConfigLocked() bool {
	return a.cfg != nil
}

func (a *App) statusLocked() AppStatus {
	status := AppStatus{
		Package: packageName, Version: a.opts.Version, UpstreamVersion: a.opts.UpstreamVersion,
		Control:    ControlInfo{PID: os.Getpid(), UID: os.Geteuid(), GID: os.Getegid(), StartedAt: formatTime(a.daemonSince)},
		Configured: a.cfg != nil, ConfigError: a.configErr,
		Failures:          a.failures,
		DetectedAddresses: detectedAddresses(),
	}
	status.Enabled = a.cfg != nil && a.cfg.Enabled
	if a.cfg != nil {
		public := config.Public(a.cfg)
		status.Config = &public
	}
	status.Proxy.State = a.state
	status.Proxy.LastError = a.lastError
	if a.cfg != nil && a.cfg.Enabled && a.child != nil {
		status.Proxy.PID = a.child.pid
	}
	if !a.startedAt.IsZero() {
		status.Proxy.StartedAt = formatTime(a.startedAt)
	}
	return status
}

func formatTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format("2006-01-02T15:04:05Z")
}

func hasListener(pid, port int, protocol string) (bool, error) {
	inodes, err := socketInodes(pid)
	if err != nil {
		return false, err
	}
	if len(inodes) == 0 {
		return false, nil
	}
	files := []string{"/proc/net/tcp", "/proc/net/tcp6"}
	if protocol == "udp" {
		files = []string{"/proc/net/udp", "/proc/net/udp6"}
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n")[1:] {
			fields := strings.Fields(line)
			if len(fields) < 10 {
				continue
			}
			if protocol == "tcp" && fields[3] != "0A" {
				continue
			}
			_, _, ok := splitLocalEndpoint(fields[1])
			if !ok {
				continue
			}
			hexPort := fields[1][strings.LastIndexByte(fields[1], ':')+1:]
			value, err := strconv.ParseUint(hexPort, 16, 16)
			if err != nil || int(value) != port {
				continue
			}
			if _, owned := inodes[fields[9]]; owned {
				return true, nil
			}
		}
	}
	return false, nil
}

func splitLocalEndpoint(endpoint string) (string, string, bool) {
	index := strings.LastIndexByte(endpoint, ':')
	if index <= 0 || index == len(endpoint)-1 {
		return "", "", false
	}
	return endpoint[:index], endpoint[index+1:], true
}

func socketInodes(pid int) (map[string]struct{}, error) {
	entries, err := os.ReadDir("/proc/" + strconv.Itoa(pid) + "/fd")
	if err != nil {
		return nil, err
	}
	inodes := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		link, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "fd", entry.Name()))
		if err != nil {
			continue
		}
		if strings.HasPrefix(link, "socket:[") && strings.HasSuffix(link, "]") {
			inodes[link[len("socket:["):len(link)-1]] = struct{}{}
		}
	}
	return inodes, nil
}

func detectedAddresses() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var ipv4, ipv6 []string
	seen := map[string]bool{}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() || ipNet.IP.IsMulticast() {
			continue
		}
		ip := ipNet.IP
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
		text := ip.String()
		if seen[text] {
			continue
		}
		seen[text] = true
		if ip.To4() != nil {
			ipv4 = append(ipv4, text)
		} else {
			ipv6 = append(ipv6, text)
		}
	}
	return append(ipv4, ipv6...)
}
