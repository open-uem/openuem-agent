//go:build linux

package report

import (
	"os/exec"
	"strings"
)

func (r *Report) getFirewallInfo() error {
	// ufw is the most common firewall frontend on Debian/Ubuntu systems
	if _, err := exec.LookPath("ufw"); err == nil {
		out, err := exec.Command("ufw", "status").Output()
		if err == nil && strings.Contains(string(out), "Status: active") {
			r.Firewall.Name = "ufw"
			r.Firewall.IsActive = true
			return nil
		}
	}

	// firewalld is the default on Fedora/RHEL/openSUSE systems
	out, err := exec.Command("systemctl", "is-active", "firewalld").Output()
	if err == nil && strings.TrimSpace(string(out)) == "active" {
		r.Firewall.Name = "firewalld"
		r.Firewall.IsActive = true
		return nil
	}

	r.Firewall.Name = ""
	r.Firewall.IsActive = false
	return nil
}
