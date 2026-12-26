//go:build windows

package control

// The production package is Linux-only; this stub keeps local unit tests
// compiling without implementing Linux /proc cleanup on Windows.
func (a *App) removeStaleChildLocked() {}
