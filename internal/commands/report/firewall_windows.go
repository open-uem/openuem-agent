//go:build windows

package report

import (
	"context"
	"log"
	"os/exec"
	"strconv"
	"strings"
)

type firewallProduct struct {
	DisplayName  string
	ProductState int
}

func (r *Report) getFirewallInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: firewall info has been requested")
	}

	// First check the Windows Defender Firewall profiles state
	out, err := exec.Command("PowerShell", "-NoProfile", "-Command", "(Get-NetFirewallProfile | Where-Object {$_.Enabled -eq $true}).Count").Output()
	if err == nil {
		enabled, convErr := strconv.Atoi(strings.TrimSpace(string(out)))
		if convErr == nil && enabled > 0 {
			r.Firewall.Name = "Windows Defender Firewall"
			r.Firewall.IsActive = true
			log.Println("[INFO]: firewall information has been retrieved from Get-NetFirewallProfile")
			return nil
		}
	}

	// Windows Defender Firewall is disabled for all profiles, a third-party
	// firewall registered in Security Center may be in use instead
	var fwDst []firewallProduct
	namespace := `root\SecurityCenter2`
	q := "SELECT displayName, productState from FirewallProduct"
	if err := WMIQueryWithContext(context.Background(), q, &fwDst, namespace); err != nil {
		log.Printf("[ERROR]: could not get firewall information from WMI FirewallProduct: %v", err)
		return err
	}

	for _, v := range fwDst {
		name := strings.TrimSpace(v.DisplayName)
		if name == "" || strings.Contains(name, "Windows Defender") {
			continue
		}
		r.Firewall.Name = name
		r.Firewall.IsActive = true
		log.Println("[INFO]: firewall information has been retrieved from WMI FirewallProduct")
		return nil
	}

	r.Firewall.Name = "Windows Defender Firewall"
	r.Firewall.IsActive = false
	return nil
}
