package control

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"dsm-ss-rust/internal/config"
	"dsm-ss-rust/internal/firewall"
)

// syncFirewallLocked updates the package-owned port definition and asks DSM's
// setuid resource helper to refresh the installed built-in-application entry.
// Firewall policy/rules are never changed here. Caller holds a.mu.
func (a *App) syncFirewallLocked() {
	port, mode := config.DefaultPort, config.DefaultMode
	if a.cfg != nil {
		port, mode = a.cfg.Port, a.cfg.Mode
	}
	definition, err := firewall.Render(port, mode)
	if err != nil {
		a.logf("render firewall built-in application failed: %v", err)
		return
	}
	target := firewall.TargetPath(a.opts.TargetDir)
	changed, err := firewall.WriteIfChanged(target, definition)
	if err != nil {
		a.logf("write firewall built-in application definition failed: %v", err)
		return
	}
	if firewall.Matches(firewall.InstalledPath, definition) {
		return
	}
	if _, err := os.Stat(firewall.HelperPath); err != nil {
		a.logf("DSM firewall resource helper unavailable: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, firewall.HelperPath, "update", packageName, firewall.ResourceID)
	output, err := command.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if len(message) > 500 {
			message = message[:500]
		}
		a.logf("update DSM firewall built-in application failed: %v output=%q", err, message)
		return
	}
	if !firewall.Matches(firewall.InstalledPath, definition) {
		a.logf("update DSM firewall built-in application completed but installed definition is unchanged")
		return
	}
	a.logf("firewall built-in application updated port=%d mode=%s written=%v", port, mode, changed)
}
