//go:build darwin

package report

import (
	"os/exec"
	"strings"
)

func (r *Report) getFirewallInfo() error {
	out, err := exec.Command("/usr/libexec/ApplicationFirewall/socketfilterfw", "--getglobalstate").Output()
	if err == nil && strings.Contains(strings.ToLower(string(out)), "enabled") {
		r.Firewall.Name = "macOS Application Firewall"
		r.Firewall.IsActive = true
		return nil
	}

	r.Firewall.Name = "macOS Application Firewall"
	r.Firewall.IsActive = false
	return nil
}
