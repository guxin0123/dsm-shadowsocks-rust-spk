// ssctl is the package-user control plane for the ShadowsocksRust DSM package.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"dsm-ss-rust/internal/control"
)

var (
	version         = "dev"
	upstreamVersion = "1.25.0"
)

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Printf("ssctl %s (shadowsocks-rust %s)\n", version, upstreamVersion)
		return
	}
	varDir := envOr("SS_PKG_VAR", "/var/packages/ShadowsocksRust/var")
	targetDir := envOr("SS_PKG_TARGET", "/var/packages/ShadowsocksRust/target")
	socketPath := envOr("SS_SOCKET", filepath.Join(varDir, "run", "control.sock"))

	app, err := control.New(control.Options{
		VarDir: varDir, TargetDir: targetDir, SocketPath: socketPath,
		Version: version, UpstreamVersion: upstreamVersion,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "ssctl initialization failed:", err)
		os.Exit(1)
	}
	defer app.Close()

	runDir := filepath.Dir(socketPath)
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "ssctl create runtime directory failed:", err)
		os.Exit(1)
	}
	_ = os.Chmod(runDir, 0o700)
	_ = os.Remove(socketPath)
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ssctl listen on control socket failed:", err)
		os.Exit(1)
	}
	defer os.Remove(socketPath)
	if err := os.Chmod(socketPath, 0o600); err != nil {
		listener.Close()
		fmt.Fprintln(os.Stderr, "ssctl protect control socket failed:", err)
		os.Exit(1)
	}

	server := &http.Server{
		Handler:           app.Handler(),
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       20 * time.Second,
	}
	serveResult := make(chan error, 1)
	go func() {
		serveResult <- server.Serve(listener)
	}()
	app.Start()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(signals)
	select {
	case <-signals:
	case err := <-serveResult:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("ssctl HTTP server stopped unexpectedly: %v", err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		_ = server.Close()
	}
	app.Close()
}
